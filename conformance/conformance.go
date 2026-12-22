// Package conformance holds reusable checks a bundle author runs to prove a
// bundle follows the kernel lifecycle contract. A caller passes its own testing
// handle, so this package imports no test framework and depends only on the
// kernel root.
package conformance

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/concertalis/kernel"
)

// Reporter is the part of testing.TB the checks use. *testing.T satisfies it.
type Reporter interface {
	Helper()
	Errorf(format string, args ...any)
}

// Report collects failures in a slice for a caller that has no testing handle.
type Report struct {
	Failures []string
}

// Helper satisfies Reporter.
func (*Report) Helper() {}

// Errorf satisfies Reporter.
func (r *Report) Errorf(format string, args ...any) {
	r.Failures = append(r.Failures, fmt.Sprintf(format, args...))
}

// Err reports whether any check failed.
func (r *Report) Err() error {
	if len(r.Failures) == 0 {
		return nil
	}
	return errors.New("conformance: " + strings.Join(r.Failures, "; "))
}

// FixtureBundle returns a fresh bundle that satisfies every conformance check.
// It declares a requirement so the checks exercise placeholder dependencies.
func FixtureBundle() kernel.Bundle {
	noop := func(context.Context) error { return nil }
	return kernel.Bundle{
		ID:       "app.fixture",
		Requires: []string{"app.fixture.base"},
		Roles:    []kernel.Role{kernel.RoleConsole},
		Hooks: kernel.Hooks{
			Instantiate: noop,
			Start:       noop,
			Ready:       noop,
			Serve: func(ctx context.Context) error {
				<-ctx.Done()
				return nil
			},
			Drain: noop,
			Stop:  noop,
			Close: noop,
		},
	}
}

// All runs every conformance check against fresh bundles returned by newBundle.
func All(r Reporter, newBundle func() kernel.Bundle) {
	r.Helper()
	if newBundle == nil {
		r.Errorf("All: newBundle is nil")
		return
	}
	validate(r, newBundle)
	lifecycle(r, newBundle)
	cancellation(r, newBundle)
	newRunsNoHooks(r, newBundle)
}

func validate(r Reporter, newBundle func() kernel.Bundle) {
	r.Helper()
	if err := newBundle().Validate(); err != nil {
		r.Errorf("Validate: %v", err)
	}
}

// withRequirements returns the bundle plus minimal placeholder bundles for its
// requirements, so a valid bundle with dependencies can be tested standalone.
func withRequirements(bundle kernel.Bundle) []kernel.Bundle {
	bundles := make([]kernel.Bundle, 0, len(bundle.Requires)+1)
	bundles = append(bundles, bundle)
	for _, required := range bundle.Requires {
		bundles = append(bundles, kernel.Bundle{ID: required})
	}
	return bundles
}

func lifecycle(r Reporter, newBundle func() kernel.Bundle) {
	r.Helper()
	k, err := kernel.New(withRequirements(newBundle()), kernel.Options{})
	if err != nil {
		r.Errorf("Lifecycle: New: %v", err)
		return
	}
	if err := k.Start(context.Background()); err != nil {
		r.Errorf("Lifecycle: Start: %v", err)
	}
	if err := k.Shutdown(context.Background()); err != nil {
		r.Errorf("Lifecycle: Shutdown: %v", err)
	}
}

// returnTimeout is how long a hook may take to return after its context ends.
const returnTimeout = 5 * time.Second

func cancellation(r Reporter, newBundle func() kernel.Bundle) {
	r.Helper()
	for _, name := range []string{"Instantiate", "Start", "Ready"} {
		cancelDuring(r, newBundle(), name)
	}
}

// cancelDuring cancels the start just before the named hook runs. The hook must
// return in time, and the bundle must then clean up without an error.
func cancelDuring(r Reporter, bundle kernel.Bundle, name string) {
	r.Helper()
	hook := map[string]*kernel.HookFunc{
		"Instantiate": &bundle.Hooks.Instantiate,
		"Start":       &bundle.Hooks.Start,
		"Ready":       &bundle.Hooks.Ready,
	}[name]
	original := *hook
	if original == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var returned atomic.Bool
	*hook = func(ctx context.Context) error {
		cancel()
		defer returned.Store(true)
		// The hook's own error is expected here; a failed cleanup is not.
		if original(ctx) != nil {
			return context.Canceled
		}
		return nil
	}
	k, err := kernel.New(withRequirements(bundle), kernel.Options{StopTimeout: returnTimeout})
	if err != nil {
		return // the lifecycle check reports it
	}
	err = k.Start(ctx)
	if !returned.Load() {
		r.Errorf("Cancellation: %s hook did not return within %s of being cancelled", name, returnTimeout)
		return
	}
	var hookErr *kernel.HookError
	if !errors.As(err, &hookErr) || !errors.Is(err, context.Canceled) {
		r.Errorf("Cancellation: %s: Start error %v does not wrap context.Canceled", name, err)
		return
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok && len(joined.Unwrap()) > 1 {
		r.Errorf("Cancellation: cleanup after cancelling the %s hook: %v", name, errors.Join(joined.Unwrap()[1:]...))
	}
}

func newRunsNoHooks(r Reporter, newBundle func() kernel.Bundle) {
	r.Helper()
	bundle := newBundle()
	var calls atomic.Int64
	wrap := func(original kernel.HookFunc) kernel.HookFunc {
		return func(ctx context.Context) error {
			calls.Add(1)
			if original != nil {
				return original(ctx)
			}
			return nil
		}
	}
	bundle.Hooks = kernel.Hooks{
		Instantiate: wrap(bundle.Hooks.Instantiate),
		Start:       wrap(bundle.Hooks.Start),
		Ready:       wrap(bundle.Hooks.Ready),
		Serve:       wrap(bundle.Hooks.Serve),
		Drain:       wrap(bundle.Hooks.Drain),
		Stop:        wrap(bundle.Hooks.Stop),
		Close:       wrap(bundle.Hooks.Close),
	}
	if _, err := kernel.New(withRequirements(bundle), kernel.Options{}); err != nil {
		r.Errorf("NewRunsNoHooks: New: %v", err)
		return
	}
	if got := calls.Load(); got != 0 {
		r.Errorf("NewRunsNoHooks: New ran %d hooks, want 0", got)
	}
}

// FrameworkFree reports an error when dir/go.mod requires or replaces the
// framework distribution.
func FrameworkFree(dir string) error {
	path := filepath.Join(dir, "go.mod")
	// #nosec G304 -- path is <dir>/go.mod for a module the caller named.
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		for field := range strings.FieldsSeq(line) {
			if field == "github.com/concertalis/concertalis" || strings.HasPrefix(field, "github.com/concertalis/concertalis/") {
				return fmt.Errorf("%s names the framework distribution %s", path, field)
			}
		}
	}
	return nil
}
