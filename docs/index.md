# Application lifecycle and bundle ordering for Go

Kernel is a Go library for application authors who need a start order that two
runs of the same graph agree on. Bundles declare their requirements, services,
settings and roles; kernel plans a total order, refuses duplicate IDs, unknown
requirements, cycles and invalid combined declarations, selects the bundles for
the roles a binary runs, and runs the lifecycle hooks that start, serve and stop
the application.

> **Status:** v0.1.0 published the contract in the
> [public contract ADR](adr/0001-public-contract.md). The unreleased tree
> implements planning, `New`, role selection and the lifecycle in
> [ADR 0002](adr/0002-running-an-application.md) (Proposed).

## What it does

- **Bundles declare themselves.** A stable ID, the IDs it requires, optional
  roles, services, settings, contributions and hooks. A duplicate ID, an unknown
  requirement or a cycle is a build error, reported as a value with every
  problem at once.
- **The plan is deterministic.** Ready bundles start in lexical order, so two
  runs of the same graph produce the same sequence.
- **New checks everything without side effects.** `New` copies all received
  slices, validates the combined services with `container.Validate` and the
  combined settings with `config.Schema.Validate`, runs no hook, calls no
  constructor and reads no configuration. It returns every problem, sorted
  deterministically.
- **Roles select one binary's bundles.** `Options.Roles` activates bundles that
  share a role, while a bundle with no roles stays active everywhere. An active
  bundle requiring an inactive one is reported as an inactive requirement, and a
  selected role no bundle declares is reported as an unknown role.
- **Hooks run in order and unwind cleanly.** `Instantiate`, `Start` and
  `Ready` run in dependency order; a failure stops the started bundles and
  closes the instantiated bundles in reverse order and joins every failure into
  one error that works with `errors.Is` and `errors.As`.
- **Serving and stopping are explicit.** Each `Serve` hook runs in its own
  goroutine. `Shutdown` drains in reverse order, cancels and waits for
  `Serve`, then stops and closes in reverse order. Zero timeouts default to
  30 seconds to start, 30 seconds to drain and 10 seconds per stop hook; negative
  values add no deadline. `Stop` and `Close` hooks always run, and every `Serve`
  failure is reported.
- **Phases are fixed.** Construct, validate the graph, instantiate, start hooks,
  ready, drain, stop. Hooks run in dependency order on the way up and reverse
  order on the way down.
- **Examples and conformance come with it.** Runnable examples cover `Plan`,
  `New`, the lifecycle methods, `Run` with a signal-aware context and role
  selection. `conformance.All` checks a bundle validates, starts and stops
  cleanly, tolerates cancellation during start and runs no hook in `New`; it
  supplies no-op placeholder bundles for the bundle's requirements.
- **Descriptors export the bundle graph.** `descriptor.Export` writes one
  `bundle` node per declaration with a `bundle:<id>` ID, schema version, span,
  evidence, module version, revision, sorted requirements, roles,
  contributions and the opaque flag, validating the declared graph. The JSON
  form is byte-stable and runs no hook.

## From bundles to a phase order

`Plan` turns a bundle graph into a total order or a set of problems, and the
phases it names put `Drain` between `Ready` and `Stop`, because a server
finishes in-flight work before its dependencies close.

```mermaid
flowchart TD
    Bundle["Bundle: ID + Requires"] --> Plan["Plan (Kahn, lexical tie-break)"]
    Plan -->|"InvalidBundle, DuplicateBundle, UnknownRequirement, Cycle"| Reject["Problems: no order returned"]
    Plan -->|"sound graph"| Order["Total order"]
    Order --> Construct["Construct"]
    Construct --> ValidateGraph["ValidateGraph"]
    ValidateGraph --> Instantiate["Instantiate"]
    Instantiate --> Start["Start hooks in dependency order"]
    Start --> Ready["Ready"]
    Ready --> Drain["Drain in-flight work"]
    Drain --> Stop["Stop hooks in reverse"]
```

## Module

```text
github.com/concertalis/kernel
```

Ecosystem dependencies: `contracts` v0.1.0, `container` v0.2.0 and
`config` v0.2.0.

## Development

```bash
xdrun --list
xdrun ci
```

The library has no CLI, so there is no binary to build or package.

## License

BSD-3-Clause. See [LICENSE](https://github.com/concertalis/kernel/blob/master/LICENSE).

---

Part of the Concertalis ecosystem. A Phillarmonic Software project.
