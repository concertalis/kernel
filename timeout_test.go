package kernel

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestStartTimeoutDefault(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var closeCtxErr error
		closeRan := false
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{
				Start: func(context.Context) error {
					<-release
					return nil
				},
				Close: func(ctx context.Context) error {
					closeRan = true
					closeCtxErr = ctx.Err()
					return nil
				},
			},
		}}, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		started := time.Now()
		err = k.Start(context.Background())
		elapsed := time.Since(started)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Start: got %v, want DeadlineExceeded", err)
		}
		var hookErr *HookError
		if !errors.As(err, &hookErr) || hookErr.Phase != Start || hookErr.Bundle != "app.a" {
			t.Errorf("Start error %v is not a start HookError for app.a", err)
		}
		if elapsed != 40*time.Second {
			t.Errorf("Start timeout elapsed: got %s, want 30s and 10s for the hook to return", elapsed)
		}
		if !closeRan {
			t.Error("Close hook did not run after start timeout")
		}
		if closeCtxErr != nil {
			t.Errorf("Close hook got a cancelled context: %v", closeCtxErr)
		}
		close(release)
		synctest.Wait()
	})
}

func TestStartTimeoutCustom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		finished := make(chan struct{})
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{Start: func(context.Context) error {
				time.Sleep(10 * time.Second)
				close(finished)
				return nil
			}},
		}}, Options{StartTimeout: 5 * time.Second, StopTimeout: 2 * time.Second})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		started := time.Now()
		err = k.Start(context.Background())
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Start: got %v, want DeadlineExceeded", err)
		}
		if elapsed := time.Since(started); elapsed != 7*time.Second {
			t.Errorf("Start timeout elapsed: got %s, want 7s", elapsed)
		}
		select {
		case <-finished:
			t.Fatal("Start waited for a hook that ignored its context")
		default:
		}
		time.Sleep(6 * time.Second)
		<-finished
		synctest.Wait()
	})
}

func TestStartTimeoutNegativeNoDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered := make(chan struct{})
		release := make(chan struct{})
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{Start: func(context.Context) error {
				close(entered)
				<-release
				return nil
			}},
		}}, Options{StartTimeout: -1})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		result := make(chan error, 1)
		go func() { result <- k.Start(context.Background()) }()
		<-entered
		time.Sleep(24 * time.Hour)
		select {
		case err := <-result:
			t.Fatalf("Start returned early with negative StartTimeout: %v", err)
		default:
		}
		close(release)
		if err := <-result; err != nil {
			t.Fatalf("Start: %v", err)
		}
		if shutdownErr := k.Shutdown(context.Background()); shutdownErr != nil {
			t.Fatalf("Shutdown: %v", shutdownErr)
		}
	})
}

func TestDrainBeforeDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		closeRan := false
		drainRan := false
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{
				Drain: func(context.Context) error {
					drainRan = true
					time.Sleep(4 * time.Second)
					return nil
				},
				Close: func(context.Context) error { closeRan = true; return nil },
			},
		}}, Options{DrainTimeout: 10 * time.Second})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if startErr := k.Start(context.Background()); startErr != nil {
			t.Fatalf("Start: %v", startErr)
		}
		started := time.Now()
		if shutdownErr := k.Shutdown(context.Background()); shutdownErr != nil {
			t.Fatalf("Shutdown: %v", shutdownErr)
		}
		if elapsed := time.Since(started); elapsed != 4*time.Second {
			t.Errorf("Shutdown elapsed: got %s, want 4s", elapsed)
		}
		if !drainRan || !closeRan {
			t.Errorf("hooks: drainRan=%v closeRan=%v, want both true", drainRan, closeRan)
		}
	})
}

func TestDrainAtDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		closeRan := false
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{
				Drain: func(ctx context.Context) error {
					<-ctx.Done()
					return ctx.Err()
				},
				Close: func(context.Context) error { closeRan = true; return nil },
			},
		}}, Options{DrainTimeout: 10 * time.Second})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if startErr := k.Start(context.Background()); startErr != nil {
			t.Fatalf("Start: %v", startErr)
		}
		started := time.Now()
		err = k.Shutdown(context.Background())
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Shutdown: got %v, want DeadlineExceeded", err)
		}
		var hookErr *HookError
		if !errors.As(err, &hookErr) || hookErr.Phase != Drain || hookErr.Bundle != "app.a" {
			t.Errorf("Shutdown error %v is not a drain HookError for app.a", err)
		}
		if elapsed := time.Since(started); elapsed != 10*time.Second {
			t.Errorf("Shutdown elapsed: got %s, want 10s", elapsed)
		}
		if !closeRan {
			t.Error("Close hook did not run after drain deadline")
		}
		synctest.Wait()
	})
}

func TestDrainAfterDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		finished := make(chan struct{})
		closeRan := false
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{
				Drain: func(context.Context) error {
					time.Sleep(15 * time.Second)
					close(finished)
					return nil
				},
				Close: func(context.Context) error { closeRan = true; return nil },
			},
		}}, Options{DrainTimeout: 10 * time.Second, StopTimeout: 2 * time.Second})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if startErr := k.Start(context.Background()); startErr != nil {
			t.Fatalf("Start: %v", startErr)
		}
		started := time.Now()
		err = k.Shutdown(context.Background())
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Shutdown: got %v, want DeadlineExceeded", err)
		}
		if elapsed := time.Since(started); elapsed != 12*time.Second {
			t.Errorf("Shutdown elapsed: got %s, want 12s", elapsed)
		}
		if !closeRan {
			t.Error("Close hook did not run after drain deadline")
		}
		select {
		case <-finished:
			t.Fatal("Shutdown waited for a drain hook that ignored its context")
		default:
		}
		time.Sleep(6 * time.Second)
		<-finished
		synctest.Wait()
	})
}

func TestDrainHookIgnoresContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		closeRan := false
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{
				Drain: func(context.Context) error {
					<-release
					return nil
				},
				Close: func(context.Context) error { closeRan = true; return nil },
			},
		}}, Options{DrainTimeout: 5 * time.Second, StopTimeout: 2 * time.Second})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if startErr := k.Start(context.Background()); startErr != nil {
			t.Fatalf("Start: %v", startErr)
		}
		started := time.Now()
		err = k.Shutdown(context.Background())
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Shutdown: got %v, want DeadlineExceeded", err)
		}
		if elapsed := time.Since(started); elapsed != 7*time.Second {
			t.Errorf("Shutdown elapsed: got %s, want 7s", elapsed)
		}
		if !closeRan {
			t.Error("Close hook did not run after an ignoring drain hook")
		}
		close(release)
		synctest.Wait()
	})
}

func TestDrainTimeoutDefault(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{Drain: func(context.Context) error {
				<-release
				return nil
			}},
		}}, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if startErr := k.Start(context.Background()); startErr != nil {
			t.Fatalf("Start: %v", startErr)
		}
		started := time.Now()
		err = k.Shutdown(context.Background())
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Shutdown: got %v, want DeadlineExceeded", err)
		}
		if elapsed := time.Since(started); elapsed != 40*time.Second {
			t.Errorf("Shutdown elapsed: got %s, want 30s and 10s for the hook to return", elapsed)
		}
		close(release)
		synctest.Wait()
	})
}

func TestDrainCoversServeWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		releaseServe := make(chan struct{})
		closeRan := false
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{
				Serve: func(context.Context) error {
					<-releaseServe
					return nil
				},
				Drain: func(context.Context) error {
					time.Sleep(4 * time.Second)
					return nil
				},
				Close: func(context.Context) error { closeRan = true; return nil },
			},
		}}, Options{DrainTimeout: 10 * time.Second, StopTimeout: 2 * time.Second})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if startErr := k.Start(context.Background()); startErr != nil {
			t.Fatalf("Start: %v", startErr)
		}
		synctest.Wait()
		started := time.Now()
		err = k.Shutdown(context.Background())
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Shutdown: got %v, want DeadlineExceeded", err)
		}
		var hookErr *HookError
		if !errors.As(err, &hookErr) || hookErr.Phase != Drain || hookErr.Bundle != "app.a" {
			t.Errorf("Shutdown error %v is not a drain HookError for app.a", err)
		}
		if elapsed := time.Since(started); elapsed != 12*time.Second {
			t.Errorf("Shutdown elapsed: got %s, want 12s (drain and Serve share one deadline)", elapsed)
		}
		if !closeRan {
			t.Error("Close hook did not run after the drain deadline")
		}
		close(releaseServe)
		synctest.Wait()
	})
}

