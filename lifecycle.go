package kernel

import (
	"context"
	"errors"
	"slices"
	"time"
)

const (
	defaultStartTimeout = 30 * time.Second
	defaultDrainTimeout = 30 * time.Second
	defaultStopTimeout  = 10 * time.Second
)

var (
	// ErrAlreadyStarted is returned by Start after a successful or in-flight Start.
	ErrAlreadyStarted = errors.New("kernel: already started")
	// ErrStopped is returned by Start on a stopped kernel, including one whose Start failed.
	ErrStopped = errors.New("kernel: stopped")
)

// HookError carries the phase and bundle of a failed hook and wraps the hook's
// error, so errors.Is and errors.As see the original error.
//
//nolint:govet // fieldalignment: the field order is the ADR 0002 public contract
type HookError struct {
	Phase  Phase
	Bundle string
	Err    error
}

// Error renders the phase, the bundle and the wrapped error.
func (e *HookError) Error() string {
	errText := "<nil>"
	if e.Err != nil {
		errText = e.Err.Error()
	}
	return e.Phase.String() + " hook failed for " + e.Bundle + ": " + errText
}

// Unwrap returns the wrapped hook error.
func (e *HookError) Unwrap() error {
	return e.Err
}

type lifecycleState uint8

const (
	stateNew lifecycleState = iota
	stateStarting
	stateRunning
	stateStopping
	stateStopped
)

//nolint:govet // fieldalignment: entries are read in order
type serveEntry struct {
	bundle string
	cancel context.CancelFunc
}

//nolint:govet // fieldalignment: results carry bundle and error together
type serveResult struct {
	bundle string
	err    error
}

// Start runs Instantiate, Start and Ready hooks in dependency order, then
// launches each Serve hook in its own goroutine. A failure unwinds the started
// bundles in reverse order and closes the instantiated ones in reverse order.
func (k *Kernel) Start(ctx context.Context) error {
	k.mu.Lock()
	switch k.state {
	case stateNew:
		k.state = stateStarting
		k.startDone = make(chan struct{})
	case stateStarting, stateRunning:
		k.mu.Unlock()
		return ErrAlreadyStarted
	default:
		k.mu.Unlock()
		return ErrStopped
	}
	k.mu.Unlock()

	startCtx, cancelStart := timeoutContext(ctx, k.opts.StartTimeout, defaultStartTimeout)
	defer cancelStart()

	instantiated := make([]string, 0, len(k.order))
	started := make([]string, 0, len(k.order))

	runStage := func(phase Phase, hookOf func(Bundle) HookFunc, onSuccess func(string)) *HookError {
		k.setPhase(phase)
		for _, id := range k.order {
			bundle := k.bundles[id]
			if err := runHook(startCtx, hookOf(bundle)); err != nil {
				return &HookError{Phase: phase, Bundle: id, Err: err}
			}
			if onSuccess != nil {
				onSuccess(id)
			}
		}
		return nil
	}

	fail := func(hookErr *HookError) error {
		k.setPhase(Stop)
		cleanupErrs := k.unwindStart(ctx, started, instantiated)
		joined := errors.Join(append([]error{hookErr}, cleanupErrs...)...)
		k.mu.Lock()
		k.state = stateStopped
		k.phase = Stop
		close(k.startDone)
		k.mu.Unlock()
		return joined
	}

	if hookErr := runStage(Instantiate, func(b Bundle) HookFunc { return b.Hooks.Instantiate }, func(id string) {
		instantiated = append(instantiated, id)
	}); hookErr != nil {
		return fail(hookErr)
	}
	if hookErr := runStage(Start, func(b Bundle) HookFunc { return b.Hooks.Start }, func(id string) {
		started = append(started, id)
	}); hookErr != nil {
		return fail(hookErr)
	}
	if hookErr := runStage(Ready, func(b Bundle) HookFunc { return b.Hooks.Ready }, nil); hookErr != nil {
		return fail(hookErr)
	}

	//nolint:govet // fieldalignment: pending serve fields read together
	type pendingServe struct {
		bundle string
		hook   HookFunc
		ctx    context.Context
		cancel context.CancelFunc
	}
	k.mu.Lock()
	pending := make([]pendingServe, 0, len(k.order))
	for _, id := range k.order {
		hook := k.bundles[id].Hooks.Serve
		if hook == nil {
			continue
		}
		serveCtx, serveCancel := context.WithCancel(context.Background())
		k.serveEntries = append(k.serveEntries, serveEntry{bundle: id, cancel: serveCancel})
		pending = append(pending, pendingServe{bundle: id, hook: hook, ctx: serveCtx, cancel: serveCancel})
	}
	k.serveResults = make(chan serveResult, len(pending))
	k.serveExited = make(chan string, len(pending))
	for _, serve := range pending {
		go func() {
			err := serve.hook(serve.ctx)
			k.serveResults <- serveResult{bundle: serve.bundle, err: err}
			k.serveExited <- serve.bundle
			serve.cancel()
		}()
	}
	k.state = stateRunning
	close(k.startDone)
	k.mu.Unlock()
	return nil
}

