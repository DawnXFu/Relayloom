<div align="center">

<img src="assets/icon.png" width="88" alt="Relayloom">

# Relayloom

**An open-source, local-first Windows proxy configuration workbench**

No server to self-host and no third-party converter: sources, nodes, proxy groups,
rule sets, routing and DNS policies are maintained as independent parts, composed per
configuration, and compiled into validated Mihomo (Clash), sing-box, and URI / Base64
artifacts your clients can import directly.

[简体中文](README.md) · English

![License](https://img.shields.io/badge/license-MPL--2.0-blue?style=flat-square)
![Platform](https://img.shields.io/badge/platform-Windows%20x64-0078D4?style=flat-square)
![Targets](https://img.shields.io/badge/targets-Mihomo%20%7C%20sing--box%20%7C%20URI-2ea44f?style=flat-square)

</div>

<p align="center">
  <img src="assets/screenshots/en/config-detail-light.webp" width="100%" alt="Configuration detail: composition, proxy groups, routing and DNS policies, delivery and diagnostics">
  <br>
  <sub>A real interface capture, generated from the built-in mock workspace by <code>npm run capture:screenshots --prefix frontend</code></sub>
</p>

> **Relayloom only manages configurations.** It never takes over the system proxy, TUN, DNS
> or live traffic forwarding, and it bundles no core. What it produces is subscriptions that
> clients such as Clash Verge Rev, FlClash, mihomo-party, sing-box, Hiddify and Shadowrocket import and serve.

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

- **Manage sources & nodes in one place**: import subscription URLs, share URIs / Base64 lists, Clash / Mihomo YAML and sing-box / Xray JSON (supporting Shadowsocks, VLESS, Trojan, Hysteria2 and AnyTLS), with scheduled refresh and multiple connection definitions per node.
- **Compose configurations like building blocks**: maintain sources, proxy groups, rule sets (`.rlpack.json` import/export and built-in templates), routing policies and DNS presets independently and combine them per configuration — subscription refreshes never wipe out your rules.
- **One definition, multiple client formats**: compile Mihomo YAML and sing-box JSON (with full rules and policies), plus URI / Base64 node subscriptions (nodes only, for clients like Hiddify and Shadowrocket). Unsupported semantics fail loudly instead of silently dropping rules.
- **Built-in local subscription server**: serve token-guarded subscription URLs on loopback for clients to pull directly, with optional LAN sharing.
- **Safe edits & optional probing**: see what depends on a node or rule before deleting it; optionally attach a `sing-box`, `mihomo` or `Xray-core` binary for connectivity checks (advisory only — Relayloom never switches nodes behind your back).
- **Native desktop experience**: light / dark themes, Chinese / English UI, system tray residency, single-instance guard and an activity log.

## Download & quick start

Relayloom ships as a single-file Windows x64 portable archive (requires the WebView2 runtime, pre-installed on Windows 11):

1. **Download & run**: grab `relayloom-v*-windows-x64.zip` from GitHub Releases, extract the single `relayloom.exe` anywhere, and run it. Launching automatically creates (and keeps up to date if moved) a Start Menu shortcut, while workspace data lives in `%LOCALAPPDATA%\Relayloom`. You can optionally enable silent tray autostart (`--tray`) or remove all system traces with **Settings → Uninstall Relayloom**. *(Unsigned build, so SmartScreen may prompt on first launch.)*
2. **Import sources**: add your subscription URLs, node links or existing configs under **Sources & Nodes**.
3. **Compose & deliver**: pick the nodes, rules and routing / DNS policies under **Configurations**, check the client formats you want to deliver, save, and copy the generated subscription URLs into your clients.

## Build from source

<details>
<summary>Prerequisites and the full command set</summary>

Prerequisites:

- Windows 10 / 11 x64
- PowerShell 7.4+ (`pwsh`, required by `scripts/*.ps1`; Windows PowerShell 5.1 is not supported)
- Go (version specified in [go.mod](go.mod))
- Node.js 24 LTS (CI pins 24.21.0 and npm 11.19.0 in [frontend/package.json](frontend/package.json))

```powershell
# Frontend dependencies and unit tests
npm ci --prefix frontend
npm test --prefix frontend

# Build without a release identity: writes build/out, the tray reports 0.0.0-dev+<commit>
./scripts/build-windows.ps1
./scripts/build-windows.ps1 -Version <x.y.z> -Zip -VerifyBindings

# Package a release: explicit version, clean worktree, writes release/
# Assembly only — no tag, no push, no GitHub Release
./scripts/package-windows.ps1 -Version <x.y.z> -Zip

# Optionally also produce an unsigned MSIX (needs makeappx from the Windows SDK)
./scripts/package-windows.ps1 -Version <x.y.z> -Zip -Msix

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

# Regenerate shared i18n dictionaries after editing locales/parts/*.json
node locales/merge.mjs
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

- **Versus proxy clients** (Clash Verge Rev, FlClash, mihomo-party, sing-box, etc.): clients run the core, set the system proxy and forward traffic; Relayloom sits upstream and keeps their configurations in order.
- **Versus subscription converters** (such as Sub-Store, subconverter, and sublink-worker): converters typically require self-hosting a service or sending subscriptions to a third-party backend, relying on override scripts for one-shot format conversion; Relayloom is a zero-deploy native desktop app with a visual GUI — no server to host and no scripts to debug — treating rules, groups, routing and DNS policies as durable local assets that survive subscription refreshes and feed multiple clients from one definition.

## Community & license

- [Changelog](CHANGELOG.md)
- [Contributing guide](CONTRIBUTING.md)
- [Security policy](SECURITY.md)
- [Code of conduct](CODE_OF_CONDUCT.md)
- License: [MPL-2.0](LICENSE) (`LICENSE` and `THIRD_PARTY_LICENSES.md` are embedded inside `relayloom.exe`; `SHA256SUMS.txt` ships alongside the release archive)
