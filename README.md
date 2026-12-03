# Kernel

**Documentation:** <https://concertalis.github.io/kernel/> — guides, the public contract ADR and the API reference.

Application lifecycle, bundles and runtime roles (HTTP, worker, scheduler, console).

> **Status: v0.1.0, contract only.** v0.1.0 publishes the public contract in
> [ADR 0001](docs/adr/0001-public-contract.md); no implementation ships yet, so
> the importable package carries only its package documentation. The proposed
> surface comes from the
> [ecosystem specification](https://github.com/concertalis/documentation/blob/master/spec/concertalis-ecosystem-spec.md) (§3 Kernel).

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
