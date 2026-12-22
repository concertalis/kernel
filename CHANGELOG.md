# Changelog

All notable changes to Kernel are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and this project adheres
to [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.2.0] - 2026-12-22

### Added

- [ADR 0002](docs/adr/0002-running-an-application.md) sets the contract for
  running an application: hooks, start order, unwind, serving, stopping, roles
  and deadlines.
- Planning, phases, problems and `Bundle.Validate` moved into the root
  `kernel` package, and the prototype `internal/probe` package is removed.
- `New` copies bundle and option declarations, plans the active graph, validates
  combined container services and configuration settings, and returns every
  problem deterministically without running a hook.
- `Start`, `Shutdown` and `Run` run `Instantiate`, `Start`, `Ready` and
  `Serve` hooks in dependency order, unwind failures in reverse order with
  joined `HookError` values, drain and stop in reverse order, and apply the
  documented start, drain and per-stop-hook deadlines. `Phase` reports the
  current lifecycle step, and concurrent `Shutdown` calls share one result.
- Every `Stop` and `Close` hook runs even when the context passed to `Shutdown`
  has ended, every `Drain` hook is called even after the drain deadline, and every
  `Serve` failure is part of the result of `Shutdown` and `Run`. A hook that is
  still running when starting or draining runs out of time gets up to
  `StopTimeout` to return.
- Role selection (`RoleHTTP`, `RoleWorker`, `RoleScheduler`, `RoleConsole`)
  activates bundles by `Options.Roles`, reports an active bundle requiring an
  inactive one as `InactiveRequirement`, and reports a selected role no bundle
  declares as `UnknownRole`. The root package does not import `os/signal`.
- Checked examples for `Plan`, `New`, `Kernel.Order`, `Kernel.Phase`,
  `Kernel.Start`, `Kernel.Shutdown`, `Kernel.Run` and role selection.
- The `conformance` package checks that a fresh bundle validates, starts and
  stops cleanly, returns and cleans up when `Start` is cancelled during
  `Instantiate`, `Start` or `Ready`, and runs no hook in
  `New`, and `FrameworkFree` rejects a module that names the framework
  distribution.
- The `descriptor` package exports one `bundle` node per declaration with
  `bundle:<id>` IDs, schema version `1`, source spans, evidence, module
  versions, revisions, sorted requirements, roles and contributions, and the
  opaque flag. `Export` validates declarations and the declared bundle graph,
  runs no hook, and `JSON` produces byte-stable output checked against a golden
  fixture.

## [0.1.0] - 2026-12-03

### Added

- The public contract fixed by [ADR 0001](docs/adr/0001-public-contract.md) and
  compiled by `internal/probe`, so the declared API cannot drift from the
  specification without a failing test.
- The published documentation site and the ecosystem specification reference.

### Notes

- v0.1.0 is a contract release. The importable package holds its documentation
  only; the implementation lands in a later minor version, which may add
  identifiers but cannot remove or change the ones fixed here.

### Added

- Repository skeleton: README, LICENSE (BSD-3-Clause), AGENTS.md, SCAFFOLDING.md.
