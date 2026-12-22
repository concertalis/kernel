# Application lifecycle and bundle ordering for Go

Kernel is a Go library for application authors who need a start order that two
runs of the same graph agree on. Bundles declare their requirements, services,
settings and roles; kernel plans a total order and refuses duplicate IDs,
unknown requirements, cycles and invalid combined declarations.

> **Status:** v0.1.0 published the contract in the
> [public contract ADR](adr/0001-public-contract.md). The unreleased tree
> implements planning and `New`; the runner in
> [ADR 0002](adr/0002-running-an-application.md) (Proposed) is not implemented
> yet.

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
- **Phases are fixed.** Construct, validate the graph, instantiate, start hooks,
  ready, drain, stop. Hooks run in dependency order on the way up and reverse
  order on the way down.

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
