package kernel

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
)

//nolint:govet // fieldalignment: the mutex guards the events slice
type eventLog struct {
	mu     sync.Mutex
	events []string
}

func (l *eventLog) add(event string) {
	l.mu.Lock()
	l.events = append(l.events, event)
	l.mu.Unlock()
}

func (l *eventLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.events...)
}

func (l *eventLog) only(prefixes ...string) []string {
	var out []string
	for _, event := range l.all() {
		for _, prefix := range prefixes {
			if strings.HasPrefix(event, prefix) {
				out = append(out, event)
				break
			}
		}
	}
	return out
}

func TestHookError(t *testing.T) {
	t.Parallel()

	cause := errors.New("boom")
	hookErr := &HookError{Phase: Start, Bundle: "app.a", Err: cause}
	if got, want := hookErr.Error(), "start hook failed for app.a: boom"; got != want {
		t.Errorf("Error: got %q, want %q", got, want)
	}
	if !errors.Is(hookErr, cause) {
		t.Error("errors.Is(hook error, cause): got false, want true")
	}
	wrapped := fmt.Errorf("outer: %w", hookErr)
	var target *HookError
	if !errors.As(wrapped, &target) || target != hookErr {
		t.Errorf("errors.As wrapped: got %v, want the hook error", target)
	}
	if !strings.Contains((&HookError{Phase: Drain, Bundle: "b"}).Error(), "<nil>") {
		t.Error("HookError with nil Err should render <nil>")
	}
	joined := errors.Join(errors.New("first"), hookErr)
	if !errors.Is(joined, cause) {
		t.Error("errors.Is through join: got false, want true")
	}
}

func TestStartAndShutdownOrderAndPhases(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := &eventLog{}
		var k *Kernel
		record := func(id, action string) HookFunc {
			return func(context.Context) error {
				log.add(id + ":" + action + ":" + k.Phase().String())
				return nil
			}
		}
		makeBundle := func(id string, requires ...string) Bundle {
			return Bundle{
				ID:       id,
				Requires: requires,
				Hooks: Hooks{
					Instantiate: record(id, "instantiate"),
					Start:       record(id, "start"),
					Ready:       record(id, "ready"),
					Serve: func(ctx context.Context) error {
						log.add(id + ":serve:" + k.Phase().String())
						<-ctx.Done()
						log.add(id + ":serve-done")
						return nil
					},
					Drain: record(id, "drain"),
					Stop:  record(id, "stop"),
					Close: record(id, "close"),
				},
			}
		}
		bundles := []Bundle{
			makeBundle("app.c", "app.b"),
			makeBundle("app.a"),
			makeBundle("app.b", "app.a"),
		}
		var err error
		k, err = New(bundles, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if got := k.Phase(); got != ValidateGraph {
			t.Fatalf("Phase after New: got %s, want %s", got, ValidateGraph)
		}
		if startErr := k.Start(context.Background()); startErr != nil {
			t.Fatalf("Start: %v", startErr)
		}
		if got := k.Phase(); got != Ready {
			t.Errorf("Phase after Start: got %s, want %s", got, Ready)
		}
		synctest.Wait()
		if shutdownErr := k.Shutdown(context.Background()); shutdownErr != nil {
			t.Fatalf("Shutdown: %v", shutdownErr)
		}
		if got := k.Phase(); got != Stop {
			t.Errorf("Phase after Shutdown: got %s, want %s", got, Stop)
		}

		wantNonServe := []string{
			"app.a:instantiate:instantiate", "app.b:instantiate:instantiate", "app.c:instantiate:instantiate",
			"app.a:start:start", "app.b:start:start", "app.c:start:start",
			"app.a:ready:ready", "app.b:ready:ready", "app.c:ready:ready",
			"app.c:drain:drain", "app.b:drain:drain", "app.a:drain:drain",
			"app.c:stop:stop", "app.b:stop:stop", "app.a:stop:stop",
			"app.c:close:stop", "app.b:close:stop", "app.a:close:stop",
		}
		var gotNonServe []string
		for _, event := range log.all() {
			if strings.Contains(event, ":serve:") || strings.Contains(event, ":serve-done") {
				continue
			}
			gotNonServe = append(gotNonServe, event)
		}
		if strings.Join(gotNonServe, "\n") != strings.Join(wantNonServe, "\n") {
			t.Errorf("hook order and phases:\ngot:\n%s\nwant:\n%s", strings.Join(gotNonServe, "\n"), strings.Join(wantNonServe, "\n"))
		}

		events := log.all()
		indexOf := func(event string) int {
			for i, candidate := range events {
				if candidate == event {
					return i
				}
			}
			return -1
		}
		lastDrain := indexOf("app.a:drain:drain")
		firstStop := indexOf("app.c:stop:stop")
		for _, id := range []string{"app.a", "app.b", "app.c"} {
			if indexOf(id+":serve:ready") < 0 {
				t.Errorf("Serve %s did not observe the ready phase in %v", id, events)
			}
			done := indexOf(id + ":serve-done")
			if done < 0 {
				t.Errorf("Serve %s did not exit in %v", id, events)
			}
			if done <= lastDrain {
				t.Errorf("Serve %s exited before draining finished: %v", id, events)
			}
			if done >= firstStop {
				t.Errorf("Serve %s was still running when Stop hooks started: %v", id, events)
			}
		}
	})
}

