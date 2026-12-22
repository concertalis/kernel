# Kernel

**Documentation:** <https://concertalis.github.io/kernel/> — guides, the public contract ADRs and the API reference.

Application lifecycle, bundles and runtime roles (HTTP, worker, scheduler, console).

## Status

v0.1.0 published the public contract in [ADR 0001](docs/adr/0001-public-contract.md).
The unreleased tree now implements planning and `New` in the root `kernel`
package: bundles declare their requirements, services, settings and roles, and
`New` copies the declarations, validates the combined graph and returns every
problem. Starting, serving and stopping hooks are specified in
[ADR 0002](docs/adr/0002-running-an-application.md) (Proposed) and are not
implemented yet.

## Module

```text
github.com/concertalis/kernel
```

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
