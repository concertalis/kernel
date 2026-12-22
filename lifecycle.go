package kernel

import (
	"cmp"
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

// serveRun is one running Serve hook. err may be read once done is closed.
//
//nolint:govet // fieldalignment: fields are read in order
type serveRun struct {
	bundle string
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

// hookRun is one Drain hook that has been called. late marks a hook first
// called after the drain deadline.
//
//nolint:govet // fieldalignment: fields are read in order
type hookRun struct {
	bundle string
	done   <-chan error
	late   bool
}

// Start runs Instantiate, Start and Ready hooks in dependency order, then
// launches each Serve hook in its own goroutine. A failure unwinds the started
// bundles in reverse order and closes the instantiated ones in reverse order.
//
// A hook that is running when ctx or StartTimeout ends gets up to StopTimeout to
// return before the unwind begins. If it succeeds in that time, its bundle is
// unwound like any other, and Start still fails.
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
		if phase != Ready { // the kernel is ready once these hooks have passed
			k.setPhase(phase)
		}
		for _, id := range k.order {
			bundle := k.bundles[id]
			succeeded, err := k.runStartHook(startCtx, hookOf(bundle))
			if succeeded && onSuccess != nil {
				onSuccess(id)
			}
			if err != nil {
				return &HookError{Phase: phase, Bundle: id, Err: err}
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

	k.mu.Lock()
	defer k.mu.Unlock()
	for _, id := range k.order {
		if hook := k.bundles[id].Hooks.Serve; hook != nil {
			k.serving = append(k.serving, startServe(id, hook)) //nolint:contextcheck // Serve outlives the context of Start
		}
	}
	k.state = stateRunning
	k.phase = Ready
	close(k.startDone)
	return nil
}

// startServe runs hook in its own goroutine until it returns or is cancelled.
func startServe(id string, hook HookFunc) *serveRun {
	ctx, cancel := context.WithCancel(context.Background())
	run := &serveRun{bundle: id, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer cancel()
		err := hook(ctx)
		if ctx.Err() == nil || !onlyCancelled(err) {
			run.err = err
		}
		close(run.done)
	}()
	return run
}

// onlyCancelled reports whether err says nothing beyond context.Canceled. An
// error that also carries another failure does not count.
func onlyCancelled(err error) bool {
	switch wrapped := err.(type) { //nolint:errorlint // walks the tree itself
	case interface{ Unwrap() []error }:
		for _, inner := range wrapped.Unwrap() {
			if !onlyCancelled(inner) {
				return false
			}
		}
		return true
	case interface{ Unwrap() error }:
		return onlyCancelled(wrapped.Unwrap())
	default:
		return err == context.Canceled //nolint:errorlint // a leaf of the tree
	}
}

// Shutdown drains, cancels and waits for Serve hooks, then stops and closes in
// reverse order. Concurrent calls wait for the first and return the same result.
//
// ctx and DrainTimeout limit draining only. When either ends, every Drain hook
// not yet called is called at once, and all hooks still running share up to
// StopTimeout to return. Every Stop and Close hook runs, even if ctx is already
// cancelled. The result includes every Serve failure.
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
// fails or every Serve hook returns, then shuts down and returns the result of
// Shutdown.
func (k *Kernel) Run(ctx context.Context) error {
	if err := k.Start(ctx); err != nil {
		return err
	}
	k.mu.Lock()
	serving := slices.Clone(k.serving)
	k.mu.Unlock()

	if len(serving) == 0 {
		<-ctx.Done()
	} else {
		waitServe(ctx, serving)
	}
	return k.Shutdown(context.WithoutCancel(ctx))
}

// waitServe returns when ctx ends, a Serve hook fails or all of them return.
func waitServe(ctx context.Context, serving []*serveRun) {
	returned := make(chan error, len(serving))
	for _, run := range serving {
		go func() {
			<-run.done
			returned <- run.err
		}()
	}
	for range serving {
		select {
		case <-ctx.Done():
			return
		case err := <-returned:
			if err != nil {
				return
			}
		}
	}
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
	base := context.WithoutCancel(ctx)
	drainErrs, serveErrs := k.drain(ctx)
	k.setPhase(Stop)
	return errors.Join(slices.Concat(serveErrs, drainErrs, k.unwindStart(base, k.order, k.order))...)
}

// drain calls every Drain hook in reverse order, cancels the Serve hooks and
// waits for both. It returns their failures separately.
func (k *Kernel) drain(ctx context.Context) (drainErrs, serveErrs []error) {
	drainCtx, cancelDrain := timeoutContext(ctx, k.opts.DrainTimeout, defaultDrainTimeout)
	defer cancelDrain()

	var pending []hookRun
	for _, id := range slices.Backward(k.order) {
		hook := k.bundles[id].Hooks.Drain
		if hook == nil {
			continue
		}
		run := hookRun{bundle: id, late: drainCtx.Err() != nil, done: callHook(drainCtx, hook)}
		if run.late {
			pending = append(pending, run)
			continue
		}
		if err, returned := waitFor(drainCtx, run.done); !returned {
			pending = append(pending, run)
		} else if err != nil {
			drainErrs = append(drainErrs, &HookError{Phase: Drain, Bundle: id, Err: err})
		}
	}

	overdue := drainCtx.Err() == nil // a Serve hook still running at the deadline had its chance
	for _, run := range k.serving {
		run.cancel()
	}
	var servePending []*serveRun
	for _, run := range k.serving {
		if _, returned := waitFor(drainCtx, run.done); !returned {
			servePending = append(servePending, run)
		}
	}

	if len(pending)+len(servePending) > 0 {
		cause := drainCtx.Err()
		grace, cancelGrace := timeoutContext(context.WithoutCancel(ctx), k.opts.StopTimeout, defaultStopTimeout)
		defer cancelGrace()
		for _, run := range pending {
			err, returned := waitFor(grace, run.done)
			if !returned || !run.late {
				err = withCause(cause, err)
			}
			if err != nil {
				drainErrs = append(drainErrs, &HookError{Phase: Drain, Bundle: run.bundle, Err: err})
			}
		}
		for _, run := range servePending {
			if _, returned := waitFor(grace, run.done); !returned || overdue {
				drainErrs = append(drainErrs, &HookError{Phase: Drain, Bundle: run.bundle, Err: cause})
			}
		}
	}

	for _, run := range k.serving {
		select {
		case <-run.done:
			if run.err != nil {
				serveErrs = append(serveErrs, &HookError{Phase: Ready, Bundle: run.bundle, Err: run.err})
			}
		default:
		}
	}
	return drainErrs, serveErrs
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

// runStartHook runs one hook of Start and reports whether the hook itself
// succeeded, which it may do too late for Start to succeed.
func (k *Kernel) runStartHook(ctx context.Context, hook HookFunc) (succeeded bool, err error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return false, ctxErr
	}
	if hook == nil {
		return true, nil
	}
	done := callHook(ctx, hook)
	err, returned := waitFor(ctx, done)
	cause := ctx.Err()
	if cause == nil {
		return err == nil, err
	}
	if !returned {
		grace, cancel := timeoutContext(context.WithoutCancel(ctx), k.opts.StopTimeout, defaultStopTimeout)
		defer cancel()
		err, returned = waitFor(grace, done)
	}
	return returned && err == nil, withCause(cause, err)
}

// withCause adds the context error that ended a hook's time to the hook's own
// error, unless the hook already reported it.
func withCause(cause, err error) error {
	if err == nil || errors.Is(err, cause) {
		return cmp.Or(err, cause)
	}
	return errors.Join(cause, err)
}

// callHook calls hook in its own goroutine. Go cannot end a hook that ignores
// its context, so the goroutine may outlive the wait for it.
func callHook(ctx context.Context, hook HookFunc) <-chan error {
	done := make(chan error, 1)
	go func() { done <- hook(ctx) }()
	return done
}

// waitFor waits for a value from done until ctx ends. A value that is already
// there wins over an ended context.
func waitFor[T any](ctx context.Context, done <-chan T) (value T, returned bool) {
	select {
	case value = <-done:
		return value, true
	case <-ctx.Done():
	}
	select {
	case value = <-done:
		return value, true
	default:
		return value, false
	}
}

func runHookTimeout(parent context.Context, hook HookFunc, configured, fallback time.Duration) error {
	if hook == nil {
		return nil
	}
	ctx, cancel := timeoutContext(parent, configured, fallback)
	defer cancel()
	if err, returned := waitFor(ctx, callHook(ctx, hook)); returned {
		return err
	}
	return ctx.Err()
}