func TestStopTimeoutDefault(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		closeRan := false
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{
				Stop: func(context.Context) error {
					<-release
					return nil
				},
				Close: func(context.Context) error { closeRan = true; return nil },
			},
		}}, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if startErr := k.Start(context.Background()); startErr != nil {
			t.Fatalf("Start: %v", startErr)
		}
		started := time.Now()
		err = k.Shutdown(context.Background())
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Shutdown: got %v, want DeadlineExceeded", err)
		}
		var hookErr *HookError
		if !errors.As(err, &hookErr) || hookErr.Phase != Stop || hookErr.Bundle != "app.a" {
			t.Errorf("Shutdown error %v is not a stop HookError for app.a", err)
		}
		if elapsed := time.Since(started); elapsed != 10*time.Second {
			t.Errorf("Shutdown elapsed: got %s, want 10s", elapsed)
		}
		if !closeRan {
			t.Error("Close hook did not run after a stop hook timed out")
		}
		close(release)
		synctest.Wait()
	})
}

func TestStopTimeoutPerHookIndependent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		releaseB := make(chan struct{})
		log := &eventLog{}
		makeBundle := func(id string) Bundle {
			return Bundle{
				ID: id,
				Hooks: Hooks{
					Stop: func(context.Context) error {
						log.add("stop:" + id)
						if id == "app.b" {
							<-releaseB
							return nil
						}
						time.Sleep(4 * time.Second)
						return nil
					},
					Close: func(context.Context) error {
						log.add("close:" + id)
						time.Sleep(4 * time.Second)
						return nil
					},
				},
			}
		}
		k, err := New([]Bundle{makeBundle("app.a"), makeBundle("app.b")}, Options{StopTimeout: 5 * time.Second})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if startErr := k.Start(context.Background()); startErr != nil {
			t.Fatalf("Start: %v", startErr)
		}
		started := time.Now()
		err = k.Shutdown(context.Background())
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Shutdown: got %v, want DeadlineExceeded", err)
		}
		if elapsed := time.Since(started); elapsed != 17*time.Second {
			t.Errorf("Shutdown elapsed: got %s, want 17s (5s timeout + three 4s hooks)", elapsed)
		}
		if !strings.Contains(err.Error(), "stop hook failed for app.b") || strings.Contains(err.Error(), "app.a") {
			t.Errorf("Shutdown error %v should report only app.b's stop timeout", err)
		}
		if got, want := strings.Join(log.all(), ","), "stop:app.b,stop:app.a,close:app.b,close:app.a"; got != want {
			t.Errorf("events: got %q, want %q", got, want)
		}
		close(releaseB)
		synctest.Wait()
	})
}

func TestDrainTimeoutNegativeNoDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{Drain: func(context.Context) error {
				time.Sleep(24 * time.Hour)
				return nil
			}},
		}}, Options{DrainTimeout: -1})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if startErr := k.Start(context.Background()); startErr != nil {
			t.Fatalf("Start: %v", startErr)
		}
		started := time.Now()
		if shutdownErr := k.Shutdown(context.Background()); shutdownErr != nil {
			t.Fatalf("Shutdown: %v", shutdownErr)
		}
		if elapsed := time.Since(started); elapsed != 24*time.Hour {
			t.Errorf("Shutdown elapsed: got %s, want 24h", elapsed)
		}
	})
}

func TestStopTimeoutNegativeNoDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{Stop: func(context.Context) error {
				time.Sleep(24 * time.Hour)
				return nil
			}},
		}}, Options{StopTimeout: -1})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if startErr := k.Start(context.Background()); startErr != nil {
			t.Fatalf("Start: %v", startErr)
		}
		started := time.Now()
		if shutdownErr := k.Shutdown(context.Background()); shutdownErr != nil {
			t.Fatalf("Shutdown: %v", shutdownErr)
		}
		if elapsed := time.Since(started); elapsed != 24*time.Hour {
			t.Errorf("Shutdown elapsed: got %s, want 24h", elapsed)
		}
	})
}

func TestServeContextNotBoundByStartTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered := make(chan struct{})
		trigger := make(chan struct{})
		k, err := New([]Bundle{{
			ID: "app.a",
			Hooks: Hooks{Serve: func(ctx context.Context) error {
				close(entered)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-trigger:
					return nil
				}
			}},
		}}, Options{StartTimeout: time.Second})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		result := make(chan error, 1)
		go func() { result <- k.Run(context.Background()) }()
		<-entered
		time.Sleep(10 * time.Second)
		synctest.Wait()
		select {
		case err := <-result:
			t.Fatalf("Run ended while Serve was still running: %v", err)
		default:
		}
		close(trigger)
		if err := <-result; err != nil {
			t.Fatalf("Run: %v", err)
		}
	})
}
