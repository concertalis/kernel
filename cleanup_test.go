package kernel

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func newKernel(t *testing.T, opts Options, bundles ...Bundle) *Kernel {
	t.Helper()
	k, err := New(bundles, opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return k
}

func startKernel(t *testing.T, opts Options, bundles ...Bundle) *Kernel {
	t.Helper()
	k := newKernel(t, opts, bundles...)
	if err := k.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	return k
}

func TestShutdownWithCancelledContextStillStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := &eventLog{}
		record := func(event string) HookFunc {
			return func(ctx context.Context) error {
				log.add(fmt.Sprintf("%s:%v", event, ctx.Err()))
				return nil
			}
		}
		k := startKernel(t, Options{}, Bundle{ID: "app.db", Hooks: Hooks{
			Drain: record("drain"), Stop: record("stop"), Close: record("close"),
		}})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := k.Shutdown(ctx); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		want := []string{"drain:context canceled", "stop:<nil>", "close:<nil>"}
		if got := log.all(); !slices.Equal(got, want) {
			t.Errorf("events: got %v, want %v", got, want)
		}
	})
}

func TestShutdownCallerDeadlineSpentInDrainStillStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := &eventLog{}
		k := startKernel(t, Options{}, Bundle{ID: "app.db", Hooks: Hooks{
			Drain: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() },
			Stop:  func(ctx context.Context) error { log.add("stop"); return ctx.Err() },
			Close: func(ctx context.Context) error { log.add("close"); return ctx.Err() },
		}})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		began := time.Now()
		if err := k.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Shutdown: got %v, want DeadlineExceeded", err)
		}
		if elapsed := time.Since(began); elapsed != 5*time.Second {
			t.Errorf("elapsed: got %s, want 5s", elapsed)
		}
		if got, want := log.all(), []string{"stop", "close"}; !slices.Equal(got, want) {
			t.Errorf("events: got %v, want %v", got, want)
		}
	})
}

func TestCancelledStartWaitsForHookBeforeUnwinding(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rollback := errors.New("rollback failed")
		log := &eventLog{}
		k := newKernel(t, Options{},
			Bundle{ID: "app.db", Hooks: Hooks{Close: func(context.Context) error { log.add("db closed"); return nil }}},
			Bundle{ID: "app.web", Requires: []string{"app.db"}, Hooks: Hooks{
				Start: func(ctx context.Context) error {
					<-ctx.Done()
					time.Sleep(time.Second)
					log.add("web returned")
					return rollback
				},
				Stop: func(context.Context) error { log.add("web stopped"); return nil },
			}})
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		err := k.Start(ctx)
		if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, rollback) {
			t.Errorf("Start: got %v, want the deadline and the rollback error", err)
		}
		if got, want := log.all(), []string{"web returned", "db closed"}; !slices.Equal(got, want) {
			t.Errorf("events: got %v, want %v", got, want)
		}
	})
}

func TestLateStartSuccessIsUnwound(t *testing.T) {
	late := func(context.Context) error { time.Sleep(2 * time.Second); return nil }
	for _, test := range []struct {
		hooks Hooks
		name  string
		want  []string
		phase Phase
	}{
		{name: "instantiate", hooks: Hooks{Instantiate: late}, phase: Instantiate, want: []string{"close"}},
		{name: "start", hooks: Hooks{Start: late}, phase: Start, want: []string{"stop", "close"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				log := &eventLog{}
				hooks := test.hooks
				hooks.Stop = func(context.Context) error { log.add("stop"); return nil }
				hooks.Close = func(context.Context) error { log.add("close"); return nil }
				k := newKernel(t, Options{StartTimeout: time.Second}, Bundle{ID: "app.web", Hooks: hooks})
				err := k.Start(context.Background())
				var hookErr *HookError
				if !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &hookErr) || hookErr.Phase != test.phase {
					t.Errorf("Start: got %v, want a %s deadline", err, test.phase)
				}
				if got := log.all(); !slices.Equal(got, test.want) {
					t.Errorf("events: got %v, want %v", got, test.want)
				}
			})
		})
	}
}

func TestServeErrorReachesShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cause := errors.New("listener died")
		k := startKernel(t, Options{}, Bundle{ID: "app.web", Hooks: Hooks{
			Serve: func(context.Context) error { return cause },
		}})
		synctest.Wait()
		err := k.Shutdown(context.Background())
		var hookErr *HookError
		if !errors.Is(err, cause) || !errors.As(err, &hookErr) || hookErr.Phase != Ready || hookErr.Bundle != "app.web" {
			t.Errorf("Shutdown: got %v, want the Serve failure of app.web", err)
		}
	})
}