// Shutdown drains, cancels and waits for Serve hooks, then stops and closes in
// reverse order. Concurrent calls wait for the first and return the same result.
func (k *Kernel) Shutdown(ctx context.Context) error {
	for {
		k.mu.Lock()
		switch k.state {
		case stateStarting:
			done := k.startDone
			k.mu.Unlock()
			<-done
			continue
		case stateNew:
			k.state = stateStopped
			k.phase = Stop
			k.shutdownErr = nil
			k.mu.Unlock()
			return nil
		case stateRunning:
			k.state = stateStopping
			k.phase = Drain
			done := make(chan struct{})
			k.shutdownDone = done
			k.mu.Unlock()
			err := k.doShutdown(ctx)
			k.mu.Lock()
			k.shutdownErr = err
			k.state = stateStopped
			k.phase = Stop
			close(done)
			k.mu.Unlock()
			return err
		case stateStopping:
			done := k.shutdownDone
			k.mu.Unlock()
			<-done
			k.mu.Lock()
			err := k.shutdownErr
			k.mu.Unlock()
			return err
		default: // stateStopped
			err := k.shutdownErr
			k.mu.Unlock()
			return err
		}
	}
}

// Run starts the kernel, waits until its context is cancelled, a Serve hook
// fails or every Serve hook returns, then shuts down cleanly.
func (k *Kernel) Run(ctx context.Context) error {
	if err := k.Start(ctx); err != nil {
		return err
	}
	k.mu.Lock()
	results := k.serveResults
	remaining := len(k.serveEntries)
	k.mu.Unlock()

	shutdown := func() error {
		return k.Shutdown(context.WithoutCancel(ctx))
	}
	if remaining == 0 {
		<-ctx.Done()
		return shutdown()
	}
	for remaining > 0 {
		select {
		case <-ctx.Done():
			return shutdown()
		case result := <-results:
			remaining--
			if result.err != nil {
				serveErr := &HookError{Phase: Ready, Bundle: result.bundle, Err: result.err}
				return errors.Join(serveErr, shutdown())
			}
		}
	}
	return shutdown()
}

func (k *Kernel) unwindStart(parent context.Context, started, instantiated []string) []error {
	base := context.WithoutCancel(parent)
	var errs []error
	for _, id := range slices.Backward(started) {
		if err := runHookTimeout(base, k.bundles[id].Hooks.Stop, k.opts.StopTimeout, defaultStopTimeout); err != nil {
			errs = append(errs, &HookError{Phase: Stop, Bundle: id, Err: err})
		}
	}
	for _, id := range slices.Backward(instantiated) {
		if err := runHookTimeout(base, k.bundles[id].Hooks.Close, k.opts.StopTimeout, defaultStopTimeout); err != nil {
			errs = append(errs, &HookError{Phase: Stop, Bundle: id, Err: err})
		}
	}
	return errs
}

func (k *Kernel) doShutdown(ctx context.Context) error {
	k.mu.Lock()
	order := slices.Clone(k.order)
	bundles := k.bundles
	entries := slices.Clone(k.serveEntries)
	k.mu.Unlock()

	var errs []error
	k.setPhase(Drain)
	drainCtx, cancelDrain := timeoutContext(ctx, k.opts.DrainTimeout, defaultDrainTimeout)
	for _, id := range slices.Backward(order) {
		hook := bundles[id].Hooks.Drain
		if hook == nil {
			continue
		}
		if err := runHook(drainCtx, hook); err != nil {
			errs = append(errs, &HookError{Phase: Drain, Bundle: id, Err: err})
		}
	}
	for _, entry := range entries {
		entry.cancel()
	}
	if len(entries) > 0 {
		pending := make(map[string]struct{}, len(entries))
		for _, entry := range entries {
			pending[entry.bundle] = struct{}{}
		}
		drainExits := func() {
			for {
				select {
				case id := <-k.serveExited:
					delete(pending, id)
				default:
					return
				}
			}
		}
		recordPending := func(err error) {
			for _, entry := range entries {
				if _, ok := pending[entry.bundle]; ok {
					errs = append(errs, &HookError{Phase: Drain, Bundle: entry.bundle, Err: err})
				}
			}
		}
		for len(pending) > 0 {
			drainExits()
			if len(pending) == 0 {
				break
			}
			if err := drainCtx.Err(); err != nil {
				recordPending(err)
				break
			}
			select {
			case id := <-k.serveExited:
				delete(pending, id)
			case <-drainCtx.Done():
				drainExits()
				recordPending(drainCtx.Err())
				pending = make(map[string]struct{})
			}
		}
	}
	cancelDrain()

	k.setPhase(Stop)
	for _, id := range slices.Backward(order) {
		if err := runHookTimeout(ctx, bundles[id].Hooks.Stop, k.opts.StopTimeout, defaultStopTimeout); err != nil {
			errs = append(errs, &HookError{Phase: Stop, Bundle: id, Err: err})
		}
	}
	for _, id := range slices.Backward(order) {
		if err := runHookTimeout(ctx, bundles[id].Hooks.Close, k.opts.StopTimeout, defaultStopTimeout); err != nil {
			errs = append(errs, &HookError{Phase: Stop, Bundle: id, Err: err})
		}
	}
	return errors.Join(errs...)
}

func (k *Kernel) setPhase(phase Phase) {
	k.mu.Lock()
	k.phase = phase
	k.mu.Unlock()
}

func timeoutContext(parent context.Context, configured, fallback time.Duration) (context.Context, context.CancelFunc) {
	if configured < 0 {
		return parent, func() {}
	}
	if configured == 0 {
		configured = fallback
	}
	return context.WithTimeout(parent, configured)
}

func runHook(ctx context.Context, hook HookFunc) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if hook == nil {
		return nil
	}
	done := make(chan error, 1)
	go func() {
		done <- hook(ctx)
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		select {
		case err := <-done:
			return err
		default:
			return ctx.Err()
		}
	}
}

func runHookTimeout(parent context.Context, hook HookFunc, configured, fallback time.Duration) error {
	if hook == nil {
		return nil
	}
	ctx, cancel := timeoutContext(parent, configured, fallback)
	defer cancel()
	return runHook(ctx, hook)
}
