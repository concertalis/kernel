# ADR 0002: Running an application

- **Status:** Proposed
- **Date:** 2026-12-22
- **Deciders:** Phillarmonic Software
- **Scope:** the v0.2.0 runtime of `github.com/concertalis/kernel`
- **Sources:** ecosystem specification §3 (Kernel), [ADR 0001](0001-public-contract.md)

## Context

ADR 0001 fixed the phase vocabulary and the deterministic plan for v0.1.0, and
left the runner for this milestone. A bundle now needs to declare what it wires
as well as what it requires, and `New`, `Start`, `Shutdown` and `Run` need a
contract that an application author can rely on before the implementation
lands. This ADR records that contract: the public surface, what building a
kernel validates, how hooks start and unwind, how serving ends and how stopping
spends its deadlines.

## Decision

### 1. Public surface

The types and signatures in this section compile against the published
`container` v0.2.0, `config` v0.2.0 and `contracts` v0.1.0 modules.

```go
type Role string // "http", "worker", "scheduler", "console", or the application's own

const (
	RoleHTTP      Role = "http"
	RoleWorker    Role = "worker"
	RoleScheduler Role = "scheduler"
	RoleConsole   Role = "console"
)

type HookFunc func(context.Context) error

type Hooks struct {
	Instantiate, Start, Ready, Serve, Drain, Stop, Close HookFunc
}

type Contribution struct{ Kind, ID string }

type Bundle struct {
	ID            string
	Requires      []string
	Roles         []Role                 // empty: active in every role
	Services      []container.Descriptor
	Settings      config.Schema
	Contributions []Contribution         // declared for analysis only
	Hooks         Hooks
	Opaque        bool                   // registered dynamically
}

type Options struct {
	Roles                                   []Role // empty: all roles
	StartTimeout, DrainTimeout, StopTimeout time.Duration
}

func New(bundles []Bundle, opts Options) (*Kernel, error)
func (k *Kernel) Order() []string
func (k *Kernel) Phase() Phase
func (k *Kernel) Start(ctx context.Context) error
func (k *Kernel) Shutdown(ctx context.Context) error
func (k *Kernel) Run(ctx context.Context) error
```

`Phase`, `ParsePhase`, `Phase.String`, `ProblemKind`, `Problem`, `Problems`,
`Bundle.Validate` and `Plan` keep the ADR 0001 signatures and semantics and
move from the prototype package into the root `kernel` package. `Phase` and the
planning problem kinds keep their numeric values so comparisons and parses do
not change.

Exported additions:

```go
// HookError carries the phase and bundle of a failed hook and wraps the
// hook's error, so errors.Is and errors.As see the original error.
type HookError struct {
	Phase  Phase
	Bundle string
	Err    error
}

func (e *HookError) Error() string
func (e *HookError) Unwrap() error

var (
	// ErrAlreadyStarted is returned by Start after a successful or in-flight Start.
	ErrAlreadyStarted = errors.New("kernel: already started")
	// ErrStopped is returned by Start on a stopped kernel, including one whose Start failed.
	ErrStopped = errors.New("kernel: stopped")
)
```

`HookError.Error` renders `"<phase> hook failed for <bundle>: <err>"`. A nil
`Err` prints `<nil>` and unwraps to nil.

```go
type ProblemKind uint8

const (
	InvalidBundle ProblemKind = iota + 1
	DuplicateBundle
	UnknownRequirement
	Cycle
	InactiveRequirement
	UnknownRole
	InvalidService
	InvalidSetting
)
```

| Value | `String()` | Condition |
|---|---|---|
| `InvalidBundle` | `invalid bundle` | malformed ID, self-requirement, duplicate requirement |
| `DuplicateBundle` | `duplicate bundle` | two active bundles declare the same ID |
| `UnknownRequirement` | `unknown requirement` | a requirement names no declared bundle |
| `Cycle` | `cycle` | no active bundle is ready and some remain; the detail names every remaining member |
| `InactiveRequirement` | `inactive requirement` | an active bundle requires a declared bundle that role selection made inactive |
| `UnknownRole` | `unknown role` | a selected role is declared by no bundle |
| `InvalidService` | `invalid service` | a `container.Validate` violation in the combined services |
| `InvalidSetting` | `invalid setting` | a `config.Schema.Validate` failure in the combined settings |

The zero timeout values are replaced by defaults: 30 seconds to start, 30
seconds to drain and 10 seconds per stop or close hook. A negative timeout means
no deadline beyond the context the caller supplied.

`StopTimeout` is also the grace period for a hook that is still running when
starting or draining runs out of time (sections 5 and 8). With a negative
`StopTimeout` that wait has no limit either, so a hook that never returns blocks
the kernel.

