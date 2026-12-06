# Contributing to Relayloom

Thank you for your interest in contributing to Relayloom!

## Development Prerequisites

- Windows 10 / 11 x64
- Go (version specified in [go.mod](go.mod))
- Node.js 24.21.0 and npm 11.19.0 (specified in [frontend/package.json](frontend/package.json))
- Microsoft Edge or Chrome (for browser E2E tests)

## Common Commands

```powershell
# Frontend unit & architecture tests
npm ci --prefix frontend
npm test --prefix frontend

# Frontend typecheck & production build
npm run build --prefix frontend

# Interactive frontend with stateful mock workspace (no Go/Wails required)
npm run dev:mock --prefix frontend

# Full headless browser E2E suite (18 cases)
npm run test:e2e --prefix frontend

# Go tests & static checks
go test -mod=readonly -tags production ./...
go vet -mod=readonly -tags production ./...

# Build portable Windows release into release/
./scripts/package-windows.ps1
```

## Architecture Boundaries

- `internal/domain/` and `internal/application/` must remain free of I/O and infrastructure imports (enforced by `go test ./internal/architecture/...`).
- `frontend/src/ui/` design-system primitives must remain free of Wails bindings and feature business logic (enforced by `frontend/tests/architectureGates.test.mjs`).
- When modifying Go desktop service signatures, regenerate TypeScript bindings via `./scripts/package-windows.ps1` (or `wails3 generate bindings`) so bindings stay zero-drift.

## Pull Requests

1. Keep changes focused and include automated tests for bug fixes or new behavior.
2. Ensure all frontend unit tests, E2E tests, Go tests, and `go vet` pass before opening a PR.
3. Do not commit generated release binaries (`release/`, `build/`, `*.exe`).
