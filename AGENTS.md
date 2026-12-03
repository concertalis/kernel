# AGENTS.md — Kernel

Application lifecycle, bundles and runtime roles (HTTP, worker, scheduler, console).

## Where things are

- Specification: `../documentation/spec/concertalis-ecosystem-spec.md` (§3 Kernel). It is the design authority until ADRs in this repo supersede it.
- Plan: Omniclank project `concertalis-kernel`, plan `kernel-v1`. Cross-repo sequencing lives in the umbrella plan `initiative-v1` in project `concertalis-documentation`.
- Foundation: applied by the scaffold task. `.drun/spec.drun` is the task list, `docs/` is the Zensical site and `docs/adr/` holds the ADRs. `SCAFFOLDING.md` records how the skeleton was made.
- This is a library: there is no `cmd/` entrypoint and no build or package task, by design.

## Rules

- Allowed direct ecosystem dependencies: `contracts`, `container`, `config`. Optional adapters (none) live in separate modules.
- Never import `github.com/concertalis/concertalis` (the distribution).
- Explicit constructor injection, no global service locator, no hidden I/O, standard library first.
- Runtime reflection only where justified and documented; prefer static analysis and generated code.
- Never present runtime behavior as statically proven.
- Go 1.27 minimum. Verify every API against the installed toolchain before relying on it.
- Local only: do not create a GitHub repository, add a remote or push. Publication is a task in the umbrella plan.
- Public contracts consumed by other repos change only through an ADR in `docs/adr/`.

<!-- scaffold-go-project:agents:start -->
# Kernel agent guide

Project-specific guidance for coding agents working in this repository. The
managed sections below this block are maintained by Repertoire; edit the guidance
here, not those blocks.

## Verify your work

- Run `xdrun ci` after finishing an implementation to confirm formatting, static
  analysis, linting, tests, build, security, and the docs build all pass.

## Navigate with the knowledge graph

- Prefer `graphify query` to explore the codebase instead of blindly grepping.
  The graph resolves symbols and relationships far faster than a text scan.
- After finishing an implementation, run `graphify update .` so the knowledge
  graph stays current for the next change.

## Architecture

- Prefer small, maintainable files over monolithic walls of code; large files are
  painful to evolve when fixing features later.
- Separate concerns by domain. Keep each package and file focused on one
  responsibility so `kernel` stays easy to navigate and extend.
<!-- scaffold-go-project:agents:end -->

<!-- repertoire:drun:agents:drun-guidance:start -->
## drun

When `.drun/spec.drun` exists or a task mentions drun or xdrun, load and follow
the installed `drun` skill before editing automation or suggesting commands.
<!-- repertoire:drun:agents:drun-guidance:end -->

<!-- repertoire:graphify:agents:agents-guidance:start -->
## graphify

This repository uses Graphify. For codebase questions, load and follow the installed `graphify` skill when `graphify-out/graph.json` exists. When the user invokes `/graphify`, load that skill first.
<!-- repertoire:graphify:agents:agents-guidance:end -->