### 2. Phase transition model

The phases keep the numeric order from ADR 0001:
`Construct`, `ValidateGraph`, `Instantiate`, `Start`, `Ready`, `Drain`,
`Stop`. A `Kernel` reports one phase at a time through `Phase()`, protected
against concurrent reads.

| Moment | `Phase()` |
|---|---|
| After `New` succeeds | `ValidateGraph` |
| Running `Instantiate` hooks | `Instantiate` |
| Running `Start` hooks, then `Ready` hooks | `Start` |
| After every `Ready` hook has passed, while serving | `Ready` |
| `Shutdown`: drain hooks and waiting for `Serve` | `Drain` |
| `Shutdown`: `Stop` and `Close` hooks | `Stop` |
| Start failure: unwinding `Stop` and `Close` hooks | `Stop` |
| After a clean or failed stop, and after a failed `Start` | `Stop` |

A health check may use `Phase() == Ready`, so the kernel does not report it while
a `Ready` hook can still fail. A failed `Ready` hook is still reported as
`HookError{Phase: Ready}`.

`Construct` remains a vocabulary value for the caller's own construction step;
the kernel is created already past it. There is no separate `Close` phase: a
`Close` hook is a stop action and reports `Stop`. `Order()` returns a fresh copy
of the active start order, so a caller cannot alter the kernel's plan.

### 3. Building: `New`

`New` checks everything and runs no hook. It never calls a service constructor
and never reads configuration; the application does that in its hooks.

- It copies every slice it receives, recursively: the bundles slice, each
  `Requires`, `Roles`, `Services` and each descriptor's `Requires`,
  `Settings.Definitions`, `Contributions`, and `Options.Roles`. Changing the
  caller's slices after `New` has no effect. Strings and `container.Key` values
  are immutable.
- It selects the active bundles (section 4), validates and plans them, then
  validates the combined services of the active bundles with
  `container.Validate` and their combined settings with
  `config.Schema.Validate`. Concatenating the settings definitions catches a
  duplicate key across two bundles as well as a malformed key.
- It returns every problem it finds, not only the first: planning problems,
  role problems, every container violation and the settings failure. A problem
  in one category does not hide the others, and an unsound graph does not stop
  the service and settings checks.
- Problems are sorted by kind, then bundle or subject, then detail, so the
  result is deterministic. Planning uses Kahn's algorithm with the lexically
  smallest ready bundle, exactly as in ADR 0001.

Container violations are mapped one-for-one to `Problem{Kind: InvalidService,
Bundle: subject, Detail: violation.Kind + ": " + violation.Detail}`, where the
subject is the violation key's string or `"-"` when empty. Settings failures
map to `Problem{Kind: InvalidSetting, Bundle: "-", Detail: err.Error()}`.
`config.Schema.Validate` reports one failure at a time, so the combined
settings check contributes at most one `InvalidSetting` problem per `New`
call; kernel does not re-implement config validation.

The task that added `New` asked for `contracts` diagnostics. The published
`container` module reports plain `Violation`/`Violations` values and `config`
reports plain `Problem`/`Problems` values, so kernel keeps its plain
`Problems`/`Problem` vocabulary and maps their results into it. That keeps
building errors in one type with ADR 0001.

### 4. Roles

A bundle is active when it declares no roles or shares at least one role with
`Options.Roles`. An empty `Options.Roles` selects every role, so every bundle is
active. Only active bundles are planned, validated and started.

- An active bundle that requires a declared but inactive bundle is an
  `InactiveRequirement` problem. The inactive bundle is not started as a
  side-effect: a console command must not open an HTTP listener. It is not also
  reported as `UnknownRequirement`.
- A requirement that no bundle declares remains `UnknownRequirement`.
- A selected role that no bundle declares is an `UnknownRole` problem, which
  catches typing mistakes. Its `Bundle` field carries the role name.
- An unknown role and an inactive requirement are returned together with any
  other problems from `New`.

### 5. Starting

`Start` runs `Instantiate` for every bundle in the dependency order returned by
`Order`, then `Start` in the same order, then `Ready` in the same order. A nil
hook counts as success. The context passed to `Start` and `StartTimeout`
together bound the whole start: a positive `StartTimeout` derives a timeout
context, zero means 30 seconds and negative leaves only the caller's context.
The context is checked before and after every hook. It ends when `Start` returns,
so work that continues afterwards belongs in `Serve`.

A hook that is running when the context ends gets up to `StopTimeout` to return
before the unwind begins, so it can roll back while the bundles it requires are
still open. If it succeeds in that time, its bundle counts as instantiated or
started and is unwound like the others; `Start` still fails. If it returns an
error of its own, that error is joined with the context's. A hook that has not
returned by then is abandoned: the unwind goes ahead, and anything the hook
acquires later is not released.

