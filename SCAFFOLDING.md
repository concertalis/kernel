# Scaffolding Kernel

This repository was created as a minimal skeleton: README, LICENSE, AGENTS.md,
CHANGELOG.md, SECURITY.md, .gitignore, go.mod. The full project foundation is applied by
the first task of plan `kernel-v1` (wave `foundation`, task `scaffold`).

## Run the Phillarmonic Go foundation

The `scaffold-go-project` skill composes Repertoire, common-stubs, Zensical,
Zensical Shiki, Drun, CI workflows and Graphify. It keeps the existing README,
CHANGELOG, .gitignore and go.mod, and refuses to run if `docs/`, `.drun/spec.drun`,
`.golangci.yml`, `zensical.toml` or CI workflows already exist, so run it before
adding any of those.

```bash
python3 ~/.claude/skills/scaffold-go-project/scripts/scaffold.py . \
  --name kernel --module github.com/concertalis/kernel
```

## Then adapt it for Concertalis

1. Delete `cmd/kernel/` and the `build` and `package` drun tasks: Kernel ships as a library, not a CLI.
2. Extend `.github/workflows/ci.yml` to a Linux, macOS and Windows matrix pinned to the latest Go 1.27 patch; add amd64 and arm64 builds where supported.
3. Keep the Concertalis rules in `AGENTS.md` above the Repertoire-managed Drun and Graphify blocks.
4. Point the Zensical site at this component only; the ecosystem site lives in `documentation`.
5. Add `docs/adr/` for ADRs. The first ADR is the public contract (`docs/adr/0001-public-contract.md`).
6. Optional adapters (databases, brokers, Fuego, Redis) go in separate modules under `adapters/` so the core module stays dependency-light.
7. Run `xdrun ci` and `graphify update .`, then commit the scaffold as one change.
8. Do not add a remote or push. Publication is decided in the umbrella plan.