func TestStartFailureStopsStartedInReverse(t *testing.T) {
	t.Parallel()

	cause := errors.New("start failed")
	log := &eventLog{}
	makeBundle := func(id string, requires ...string) Bundle {
		return Bundle{
			ID:       id,
			Requires: requires,
			Hooks: Hooks{
				Instantiate: func(context.Context) error { log.add("inst:" + id); return nil },
				Start: func(context.Context) error {
					log.add("start:" + id)
					if id == "app.c" {
						return cause
					}
					return nil
				},
				Ready: func(context.Context) error { log.add("ready:" + id); return nil },
				Serve: func(context.Context) error { log.add("serve:" + id); return nil },
				Drain: func(context.Context) error { log.add("drain:" + id); return nil },
				Stop:  func(context.Context) error { log.add("stop:" + id); return nil },
				Close: func(context.Context) error { log.add("close:" + id); return nil },
			},
		}
	}
	k, err := New([]Bundle{makeBundle("app.c", "app.b"), makeBundle("app.b", "app.a"), makeBundle("app.a")}, Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	err = k.Start(context.Background())
	if err == nil {
		t.Fatal("Start: got nil, want an error")
	}
	if !errors.Is(err, cause) {
		t.Errorf("Start error %v does not wrap the hook failure", err)
	}
	var hookErr *HookError
	if !errors.As(err, &hookErr) {
		t.Fatalf("Start error %v is not a HookError", err)
	}
	if hookErr.Phase != Start || hookErr.Bundle != "app.c" {
		t.Errorf("HookError: got phase %s bundle %s, want start app.c", hookErr.Phase, hookErr.Bundle)
	}
	want := []string{
		"inst:app.a", "inst:app.b", "inst:app.c",
		"start:app.a", "start:app.b", "start:app.c",
		"stop:app.b", "stop:app.a",
		"close:app.c", "close:app.b", "close:app.a",
	}
	if got := strings.Join(log.all(), ","); got != strings.Join(want, ",") {
		t.Errorf("events:\ngot:  %s\nwant: %s", got, strings.Join(want, ","))
	}
	if got := k.Phase(); got != Stop {
		t.Errorf("Phase after failed Start: got %s, want %s", got, Stop)
	}
	if startErr := k.Start(context.Background()); !errors.Is(startErr, ErrStopped) {
		t.Errorf("Start after failed Start: got %v, want ErrStopped", startErr)
	}
}

func TestStartFailureJoinsCleanupErrors(t *testing.T) {
	t.Parallel()

	errStart := errors.New("start failed")
	errStop := errors.New("stop failed")
	errClose := errors.New("close failed")
	log := &eventLog{}
	makeBundle := func(id string, requires ...string) Bundle {
		return Bundle{
			ID:       id,
			Requires: requires,
			Hooks: Hooks{
				Instantiate: func(context.Context) error { log.add("inst:" + id); return nil },
				Start: func(context.Context) error {
					log.add("start:" + id)
					if id == "app.c" {
						return errStart
					}
					return nil
				},
				Stop: func(context.Context) error {
					log.add("stop:" + id)
					if id == "app.b" {
						return errStop
					}
					return nil
				},
				Close: func(context.Context) error {
					log.add("close:" + id)
					if id == "app.c" {
						return errClose
					}
					return nil
				},
			},
		}
	}
	k, err := New([]Bundle{makeBundle("app.c", "app.b"), makeBundle("app.b", "app.a"), makeBundle("app.a")}, Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	err = k.Start(context.Background())
	if err == nil {
		t.Fatal("Start: got nil, want an error")
	}
	for _, want := range []error{errStart, errStop, errClose} {
		if !errors.Is(err, want) {
			t.Errorf("Start error %v does not include %v", err, want)
		}
	}
	for _, text := range []string{
		"start hook failed for app.c: start failed",
		"stop hook failed for app.b: stop failed",
		"stop hook failed for app.c: close failed",
	} {
		if !strings.Contains(err.Error(), text) {
			t.Errorf("Start error %q does not contain %q", err, text)
		}
	}
	if !strings.HasPrefix(err.Error(), "start hook failed for app.c: start failed") {
		t.Errorf("Start error %q does not put the first failure first", err)
	}
	want := []string{
		"inst:app.a", "inst:app.b", "inst:app.c",
		"start:app.a", "start:app.b", "start:app.c",
		"stop:app.b", "stop:app.a",
		"close:app.c", "close:app.b", "close:app.a",
	}
	if got := strings.Join(log.all(), ","); got != strings.Join(want, ",") {
		t.Errorf("cleanup did not continue after failures:\ngot:  %s\nwant: %s", got, strings.Join(want, ","))
	}
}

func TestStartCancellationDuringStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := &eventLog{}
		entered := make(chan struct{})
		makeBundle := func(id string, start HookFunc) Bundle {
			return Bundle{
				ID: id,
				Hooks: Hooks{
					Instantiate: func(context.Context) error { log.add("inst:" + id); return nil },
					Start:       start,
					Stop: func(ctx context.Context) error {
						log.add(fmt.Sprintf("stop:%s:%v", id, ctx.Err()))
						return nil
					},
					Close: func(ctx context.Context) error {
						log.add(fmt.Sprintf("close:%s:%v", id, ctx.Err()))
						return nil
					},
				},
			}
		}
		bundles := []Bundle{
			makeBundle("app.a", func(context.Context) error { log.add("start:app.a"); return nil }),
			makeBundle("app.b", func(ctx context.Context) error {
				log.add("start:app.b")
				close(entered)
				<-ctx.Done()
				return ctx.Err()
			}),
		}
		k, err := New(bundles, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		result := make(chan error, 1)
		go func() { result <- k.Start(ctx) }()
		<-entered
		cancel()
		err = <-result
		if err == nil {
			t.Fatal("Start: got nil, want an error")
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Start error %v does not wrap context.Canceled", err)
		}
		var hookErr *HookError
		if !errors.As(err, &hookErr) || hookErr.Phase != Start || hookErr.Bundle != "app.b" {
			t.Errorf("Start error %v is not a start HookError for app.b", err)
		}
		gotCleanup := log.only("stop:", "close:")
		wantCleanup := []string{"stop:app.a:<nil>", "close:app.b:<nil>", "close:app.a:<nil>"}
		if strings.Join(gotCleanup, ",") != strings.Join(wantCleanup, ",") {
			t.Errorf("cleanup after cancellation:\ngot:  %v\nwant: %v", gotCleanup, wantCleanup)
		}
		for _, event := range log.all() {
			if strings.HasPrefix(event, "ready:") || strings.HasPrefix(event, "serve:") {
				t.Errorf("later-stage hook ran after start failure: %v", log.all())
			}
		}
	})
}