If a hook fails (a returned error or cancellation/timeout of the start
context), later hooks do not run and the kernel unwinds:

1. Bundles whose `Start` succeeded are stopped in reverse order.
2. Bundles whose `Instantiate` succeeded are closed in reverse order.

The bundle that failed cleans up after its own partial work: a bundle whose
`Start` failed is not stopped, though its successful `Instantiate` is closed; a
bundle whose `Instantiate` failed is neither closed nor started. Cleanup uses
a fresh base context (`context.WithoutCancel` of the start context) with
`StopTimeout` per `Stop` and `Close` hook, so a cancelled or timed-out start
still cleans up with the documented per-hook deadline. A cleanup failure does
not prevent the remaining cleanup hooks from running.

The returned error joins the first failure and every cleanup failure, in the
order they happened. Each failure is a `*HookError` wrapping the original
error, so `errors.Is` and `errors.As` work through the join. A failed `Start`
leaves the kernel stopped; it cannot be started again.

### 6. Error model, and the change from ADR 0001 §5

ADR 0001 §5 planned to reuse `Problem` for aggregated startup failures rather
than introduce a second error type. That plan is replaced here. `Problem` holds
only a kind, a bundle and a detail string; wrapping a hook's original error in it
would lose the error chain, and `errors.Is` / `errors.As` would stop working for
callers and tests. `HookError{Phase, Bundle, Err}` with `Error` and `Unwrap`
carries the phase and bundle and preserves the original error. `Problem` and
`Problems` remain the building vocabulary from ADR 0001. Aggregated startup and
shutdown failures are joined with `errors.Join`.

### 7. Serving and `Run`

After all `Ready` hooks succeed, each non-nil `Serve` hook runs in its own
goroutine with a serve context that `StartTimeout` does not govern and that
`Shutdown` cancels. `Serve` hooks are not started when start fails.

`Run` calls `Start` and returns its error immediately if it fails. Otherwise
it waits until one of three things happens:

- the context passed to `Run` is cancelled: a normal stop;
- any `Serve` hook returns an error;
- all `Serve` hooks have returned: a console command can end the program this
  way, and if all returned nil the stop is clean.

With no `Serve` hooks, `Run` waits for its context. When it stops waiting,
`Run` calls `Shutdown` with a context that is not already cancelled
(`context.WithoutCancel` of its context), so the configured deadlines govern
shutdown. `Run` returns the result of `Shutdown`, which is nil when a cancelled
`Run` context leads to a clean stop. A context cancelled while `Start` is still
running is a failed start, and `Run` returns that error.

`Shutdown` reports every `Serve` failure as
`HookError{Phase: Ready, Bundle: id, Err: err}`, whether it happened before or
during the shutdown and whether the application uses `Run` or calls `Start` and
`Shutdown` itself. The one exception is an error that says nothing beyond
`context.Canceled` from a hook the kernel has cancelled, because that is how a
hook reports that it stopped as asked. `Serve` therefore returns nil or its
context's error when it was asked to stop. A server that a `Drain` hook shuts down
must not pass on `http.ErrServerClosed`; the kernel does not know that value.

### 8. Stopping, timeouts and concurrency

`Shutdown` runs in this order:

1. Enter `Drain` and run `Drain` hooks in reverse dependency order.
2. Cancel every `Serve` context and wait for the `Serve` goroutines to return.
3. Enter `Stop` and run `Stop` hooks in reverse dependency order, then `Close`
   hooks in reverse dependency order.

One failure does not prevent the remaining hooks from running. `DrainTimeout`
covers the `Drain` hooks and the wait for `Serve` hooks together as one shared
deadline; zero means 30 seconds and negative adds no drain deadline. `StopTimeout`
applies separately to each `Stop` and each `Close` hook, with a fresh context
per hook, so one slow hook cannot consume another's budget; zero means 10
seconds and negative adds no per-hook deadline.

The context passed to `Shutdown` limits draining only. `Stop` and `Close` hooks
get its values but not its cancellation, because a caller that is out of time
still has to release what it holds. Every `Stop` and `Close` hook therefore runs
even when that context is already cancelled, and `Shutdown` can take longer than
the caller's deadline.

When the drain deadline passes or that context ends:

1. Every `Drain` hook that has not been called is called at once, with the ended
   context and without waiting for one before calling the next. A slow bundle
   cannot keep the others from being told to stop accepting work.
2. The `Serve` contexts are cancelled.
3. All hooks still running share one period of up to `StopTimeout` to return.
   Draining therefore ends within `DrainTimeout` plus `StopTimeout`, however many
   hooks are stuck.

