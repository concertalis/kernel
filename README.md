# Kernel

**Documentation:** <https://concertalis.github.io/kernel/> — guides, the public contract ADRs and the API reference.

Application lifecycle, bundles and runtime roles (HTTP, worker, scheduler, console).

## Status

v0.2.0 implements planning ([ADR 0001](docs/adr/0001-public-contract.md)) and
`New`, role selection and the lifecycle
([ADR 0002](docs/adr/0002-running-an-application.md)): `Start`,
`Shutdown` and `Run` run hooks in dependency order, unwind a failed start in
reverse order, serve in goroutines and stop with configurable deadlines. The
module also ships runnable examples and a `conformance` package that checks a
bundle validates, starts and stops cleanly, tolerates cancellation during start
and runs no hook in `New`. The `descriptor` package exports bundle nodes for
the intelligence graph with byte-stable JSON.

## Module

```text
github.com/concertalis/kernel
```

## Quick start

```go
k, err := kernel.New(bundles, kernel.Options{})
if err != nil {
	log.Fatal(err)
}
if err := k.Run(ctx); err != nil {
	log.Fatal(err)
}
```

`New` validates the active graph, services and settings without running a hook,
copying every declaration it receives. `Start` runs `Instantiate`, `Start` and
`Ready` hooks in dependency order and launches each `Serve` hook in its own
goroutine. `Shutdown` drains in reverse order, cancels and waits for `Serve`
hooks, then runs `Stop` and `Close` in reverse order. `Run` does both and ends
when its context is cancelled, a `Serve` hook fails or every `Serve` hook
returns.

A hook should return soon after its context ends. Every `Stop` and `Close` hook
runs, even if the context given to `Shutdown` has already ended, so stopping can
take longer than the caller's deadline. `Serve` returns nil when it was asked to
stop; any other error is reported. If a `Drain` hook shuts down an `http.Server`,
drop the error that says so:

```go
Serve: func(context.Context) error {
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
},
Drain: func(ctx context.Context) error { return server.Shutdown(ctx) },
```

`Options.Roles` selects active bundles: empty selects every role, and a bundle
with no roles is active in every selection. An active bundle that requires an
inactive one is a problem, not a reason to start it, and a selected role that no
bundle declares is a problem too. The executable owns signal handling and passes
a signal-aware context to `Run`; the kernel package does not import
`os/signal`.

## Conformance

Bundle authors can run the reusable checks from their own tests:

```go
func TestBundleConforms(t *testing.T) {
	conformance.All(t, func() kernel.Bundle {
		return myBundle()
	})
}
```

`conformance.FrameworkFree` checks that a module does not depend on the
framework distribution.

## Descriptors

`descriptor.Export` turns bundle declarations into `bundle:<id>` nodes with
their schema version, source span, evidence, requirements, roles, contributions
and opaque flag; `descriptor.JSON` renders the byte-stable wire form. Exporting
runs no hook and validates the declared bundle graph.

## What it does not do

Kernel handles no signals, reads no configuration and calls no service
constructor; your executable and your hooks do that. It does not recover panics,
and it cannot end a hook that ignores its context: it stops waiting and reports
the hook. A context cancelled while the application is still starting is a failed
start, so `Run` returns an error.

## Place in the ecosystem

| | |
|---|---|
| Layer | foundation |
| Umbrella milestone | M1 |
| Ecosystem dependencies | `contracts`, `container`, `config` |
| Optional adapters | none |
| Used by | `testing`, `concertalis` |

Every Concertalis component works without the framework distribution, an LLM,
MCP, a network connection or telemetry.

## License

BSD-3-Clause. See [LICENSE](LICENSE).

---

Part of the Concertalis ecosystem. A Phillarmonic Software project.