func TestServeFailureStopsRuntime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cause := errors.New("serve failed")
		log := &eventLog{}
		entered := make(chan struct{})
		trigger := make(chan struct{})
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{
				Serve: func(context.Context) error {
					close(entered)
					<-trigger
					return cause
				},
				Drain: func(context.Context) error { log.add("drain"); return nil },
				Stop:  func(context.Context) error { log.add("stop"); return nil },
				Close: func(context.Context) error { log.add("close"); return nil },
			},
		}}, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		result := make(chan error, 1)
		go func() { result <- k.Run(context.Background()) }()
		<-entered
		close(trigger)
		err = <-result
		if err == nil {
			t.Fatal("Run: got nil, want a serve error")
		}
		if !errors.Is(err, cause) {
			t.Errorf("Run error %v does not wrap the serve error", err)
		}
		var hookErr *HookError
		if !errors.As(err, &hookErr) || hookErr.Phase != Ready || hookErr.Bundle != "app.a" {
			t.Errorf("Run error %v is not a ready HookError for app.a", err)
		}
		if got, want := strings.Join(log.all(), ","), "drain,stop,close"; got != want {
			t.Errorf("shutdown after serve error: got %q, want %q", got, want)
		}
		if got := k.Phase(); got != Stop {
			t.Errorf("Phase after Run: got %s, want %s", got, Stop)
		}
	})
}

func TestServeReturningNilEndsRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := &eventLog{}
		entered := make(chan struct{})
		trigger := make(chan struct{})
		k, err := New([]Bundle{{
			ID: "app.console",
			Hooks: Hooks{
				Serve: func(context.Context) error {
					close(entered)
					<-trigger
					log.add("serve-returned")
					return nil
				},
				Stop:  func(context.Context) error { log.add("stop"); return nil },
				Close: func(context.Context) error { log.add("close"); return nil },
			},
		}}, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		result := make(chan error, 1)
		go func() { result <- k.Run(context.Background()) }()
		<-entered
		close(trigger)
		if runErr := <-result; runErr != nil {
			t.Fatalf("Run: %v", runErr)
		}
		if got, want := strings.Join(log.all(), ","), "serve-returned,stop,close"; got != want {
			t.Errorf("events: got %q, want %q", got, want)
		}
	})
}

func TestRunWaitsForAllServeHooks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := &eventLog{}
		enteredA := make(chan struct{})
		enteredB := make(chan struct{})
		triggerA := make(chan struct{})
		triggerB := make(chan struct{})
		k, err := New([]Bundle{
			{ID: "app.a", Hooks: Hooks{Serve: func(context.Context) error {
				close(enteredA)
				<-triggerA
				log.add("serve-a")
				return nil
			}}},
			{ID: "app.b", Hooks: Hooks{Serve: func(context.Context) error {
				close(enteredB)
				<-triggerB
				log.add("serve-b")
				return nil
			}}},
		}, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		result := make(chan error, 1)
		go func() { result <- k.Run(context.Background()) }()
		<-enteredA
		<-enteredB
		close(triggerA)
		synctest.Wait()
		select {
		case err := <-result:
			t.Fatalf("Run returned before all Serve hooks returned: %v", err)
		default:
		}
		close(triggerB)
		if runErr := <-result; runErr != nil {
			t.Fatalf("Run: %v", runErr)
		}
		got := log.all()
		if strings.Join(got, ",") != "serve-a,serve-b" {
			t.Errorf("serve events: got %v, want serve-a then serve-b", got)
		}
	})
}

func TestRunWithNoServeWaitsForContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := &eventLog{}
		ready := make(chan struct{})
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{
				Ready: func(context.Context) error { close(ready); return nil },
				Stop: func(ctx context.Context) error {
					log.add(fmt.Sprintf("stop:%v", ctx.Err()))
					return nil
				},
				Close: func(ctx context.Context) error {
					log.add(fmt.Sprintf("close:%v", ctx.Err()))
					return nil
				},
			},
		}}, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		result := make(chan error, 1)
		go func() { result <- k.Run(ctx) }()
		<-ready
		synctest.Wait()
		select {
		case err := <-result:
			t.Fatalf("Run returned before context cancellation: %v", err)
		default:
		}
		cancel()
		if runErr := <-result; runErr != nil {
			t.Fatalf("Run: %v", runErr)
		}
		if got, want := strings.Join(log.all(), ","), "stop:<nil>,close:<nil>"; got != want {
			t.Errorf("shutdown hooks got %q, want %q", got, want)
		}
	})
}

func TestRunCancelDuringServeIgnoresServeCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := &eventLog{}
		entered := make(chan struct{})
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{
				Serve: func(ctx context.Context) error {
					close(entered)
					<-ctx.Done()
					log.add("serve-cancelled")
					return ctx.Err()
				},
				Stop: func(ctx context.Context) error {
					log.add(fmt.Sprintf("stop:%v", ctx.Err()))
					return nil
				},
			},
		}}, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		result := make(chan error, 1)
		go func() { result <- k.Run(ctx) }()
		<-entered
		cancel()
		if err := <-result; err != nil {
			t.Fatalf("Run after normal cancellation: %v", err)
		}
		if got, want := strings.Join(log.all(), ","), "serve-cancelled,stop:<nil>"; got != want {
			t.Errorf("events: got %q, want %q", got, want)
		}
	})
}

func TestConcurrentShutdownReturnsSameResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cause := errors.New("stop failed")
		release := make(chan struct{})
		var stopCalls atomic.Int32
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{Stop: func(context.Context) error {
				stopCalls.Add(1)
				<-release
				return cause
			}},
		}}, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if startErr := k.Start(context.Background()); startErr != nil {
			t.Fatalf("Start: %v", startErr)
		}
		results := make(chan error, 3)
		for range 3 {
			go func() { results <- k.Shutdown(context.Background()) }()
		}
		synctest.Wait()
		if got := stopCalls.Load(); got != 1 {
			t.Errorf("Stop hook started %d times, want 1", got)
		}
		close(release)
		var first error
		for i := range 3 {
			err := <-results
			if !errors.Is(err, cause) {
				t.Errorf("Shutdown result %d: got %v, want the stop failure", i, err)
			}
			if i == 0 {
				first = err
			} else if !errors.Is(err, first) || !errors.Is(first, err) || err.Error() != first.Error() {
				t.Errorf("concurrent Shutdown returned a different result: %v vs %v", err, first)
			}
		}
		again := k.Shutdown(context.Background())
		if !errors.Is(again, first) || !errors.Is(first, again) || again.Error() != first.Error() {
			t.Errorf("later Shutdown returned a different result: %v vs %v", again, first)
		}
		if got := stopCalls.Load(); got != 1 {
			t.Errorf("Stop hook ran %d times in total, want 1", got)
		}
	})
}