A hook that was running when the deadline passed is recorded as
`HookError{Phase: Drain, Bundle: id, Err: context.DeadlineExceeded}` (or
`context.Canceled`), joined with its own error if it returns a different one. A
hook that was first called or cancelled at the deadline is recorded only if it
fails or does not return.

Go cannot end a hook that ignores its context. The kernel stops waiting for it,
records the context's error for that bundle and carries on. The abandoned
goroutine may still be running after `Shutdown` returns; the kernel does not wait
for it again. Panics in hooks are not recovered.

Lifecycle rules:

- A second `Start` on a running or starting kernel returns `ErrAlreadyStarted`;
  `Start` on a stopped kernel, including after a failed `Start`, returns
  `ErrStopped`. A stopped kernel cannot be started again.
- A second or concurrent `Shutdown` waits for the first and returns the same
  result. A later `Shutdown` after it finished also returns that result.
- `Shutdown` before `Start` marks the kernel stopped and returns nil; a later
  `Start` then returns `ErrStopped`. `Shutdown` during a `Start` waits for the
  `Start` to finish, then shuts down if it succeeded or returns nil if it failed.
- A failed `Start` has already unwound; a `Shutdown` after it returns nil.
- No data race is permitted between `Start`, `Shutdown`, `Run`, `Phase` and
  `Order`.

### 9. The executable owns signals

The `kernel` package does not import `os/signal`; signal handling belongs to the
executable. A test scans the package's non-test source files to keep that
property. An executable passes a signal-aware context to `Run`:

```go
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	k, err := kernel.New(bundles, kernel.Options{Roles: []kernel.Role{kernel.RoleHTTP}})
	if err != nil {
		log.Fatal(err)
	}
	if err := k.Run(ctx); err != nil {
		log.Fatal(err)
	}
}
```

### 10. Bundle descriptor contract

The `descriptor` package, following `config/descriptor`, exports one `bundle`
node per bundle for the intelligence graph. The node kind literal is `bundle`,
copied as a pinned string constant rather than imported from `intelligence`
(which kernel must not depend on), with a cross-check test against the
intelligence ADR and sibling schema keeping the copy honest. Each descriptor
carries, in fixed wire order:

- the kind-prefixed string ID `bundle:<bundle-id>` (not a qualified ID);
- schema version `1`;
- source span, evidence category, module version and revision;
- requirements, roles, contributions and the opaque flag.

Roles are encoded as strings, contributions as objects with `kind` and `id`,
and requirements, roles and contributions are sorted canonically with empty
collections written as `[]` rather than `null`, so reversing the input order
produces identical bytes. `Export` requires a non-empty request, a non-zero
valid source span, a valid evidence category (empty defaults to `declared`), a
valid bundle and unique bundle IDs; it also validates the declared bundle graph
with `kernel.Plan`, rejecting unknown requirements and cycles as
`container.Export` validates its graph. Descriptors are sorted by ID. The wire
form has a golden JSON fixture and is byte-stable, so a stored graph can be
compared with a fresh export. Exporting reads declarations only: it runs no
hook, calls no constructor and reads no configuration. This section began as the
planned cross-repository contract; the implementation keeps the node kind, ID
shape and fields as planned and records the collection ordering and graph
validation choices here.

## Non-goals

- **Signal handling.** It belongs to the executable.
- **Global lifecycle.** No package-level `Run`, no `init`.
- **Implicit startup work.** Kernel never constructs services or reads
  configuration; hooks do.
- **Killing goroutines.** Go cannot stop a hook that ignores its context;
  kernel abandons the wait and reports the deadline.
- **Recovering panics.** Panics in hooks propagate.
- **A framework distribution.** Kernel depends only on `contracts`,
  `container` and `config`.

## Consequences

A kernel can now build, start, serve and stop an application while keeping the
v0.1.0 phase and planning contract. Every startup and shutdown failure keeps its
original error for `errors.Is` and `errors.As`, and every deadline is explicit.
The cost is honest limits: a hook that ignores its context can leave a goroutine
running after the kernel has reported a deadline, a stop can outlast the caller's
deadline by the time the remaining hooks need, and validation of combined
settings reports only the first `config.Schema.Validate` error.

## Validation

```console
$ go vet ./...
$ go test -race -count=2 ./...
$ xdrun ci
```

The implementation tests cover every problem kind, slice copying, role
selection, start ordering and reverse-order unwinding, merged cleanup errors,
cancellation and deadline handling with `testing/synctest`, concurrent shutdown,
serve failure and clean console exit, and the no-`os/signal` import rule.
