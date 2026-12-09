<div align="center">

<img src="assets/icon.png" width="88" alt="Relayloom">

# Relayloom

**An open-source, local-first proxy configuration workbench**

Sources, nodes, proxy groups, rule sets, routing and DNS policies are maintained as
independent parts, composed per configuration, and compiled into validated artifacts
your clients can import directly.

[简体中文](README.md) · English

![License](https://img.shields.io/badge/license-MPL--2.0-blue?style=flat-square)
![Platform](https://img.shields.io/badge/platform-Windows%20x64-0078D4?style=flat-square)
![Targets](https://img.shields.io/badge/targets-Mihomo%20%7C%20sing--box%20%7C%20URI-2ea44f?style=flat-square)
![Status](https://img.shields.io/badge/status-0.1.0%20preview-orange?style=flat-square)

</div>

<p align="center">
  <img src="assets/screenshots/en/config-detail-light.webp" width="100%" alt="Configuration detail: composition, proxy groups, routing and DNS policies, delivery and diagnostics">
  <br>
  <sub>A real interface capture, generated from the built-in mock workspace by <code>npm run capture:screenshots --prefix frontend</code></sub>
</p>

> **Relayloom only manages configurations.** It never takes over the system proxy, TUN, DNS
> or live traffic forwarding, and it bundles no core. What it produces is subscriptions that
> clients such as Clash Verge Rev, FlClash, mihomo-party and sing-box import and serve.

## Why it exists

| The usual approach | What it costs |
| --- | --- |
| Every client keeps its own subscription, rules are baked into the client | Switching clients means starting over, rules are not reusable |
| A subscription refresh overwrites locally edited rules and groups | Every update needs manual repair, and the history is hard to audit |
| Using several clients means maintaining a configuration for each | The copies drift apart and behave differently |

Relayloom separates the two concerns: **sources, proxy groups, rule sets, routing policies and
DNS policies are maintained independently; a configuration decides how they compose; targets
compile that composition into per-format artifacts.** A subscription refresh only touches the
source layer, so your rules and groups survive it, and multiple clients can consume the same
definition in their own formats.

## Features

- **Sources & nodes**: import subscription URLs, share URIs and full Clash / Mihomo configs; keep several connection definitions per node with scheduled refresh, per-node checks and per-source checks.
- **Configurations**: a configuration is the unit of composition and delivery — it decides which sources and nodes are in scope, which proxy groups, rule sets, routing policies and DNS policies are bound, and exposes a stable subscription address per target format.
- **Proxy groups & rule sets**: visual editing, `.rlpack.json` rule-pack import and export, built-in regional templates, and explicit rule set ordering.
- **Routing & DNS policies**: kept private to each configuration, supporting local-rules-first, subscription upstream overlays and explicit overrides, with a preview of the effective order.
- **Multi-format targets**: Mihomo YAML, sing-box JSON and URI / Base64 node subscriptions. Unsupported semantics fail explicitly instead of degrading silently.
- **Referential integrity**: before deleting a referenced object you see its blast radius and can keep invalid markers, replace references in bulk, or remove only what is safe.
- **Local subscription server**: a loopback endpoint guarded by a bearer token, so clients can pull directly; LAN access can be enabled separately.
- **Isolated probing**: optionally add a `sing-box`, `mihomo` or `Xray-core` core for connectivity checks — downloaded in-app at a pinned version, or imported from a local executable you explicitly trust. Probes are advice, not decisions.
- **Desktop experience**: activity log, Chinese / English UI, light / dark themes, system tray residency and a single-instance guard.

## Download & run

0.1.0 is a preview and ships as a single portable Windows x64 executable:

1. Unzip `relayloom-v0.1.0-windows-x64.zip` and run `relayloom.exe`.
2. Workspace data lives in `%LOCALAPPDATA%\Relayloom-v2`; nothing is written to the registry and no system settings are touched.
3. `SHA256SUMS.txt` covers every file in the portable layout; `THIRD_PARTY_LICENSES.md` carries the third-party notices.

> The binary is unsigned, so Windows SmartScreen may warn on the first launch.

The Microsoft Edge WebView2 runtime is required (bundled with Windows 11 and normally present on Windows 10).

## Build from source

<details>
<summary>Prerequisites and the full command set</summary>

Prerequisites:

- Windows 10 / 11 x64
- Go (version specified in [go.mod](go.mod))
- Node.js 24.21.0 and npm 11.19.0 (see [frontend/package.json](frontend/package.json))

```powershell
# Frontend dependencies and unit tests
npm ci --prefix frontend
npm test --prefix frontend

# Build without a release identity: writes build/out, the tray reports 0.0.0-dev+<commit>
./scripts/build-windows.ps1
./scripts/build-windows.ps1 -Version 0.1.0 -Zip -VerifyBindings

# Package a release: explicit version, clean worktree, writes release/
# Assembly only — no tag, no push, no GitHub Release
./scripts/package-windows.ps1 -Version 0.1.0 -Zip

# Optionally also produce an unsigned MSIX (needs makeappx from the Windows SDK)
./scripts/package-windows.ps1 -Version 0.1.0 -Zip -Msix

# Repository hygiene gate: gofmt, go mod tidy, generated dictionaries, version
# consistency and untracked artifacts
./scripts/lint.ps1

# Full gate: backend, desktop integration, frontend unit tests, build and E2E
./scripts/test.ps1 -All
```

**Build and release are two separate flows.** `build-windows.ps1` never writes `release/`, never
requires a clean worktree and never claims a release version. `package-windows.ps1` requires an
explicit version and a clean worktree, stamps the PE resources and restores them afterwards, so
the checkout is clean again when it finishes. The version number has exactly one source
(`VERSION`) and `frontend/package.json` must mirror it; choosing it and performing the
tag/publish stays a human decision.

Frontend typecheck and production build: `npm run build --prefix frontend`. The UI can also be
previewed, and the browser E2E suite run, without launching the Go / Wails host:

```powershell
# Interactive frontend backed by an in-memory mock workspace
npm run dev:mock --prefix frontend

# Headless Edge / Chrome browser E2E suite
npm run test:e2e --prefix frontend

# Regenerate the README screenshots (both languages, both color schemes)
npm run capture:screenshots --prefix frontend
```

</details>

## Project structure

| Directory | Responsibility |
|---|---|
| `cmd/relayloom/` | Wails desktop host, system tray and single-instance guard |
| `internal/domain/` | Core domain models and validation rules |
| `internal/application/` | Application services |
| `internal/adapters/` | Source parsers, probe adapter and target compilers (`target/{shared,mihomo,singbox,uri}`) |
| `internal/infrastructure/` | Storage, networking, kernel management and Windows platform helpers |
| `internal/desktop/` | Wails-bound desktop service layer |
| `internal/architecture/` | Automated Go dependency-boundary gate tests |
| `frontend/` | React 19 + Vite + Ant Design UI |
| `locales/` | Shared Chinese / English dictionaries (see [locales/README.md](locales/README.md)) |
| `assets/screenshots/` | README screenshots generated from the frontend mock workspace |
| `scripts/` | Testing, Windows PE resource generation and packaging scripts |
| `licenses/` | Third-party license notices |

## How it relates to other tools

Relayloom is not a client replacement; it sits upstream of one:

- **Clients** (Clash Verge Rev, FlClash, mihomo-party, sing-box) own traffic capture, the core process, the system proxy and TUN. Relayloom touches none of that.
- **Subscription converters** (Sub-Store, for example) turn one subscription into another format. Relayloom goes further: rules, groups, routing and DNS are long-lived local objects that do not depend on any single refresh.
- Multiple clients can consume the formats produced from the same composition, so all of them behave from one definition.

## Status

0.1.0 preview, Windows x64 only. Known boundaries:

- Configuration management and artifact compilation only — no forwarding, no bundled core.
- Unsigned build; release artifacts are assembled by `scripts/package-windows.ps1` from `VERSION`, and `SHA256SUMS.txt` covers every file.
- History lives in [CHANGELOG](CHANGELOG.md); plans and acceptance criteria live in [docs/](docs/README.md).

## Community

- [Changelog](CHANGELOG.md)
- [Contributing guide](CONTRIBUTING.md)
- [Security policy](SECURITY.md)
- [Code of conduct](CODE_OF_CONDUCT.md)
- [Project documentation (docs/)](docs/README.md)

## Internationalization

Edit strings under `locales/parts/*.json` and run `node locales/merge.mjs` to regenerate
`zh-CN.json` and `en-US.json`. Do not hand-edit generated files.

## License

[MPL-2.0](LICENSE). Third-party license texts ship with releases as `THIRD_PARTY_LICENSES.md`.
