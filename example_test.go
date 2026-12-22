package kernel_test

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"github.com/concertalis/kernel"
)

func ExamplePlan() {
	bundles := []kernel.Bundle{
		{ID: "app.http", Requires: []string{"app.core"}},
		{ID: "app.core"},
	}
	order, problems := kernel.Plan(bundles)
	if problems != nil {
		panic(problems)
	}
	fmt.Println(strings.Join(order, ","))
	// Output: app.core,app.http
}

func ExampleNew() {
	k, err := kernel.New([]kernel.Bundle{
		{ID: "app.http", Requires: []string{"app.core"}},
		{ID: "app.core"},
	}, kernel.Options{})
	if err != nil {
		panic(err)
	}
	fmt.Println(strings.Join(k.Order(), ","))
	fmt.Println(k.Phase())
	// Output:
	// app.core,app.http
	// validate_graph
}

func ExampleKernel_Order() {
	k, err := kernel.New([]kernel.Bundle{
		{ID: "app.worker"},
		{ID: "app.http"},
	}, kernel.Options{})
	if err != nil {
		panic(err)
	}
	fmt.Println(strings.Join(k.Order(), ", "))
	// Output: app.http, app.worker
}

func ExampleKernel_Phase() {
	k, err := kernel.New([]kernel.Bundle{{ID: "app.core"}}, kernel.Options{})
	if err != nil {
		panic(err)
	}
	fmt.Println(k.Phase())
	if err := k.Start(context.Background()); err != nil {
		panic(err)
	}
	fmt.Println(k.Phase())
	if err := k.Shutdown(context.Background()); err != nil {
		panic(err)
	}
	fmt.Println(k.Phase())
	// Output:
	// validate_graph
	// ready
	// stop
}

func ExampleKernel_Start() {
	var events []string
	k, err := kernel.New([]kernel.Bundle{{
		ID: "app.core",
		Hooks: kernel.Hooks{
			Instantiate: func(context.Context) error { events = append(events, "instantiate"); return nil },
			Start:       func(context.Context) error { events = append(events, "start"); return nil },
			Ready:       func(context.Context) error { events = append(events, "ready"); return nil },
		},
	}}, kernel.Options{})
	if err != nil {
		panic(err)
	}
	if err := k.Start(context.Background()); err != nil {
		panic(err)
	}
	if err := k.Shutdown(context.Background()); err != nil {
		panic(err)
	}
	fmt.Println(strings.Join(events, ","))
	fmt.Println(k.Phase())
	// Output:
	// instantiate,start,ready
	// stop
}

func ExampleKernel_Shutdown() {
	var events []string
	k, err := kernel.New([]kernel.Bundle{{
		ID: "app.core",
		Hooks: kernel.Hooks{
			Start: func(context.Context) error { events = append(events, "start"); return nil },
			Drain: func(context.Context) error { events = append(events, "drain"); return nil },
			Stop:  func(context.Context) error { events = append(events, "stop"); return nil },
			Close: func(context.Context) error { events = append(events, "close"); return nil },
		},
	}}, kernel.Options{})
	if err != nil {
		panic(err)
	}
	if err := k.Start(context.Background()); err != nil {
		panic(err)
	}
	if err := k.Shutdown(context.Background()); err != nil {
		panic(err)
	}
	fmt.Println(strings.Join(events, ","))
	// Output: start,drain,stop,close
}

// An executable owns signal handling and passes a signal-aware context to
// Kernel.Run. The console bundle returns from Serve so the program can end.
func ExampleKernel_Run() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	k, err := kernel.New([]kernel.Bundle{{
		ID:    "app.console",
		Roles: []kernel.Role{kernel.RoleConsole},
		Hooks: kernel.Hooks{Serve: func(context.Context) error { return nil }},
	}}, kernel.Options{Roles: []kernel.Role{kernel.RoleConsole}})
	if err != nil {
		panic(err)
	}
	if err := k.Run(ctx); err != nil {
		panic(err)
	}
	fmt.Println("stopped cleanly")
	// Output: stopped cleanly
}

func Example_role_selection() {
	bundles := []kernel.Bundle{
		{ID: "app.core"},
		{ID: "app.http", Roles: []kernel.Role{kernel.RoleHTTP}},
		{ID: "app.worker", Roles: []kernel.Role{kernel.RoleWorker}},
		{ID: "app.console", Roles: []kernel.Role{kernel.RoleConsole}},
	}
	k, err := kernel.New(bundles, kernel.Options{Roles: []kernel.Role{kernel.RoleHTTP, kernel.RoleWorker}})
	if err != nil {
		panic(err)
	}
	fmt.Println(strings.Join(k.Order(), ","))
	// Output: app.core,app.http,app.worker
}
