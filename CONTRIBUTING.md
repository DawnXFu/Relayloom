# Contributing to Relayloom

Thank you for your interest in contributing to Relayloom!

## Development Prerequisites

- Windows 10 / 11 x64
- PowerShell 7.4+ (`pwsh`, required by `scripts/*.ps1`; Windows built-in PowerShell 5.1 is not supported)
- Go (version specified in [go.mod](go.mod))
- Node.js 24 LTS (CI pins 24.21.0 and npm 11.19.0 in [frontend/package.json](frontend/package.json))
- Microsoft Edge or Chrome (for browser E2E tests)

## Tests

| Suite | Location | Coverage |
|---|---|---|
| Backend tests | `*_test.go` alongside Go packages | Domain, application, adapters and persistence |
| Go architecture tests | `internal/architecture/` | Package dependency boundaries |
| Frontend unit and architecture tests | `frontend/tests/` | View models, shared helpers and UI dependency boundaries |
| Browser E2E | `frontend/e2e/` | Headless Edge or Chrome against a virtual workspace |

Run frontend and backend checks independently from the repository root on Windows.

```powershell
npm ci --prefix frontend
npm test --prefix frontend
npm run build --prefix frontend
npm run test:e2e --prefix frontend
```

Before opening a pull request, run the repository hygiene gate. It checks `gofmt`, `go mod tidy`, that `locales/zh-CN.json` and `locales/en-US.json` match `locales/parts/`, that `VERSION`, `frontend/package.json` and `CHANGELOG.md` agree, and that no release artifacts are tracked:

```powershell
./scripts/lint.ps1
```

The backend test suite runs without Node.js, a browser, or the desktop application. Use `./scripts/test.ps1 -Backend` (which respects an existing `GOTMPDIR` and otherwise defaults to `build/go-tmp`) or run directly:

```powershell
go test -mod=readonly -tags production ./cmd/... ./internal/domain/... ./internal/application/... ./internal/adapters/... ./internal/infrastructure/... ./internal/architecture/... ./locales
go vet -mod=readonly -tags production ./cmd/... ./internal/...
```

To run the Windows desktop integration suite (`./internal/desktop/...`), use `./scripts/test.ps1 -Desktop`. Because `go test` compiles an unsigned temporary `desktop.test.exe` linking Wails, DPAPI, and Windows process/TCP APIs, some local antivirus tools (such as Windows Defender or Huorong) may flag it; excluding `build/go-tmp` (or configuring your own excluded `GOTMPDIR` via `go env -w GOTMPDIR=...`) resolves the false positive without disabling real-time protection.

See the [browser E2E guide](frontend/e2e/README.md) for browser selection and interactive mock workspace usage. Run `npm run dev:mock --prefix frontend` to open the mock workspace during frontend development.

Build the current worktree to check packaging and the generated Wails bindings. This is the build flow: no version number, no `release/` directory.

```powershell
./scripts/build-windows.ps1 -VerifyBindings
```

Release artifacts are a separate, explicitly versioned flow: `./scripts/package-windows.ps1 -Version <x.y.z> -Zip`. It requires a clean worktree, embeds `LICENSE` and `THIRD_PARTY_LICENSES.md` into `relayloom.exe`, restores tracked files afterwards, and publishes nothing.

## Architecture Boundaries

- `internal/domain/` and `internal/application/` must remain free of I/O and infrastructure imports (enforced by `go test ./internal/architecture/...`).
- `frontend/src/ui/` design-system primitives must remain free of Wails bindings and feature business logic (enforced by `frontend/tests/architectureGates.test.mjs`).
- When modifying Go desktop service signatures, regenerate TypeScript bindings via `./scripts/build-windows.ps1 -VerifyBindings` (or `wails3 generate bindings`) so bindings stay zero-drift.

## Versioning & Release Policy

- **Binary & package version**: Plain three-part SemVer (`x.y.z`) stored in `VERSION` and mirrored in `frontend/package.json` (`frontend/package-lock.json`). Windows PE resources map this to `x.y.z.0`. Pre-release suffixes are reserved for local development builds (`scripts/build-windows.ps1`, which reports `0.0.0-dev+<commit>`).
- **Batched iteration**: Collect fixes and changes under `## [Unreleased]` in `CHANGELOG.md` without bumping `VERSION` on everyday commits. Bump `VERSION` only when cutting a release (`PATCH` for fixes/tweaks/pinned-kernel updates, `MINOR` for new capabilities/protocols/DB migrations, `MAJOR` for `1.0.0` stability and breaking changes).
- **GitHub Releases**: Git tags follow `v<x.y.z>`, while GitHub Release titles include the release date (`Relayloom YYYY-MM-DD (v<x.y.z>)`).
- **Workspace location**: All Windows releases use `%LOCALAPPDATA%\Relayloom` for the current Windows account. Keep this path stable across upgrades, launch modes, and moves of `relayloom.exe`. The packaged desktop smoke test checks that settings survive a launch from a different executable directory.
- **Schema decoupling**: SQLite workspace migrations, rule-pack schemas, and compiler cache versions evolve independently of the app version.

## Pull Requests

1. Keep changes focused and include automated tests for bug fixes or new behavior.
2. Ensure all frontend unit tests, E2E tests, Go tests, and `go vet` pass before opening a PR.
3. Do not commit generated release binaries (`release/`, `build/`, `*.exe`).