func TestServeErrorWhileStopping(t *testing.T) {
	flush := errors.New("final flush failed")
	for _, test := range []struct {
		want  error
		serve HookFunc
		name  string
	}{
		{name: "nil", serve: func(ctx context.Context) error { <-ctx.Done(); return nil }},
		{name: "cancelled", serve: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }},
		{name: "wrapped cancellation", serve: func(ctx context.Context) error {
			<-ctx.Done()
			return fmt.Errorf("accept: %w", ctx.Err())
		}},
		{name: "failure", serve: func(ctx context.Context) error { <-ctx.Done(); return flush }, want: flush},
		{name: "failure joined with cancellation", serve: func(ctx context.Context) error {
			<-ctx.Done()
			return errors.Join(ctx.Err(), flush)
		}, want: flush},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				k := newKernel(t, Options{}, Bundle{ID: "app.worker", Hooks: Hooks{Serve: test.serve}})
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				err := k.Run(ctx)
				if test.want == nil && err != nil {
					t.Errorf("Run: got %v, want nil", err)
				}
				if test.want != nil && !errors.Is(err, test.want) {
					t.Errorf("Run: got %v, want %v", err, test.want)
				}
			})
		})
	}
}

func TestServeCancellationOfItsOwnIsAFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newKernel(t, Options{}, Bundle{ID: "app.web", Hooks: Hooks{
			Serve: func(context.Context) error { return context.Canceled },
		}})
		if err := k.Run(context.Background()); !errors.Is(err, context.Canceled) {
			t.Errorf("Run: got %v, want the Serve error", err)
		}
	})
}

func TestEveryServeErrorIsReportedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, second := errors.New("first"), errors.New("second")
		fail := func(err error) HookFunc {
			return func(context.Context) error { time.Sleep(time.Second); return err }
		}
		k := newKernel(t, Options{},
			Bundle{ID: "app.a", Hooks: Hooks{Serve: fail(first)}},
			Bundle{ID: "app.b", Hooks: Hooks{Serve: fail(second)}})
		err := k.Run(context.Background())
		want := "ready hook failed for app.a: first\nready hook failed for app.b: second"
		if err == nil || err.Error() != want {
			t.Errorf("Run: got %v, want %s", err, want)
		}
	})
}

// A slow Drain hook must not keep the others from being told, and a Serve hook
// that was only cancelled at the deadline needs time to return.
func TestDrainDeadlineStillReachesEveryBundle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := &eventLog{}
		k := startKernel(t, Options{DrainTimeout: 5 * time.Second},
			Bundle{ID: "app.a", Hooks: Hooks{
				Drain: func(ctx context.Context) error { log.add(fmt.Sprintf("a drain:%v", ctx.Err())); return nil },
				Serve: func(ctx context.Context) error {
					<-ctx.Done()
					time.Sleep(time.Second)
					log.add("a served")
					return nil
				},
				Stop: func(context.Context) error { log.add("a stop"); return nil },
			}},
			Bundle{ID: "app.b", Hooks: Hooks{
				Drain: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() },
			}})
		began := time.Now()
		err := k.Shutdown(context.Background())
		if want := "drain hook failed for app.b: context deadline exceeded"; err == nil || err.Error() != want {
			t.Errorf("Shutdown: got %v, want %s", err, want)
		}
		if elapsed := time.Since(began); elapsed != 6*time.Second {
			t.Errorf("elapsed: got %s, want 6s", elapsed)
		}
		want := []string{"a drain:context deadline exceeded", "a served", "a stop"}
		if got := log.all(); !slices.Equal(got, want) {
			t.Errorf("events: got %v, want %v", got, want)
		}
	})
}

// Hooks that never return share one extra StopTimeout, however many there are.
func TestStuckDrainAndServeShareOneGracePeriod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		stuck := func(context.Context) error { <-release; return nil }
		hooks := Hooks{Drain: stuck, Serve: stuck}
		k := startKernel(t, Options{DrainTimeout: 5 * time.Second, StopTimeout: 2 * time.Second},
			Bundle{ID: "app.a", Hooks: hooks}, Bundle{ID: "app.b", Hooks: hooks})
		began := time.Now()
		err := k.Shutdown(context.Background())
		if elapsed := time.Since(began); elapsed != 7*time.Second {
			t.Errorf("elapsed: got %s, want 7s", elapsed)
		}
		joined, ok := errors.AsType[interface {
			error
			Unwrap() []error
		}](err)
		if !ok || len(joined.Unwrap()) != 4 || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Shutdown: got %v, want four deadline errors", err)
		}
		close(release)
		synctest.Wait()
	})
}

func TestPhaseIsReadyOnlyAfterReadyHooks(t *testing.T) {
	var k *Kernel
	var during Phase
	k = newKernel(t, Options{}, Bundle{ID: "app.a", Hooks: Hooks{
		Ready: func(context.Context) error { during = k.Phase(); return nil },
	}})
	if err := k.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if during != Start {
		t.Errorf("Phase during Ready hooks: got %s, want %s", during, Start)
	}
	if got := k.Phase(); got != Ready {
		t.Errorf("Phase after Start: got %s, want %s", got, Ready)
	}
}