func TestShutdownContinuesAfterFailure(t *testing.T) {
	t.Parallel()

	errStop := errors.New("stop failed")
	errClose := errors.New("close failed")
	log := &eventLog{}
	makeBundle := func(id string) Bundle {
		return Bundle{
			ID: id,
			Hooks: Hooks{
				Drain: func(context.Context) error { log.add("drain:" + id); return nil },
				Stop: func(context.Context) error {
					log.add("stop:" + id)
					if id == "app.b" {
						return errStop
					}
					return nil
				},
				Close: func(context.Context) error {
					log.add("close:" + id)
					if id == "app.b" {
						return errClose
					}
					return nil
				},
			},
		}
	}
	k, err := New([]Bundle{makeBundle("app.a"), makeBundle("app.b")}, Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if startErr := k.Start(context.Background()); startErr != nil {
		t.Fatalf("Start: %v", startErr)
	}
	err = k.Shutdown(context.Background())
	if err == nil {
		t.Fatal("Shutdown: got nil, want an error")
	}
	if !errors.Is(err, errStop) || !errors.Is(err, errClose) {
		t.Errorf("Shutdown error %v does not include both failures", err)
	}
	want := "drain:app.b,drain:app.a,stop:app.b,stop:app.a,close:app.b,close:app.a"
	if got := strings.Join(log.all(), ","); got != want {
		t.Errorf("events: got %q, want %q", got, want)
	}
}

func TestLifecycleStateRules(t *testing.T) {
	t.Run("shutdown before start", func(t *testing.T) {
		t.Parallel()
		k, err := New([]Bundle{{ID: "app.a"}}, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if shutdownErr := k.Shutdown(context.Background()); shutdownErr != nil {
			t.Fatalf("Shutdown before Start: %v", shutdownErr)
		}
		if got := k.Phase(); got != Stop {
			t.Errorf("Phase: got %s, want %s", got, Stop)
		}
		if startErr := k.Start(context.Background()); !errors.Is(startErr, ErrStopped) {
			t.Errorf("Start after Shutdown: got %v, want ErrStopped", startErr)
		}
		if shutdownErr := k.Shutdown(context.Background()); shutdownErr != nil {
			t.Errorf("second Shutdown: got %v, want nil", shutdownErr)
		}
	})

	t.Run("second start while running", func(t *testing.T) {
		t.Parallel()
		entered := make(chan struct{})
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{Serve: func(ctx context.Context) error {
				close(entered)
				<-ctx.Done()
				return nil
			}},
		}}, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if startErr := k.Start(context.Background()); startErr != nil {
			t.Fatalf("Start: %v", startErr)
		}
		<-entered
		if startErr := k.Start(context.Background()); !errors.Is(startErr, ErrAlreadyStarted) {
			t.Errorf("second Start: got %v, want ErrAlreadyStarted", startErr)
		}
		if shutdownErr := k.Shutdown(context.Background()); shutdownErr != nil {
			t.Fatalf("Shutdown: %v", shutdownErr)
		}
		if startErr := k.Start(context.Background()); !errors.Is(startErr, ErrStopped) {
			t.Errorf("Start after Shutdown: got %v, want ErrStopped", startErr)
		}
	})

	t.Run("failed start leaves stopped", func(t *testing.T) {
		t.Parallel()
		cause := errors.New("start failed")
		k, err := New([]Bundle{{
			ID:    "app.a",
			Hooks: Hooks{Start: func(context.Context) error { return cause }},
		}}, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if startErr := k.Start(context.Background()); !errors.Is(startErr, cause) {
			t.Fatalf("Start: got %v, want the hook failure", startErr)
		}
		if startErr := k.Start(context.Background()); !errors.Is(startErr, ErrStopped) {
			t.Errorf("Start after failed Start: got %v, want ErrStopped", startErr)
		}
		if shutdownErr := k.Shutdown(context.Background()); shutdownErr != nil {
			t.Errorf("Shutdown after failed Start: got %v, want nil", shutdownErr)
		}
	})

	t.Run("shutdown during start waits", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			log := &eventLog{}
			entered := make(chan struct{})
			release := make(chan struct{})
			k, err := New([]Bundle{{
				ID: "app.a",
				Hooks: Hooks{
					Start: func(context.Context) error {
						close(entered)
						<-release
						return nil
					},
					Stop:  func(context.Context) error { log.add("stop"); return nil },
					Close: func(context.Context) error { log.add("close"); return nil },
				},
			}}, Options{})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			startResult := make(chan error, 1)
			go func() { startResult <- k.Start(context.Background()) }()
			<-entered
			shutdownResult := make(chan error, 1)
			go func() { shutdownResult <- k.Shutdown(context.Background()) }()
			synctest.Wait()
			close(release)
			if startErr := <-startResult; startErr != nil {
				t.Fatalf("Start: %v", startErr)
			}
			if shutdownErr := <-shutdownResult; shutdownErr != nil {
				t.Fatalf("Shutdown: %v", shutdownErr)
			}
			if got, want := strings.Join(log.all(), ","), "stop,close"; got != want {
				t.Errorf("events: got %q, want %q", got, want)
			}
		})
	})

	t.Run("shutdown after failed start returns nil", func(t *testing.T) {
		t.Parallel()
		cause := errors.New("instantiate failed")
		k, err := New([]Bundle{{
			ID:    "app.a",
			Hooks: Hooks{Instantiate: func(context.Context) error { return cause }},
		}}, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := k.Start(context.Background()); !errors.Is(err, cause) {
			t.Fatalf("Start: got %v, want the hook failure", err)
		}
		if shutdownErr := k.Shutdown(context.Background()); shutdownErr != nil {
			t.Errorf("Shutdown after failed Start: got %v, want nil", shutdownErr)
		}
	})
}

func TestNoGoroutineLeftBehindAfterCleanStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var active atomic.Int32
		entered := make(chan struct{})
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{Serve: func(ctx context.Context) error {
				active.Add(1)
				defer active.Add(-1)
				close(entered)
				<-ctx.Done()
				return nil
			}},
		}}, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		result := make(chan error, 1)
		go func() { result <- k.Run(ctx) }()
		<-entered
		if got := active.Load(); got != 1 {
			t.Errorf("active Serve goroutines: got %d, want 1", got)
		}
		cancel()
		if runErr := <-result; runErr != nil {
			t.Fatalf("Run: %v", runErr)
		}
		if got := active.Load(); got != 0 {
			t.Errorf("Serve goroutine still running after Shutdown: %d", got)
		}
	})
}
