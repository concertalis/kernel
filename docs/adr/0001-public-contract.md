# ADR 0001: The kernel public contract

- **Status:** Accepted
- **Date:** 2026-12-02
- **Deciders:** Phillarmonic Software
- **Scope:** the v0.1.0 public API of `github.com/concertalis/kernel`
- **Sources:** ecosystem specification §3 (Kernel), ADR 0003

## Context

Specification §3 fixes the lifecycle in one sentence: construct configuration,
validate the graph, instantiate eager services, start hooks in dependency order,
become ready, serve or consume, stop accepting work, drain, stop hooks in reverse
order. It adds context cancellation and configurable deadlines, unwinding on
partial startup with aggregated errors, roles for HTTP, worker, scheduler and
console in one binary or several, and signal handling that belongs to the
executable rather than to the kernel.

The same section defines bundles: stable IDs, dependencies, configuration schemas,
constructors, routes, commands, migrations, subscribers, capabilities and
lifecycle hooks. Cycles and duplicate IDs are build errors. A bundle may not
implicitly start a network service or run a migration at startup.

Two consequences shape v0.1.0. First, the ordering rules are the part a bundle
author needs to test against, and they are pure: a set of IDs and requirements in,
an order or a list of problems out. Second, running hooks needs a lifecycle owner
and a context, which is a bigger surface than M1 should freeze. So v0.1.0
publishes the phases and the plan; the runner follows.

## Decision

### 1. Seven phases, in order

`Construct`, `ValidateGraph`, `Instantiate`, `Start`, `Ready`, `Drain`, `Stop`.
The values are ordered, so a caller can compare them and a hook can be registered
for "this phase or later" without a second table. `Drain` exists because the
specification separates "stop accepting work" from "stop the hooks": a server
drains in-flight requests before its dependencies close.

### 2. A bundle is an ID and its requirements

```go
Bundle{ID: "app.http", Requires: []string{"app.kernel"}}
```

An ID is dotted lower-case segments. `Bundle.Validate` refuses a malformed ID, a
self-requirement and a duplicate requirement. The richer bundle of the
specification — schemas, routes, migrations, subscribers — arrives with the
composition milestone, because each of those fields belongs to the component that
owns it and none of them changes the ordering rule.

### 3. Planning is deterministic

`Plan` is Kahn's algorithm with one addition: among the bundles that are ready, it
takes the lexically smallest. The result is a total order that does not depend on
the order the caller wrote the slice, so two builds of the same graph agree and a
test can assert an exact sequence.

Every failure is a value:

| Problem | Condition |
|---|---|
| `InvalidBundle` | malformed ID, self-requirement, duplicate requirement |
| `DuplicateBundle` | two bundles declare the same ID |
| `UnknownRequirement` | a requirement names no declared bundle |
| `Cycle` | no bundle is ready and some remain |

A cycle reports the remaining set, ordered, so the message names the group rather
than one arbitrary participant.

### 4. API sketch for v0.1.0

```go
package kernel

type Phase uint8

const (
	Construct Phase = iota + 1
	ValidateGraph
	Instantiate
	Start
	Ready
	Drain
	Stop
)

func ParsePhase(s string) (Phase, error)
func (p Phase) String() string

type Bundle struct {
	ID       string
	Requires []string
}

func (b Bundle) Validate() error

type ProblemKind uint8

const (
	InvalidBundle ProblemKind = iota + 1
	DuplicateBundle
	UnknownRequirement
	Cycle
)

func (k ProblemKind) String() string

type Problem struct {
	Kind   ProblemKind
	Bundle string
	Detail string
}

func (p Problem) Error() string

type Problems []Problem

func (p Problems) Error() string

func Plan(bundles []Bundle) ([]string, Problems)
```

`Plan` returns nil order and a non-nil `Problems` when the graph is not sound, so
a caller cannot start half an application.

### 5. Error model

`Problem` implements `error`; `Problems` is the batch and prints one line per
problem. The four kinds are the failures the planner can name. Aggregated startup
failures — the specification's "return aggregated errors" — reuse the same shape
in the runner milestone rather than a second error type.

A hook that fails is not modelled here: v0.1.0 has no hooks to run.

[ADR 0002](0002-running-an-application.md) §6 replaces the plan to reuse `Problem`
for startup failures with `HookError`, which keeps the original error.

### 6. Allowed ecosystem dependencies

`contracts`, `container` and `config`, matching the specification §2 row:

| Component | Allowed direct ecosystem dependencies |
|---|---|
| `kernel` | `contracts`, `container`, `config` |

None is published, so v0.1.0 has no `require` line and the probe keeps its shapes
locally. There is no optional adapter and no nested module.

### 7. Descriptor node kinds exported to the intelligence graph

v0.1.0 exports none at runtime. The vocabulary the composition milestone will
export follows §12.1: `bundle` nodes with `declares` edges to the routes,
commands, migrations, subscribers and services they wire. The planner itself
needs none of it, because a plan is derived from IDs the caller already holds.

### 8. Milestone and compatibility

v0.1.0 is phases and planning, in M1. The runner, bundles with full declarations,
role splitting and signal handling are later milestones and add types rather than
change these signatures.

## Non-goals

- **Signal handling.** It belongs to the executable, per the specification.
- **A global lifecycle.** No package-level `Run`, no `init`. The caller owns the
  process and the context.
- **Implicit startup work.** A bundle does not start a network service or run a
  migration at startup; the plan decides order, the runner decides actions.
- **Reflection over hooks.** A later runner registers typed hooks explicitly.

## Consequences

A cycle or a duplicate ID is now cheap to catch: `Plan` reports every problem in
one pass, with a deterministic message. The cost is that v0.1.0 cannot start an
application; it can only say in which order the parts would start, which is the
part that is hardest to change later.

## Validation

```console
$ test -s docs/adr/0001-public-contract.md
$ go vet ./...
$ go test -race ./...
$ xdrun ci
```

The probe compiles the sketch; its tests cover each phase, each validation rule,
the four problem kinds, determinism and the empty graph. The specification has no
Go example for this component, so there is no example to amend.
