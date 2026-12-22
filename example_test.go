package kernel_test

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/concertalis/kernel"
)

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
