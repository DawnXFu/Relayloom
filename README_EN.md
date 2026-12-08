# Relayloom

[简体中文](README.md) | English

An open-source, local-first proxy configuration workbench.

If you manage multiple subscriptions, self-hosted nodes, and multiple proxy clients, Relayloom lets you decouple and maintain sources, rule sets, routing policies, and DNS policies independently, then compile and validate client-ready artifacts on demand.

> Status: Pre-release development. Currently supports Windows x64.

## Features

- **Sources & Nodes**: Import subscription URLs, share URI lists, and full Clash / Mihomo configs; preserve multiple connection definitions with refresh and isolated probing.
- **Configurations**: Compose sources, nodes, proxy groups, rule sets, routing policies, and DNS policies into delivery units with stable local subscription endpoints per target format.
- **Proxy Groups & Rule Sets**: Visual editing with `.rlpack.json` rule-pack import/export and built-in regional rule templates.
- **Routing & DNS Policies**: Per-configuration policies supporting local rules, subscription overlays, explicit overrides, and shared rule sets.
- **Multi-Format Targets**: Compiles Mihomo YAML, sing-box JSON, and URI / Base64 node subscriptions. Unsupported semantics fail explicitly instead of degrading silently.
- **Isolated Probing**: Optionally connect a user-managed local `sing-box`, `Mihomo`, or `Xray-core` binary for active connectivity checks.
- **Desktop Experience**: Activity log, Chinese / English UI, system tray residency, and single-instance guard.

Relayloom only manages configurations—it never hijacks system proxy, TUN, DNS, or live traffic forwarding.

## Download & Run

Before the first public release, build from source using the steps below. The resulting `relayloom.exe` is a portable single executable that stores workspace data under `%LOCALAPPDATA%\Relayloom-v2` without modifying system settings.

## Build from Source

Prerequisites:

- Windows 10 / 11 x64
- Go (version specified in [go.mod](go.mod))
- Node.js 24.21.0 and npm 11.19.0 (see [frontend/package.json](frontend/package.json))
- Microsoft Edge WebView2 Runtime (pre-installed on Windows 11)

```powershell
# Install frontend dependencies & run unit tests
npm ci --prefix frontend
npm test --prefix frontend

# Build (no release identity): writes build/out, tray reports 0.0.0-dev+<commit>
./scripts/build-windows.ps1
./scripts/build-windows.ps1 -Version 0.2.0 -Zip -VerifyBindings

# Package release artifacts (explicit version, clean tree required, writes release/)
# Assembly only: no tag, no push, no GitHub Release
# VERSION is the single source of the number: -Version must match it, and
# frontend/package.json must mirror it
./scripts/package-windows.ps1 -Version 0.2.0 -Zip

# Optionally package an unsigned MSIX (requires Windows SDK makeappx)
./scripts/package-windows.ps1 -Version 0.2.0 -Zip -Msix

# Repository hygiene gate: gofmt, go mod tidy, generated dictionaries,
# version consistency and untracked artifacts
./scripts/lint.ps1

# Full gate: backend, desktop integration, frontend unit tests, build and E2E
./scripts/test.ps1 -All

# Or run the Go commands directly
./scripts/test.ps1 -Backend
go test -mod=readonly -tags production ./cmd/... ./internal/domain/... ./internal/application/... ./internal/adapters/... ./internal/infrastructure/... ./internal/architecture/... ./locales
go vet -mod=readonly -tags production ./cmd/... ./internal/...
```

**Build and release are two separate flows.** `build-windows.ps1` never writes `release/`, never requires a clean worktree and never claims a release version. `package-windows.ps1` requires an explicit version and a clean worktree, stamps the PE resources and restores them afterwards, so the checkout is clean again when it finishes. The version number has exactly one source (`VERSION`); choosing it and performing the tag/publish stays a human decision.

Frontend typecheck & production build: `npm run build --prefix frontend`.

To preview the UI or run browser E2E tests without launching the Go/Wails host:

```powershell
# Launch interactive frontend with an in-memory mock workspace
npm run dev:mock --prefix frontend

# Run headless Edge/Chrome browser E2E suite
npm run test:e2e --prefix frontend
```

## Project Structure

| Directory | Responsibility |
|---|---|
| `cmd/relayloom/` | Wails desktop host, system tray, and single-instance guard |
| `internal/domain/` | Core domain models and validation rules |
| `internal/application/` | Application use cases and orchestration |
| `internal/adapters/` | Source parsers, probe adapter, and target compilers (`target/{shared,mihomo,singbox,uri}`) |
| `internal/infrastructure/` | SQLite persistence, HTTP delivery, kernel management, and Windows platform helpers |
| `internal/desktop/` | Wails-bound desktop service layer |
| `internal/architecture/` | Automated Go dependency-boundary gate tests |
| `frontend/` | React 19 + Vite + Ant Design UI |
| `locales/` | Shared Chinese / English dictionaries (see [locales/README.md](locales/README.md)) |
| `scripts/` | Testing, Windows PE resource generation, and packaging scripts |
| `licenses/` | Third-party license notices |

## Internationalization

Edit strings under `locales/parts/*.json` and run `node locales/merge.mjs` to regenerate `zh-CN.json` and `en-US.json`. Do not hand-edit generated files.

## Community & Governance

- [Changelog](CHANGELOG.md)
- [Contributing Guide](CONTRIBUTING.md)
- [Security Policy](SECURITY.md)
- [Code of Conduct](CODE_OF_CONDUCT.md)

## License

[MPL-2.0](LICENSE). Full third-party license texts are bundled with releases as `THIRD_PARTY_LICENSES.md`.
