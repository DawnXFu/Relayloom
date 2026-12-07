#Requires -Version 7.4
<#
.SYNOPSIS
    Runs Relayloom Go and/or frontend test suites with a predictable GOTMPDIR.
.DESCRIPTION
    Respects an already-configured GOTMPDIR (environment or `go env GOTMPDIR`).
    When unset, pins GOTMPDIR to build/go-tmp so temporary Go test binaries stay
    inside one predictable, gitignored directory (easy to exclude in local
    antivirus tools and consistent across sandboxed and unsandboxed shells).
    cmd/relayloom embeds frontend/dist, so the backend stage builds the
    frontend assets first when a clean checkout has none.
#>
[CmdletBinding()]
param(
    [switch]$Backend,
    [switch]$Desktop,
    [switch]$Frontend,
    [switch]$All
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true

if (!$Backend -and !$Desktop -and !$Frontend -and !$All) {
    $Backend = $true
}
if ($All) {
    $Backend = $true
    $Desktop = $true
    $Frontend = $true
}

$repoRoot = Split-Path -Parent $PSScriptRoot
Push-Location $repoRoot
try {
    $originalGoTmp = $env:GOTMPDIR
    $configuredGoTmp = if (![string]::IsNullOrWhiteSpace($originalGoTmp)) {
        $originalGoTmp
    } else {
        (go env GOTMPDIR).Trim()
    }
    $overrodeGoTmp = [string]::IsNullOrWhiteSpace($configuredGoTmp)
    try {
        if ($overrodeGoTmp) {
            $goTmp = Join-Path $repoRoot 'build/go-tmp'
            New-Item -ItemType Directory -Path $goTmp -Force | Out-Null
            $env:GOTMPDIR = $goTmp
        }

        if ($Backend -and !(Test-Path (Join-Path $repoRoot 'frontend/dist'))) {
            # cmd/relayloom embeds frontend/dist, so a clean checkout cannot
            # compile the Go gate until the assets exist.
            if (!(Test-Path (Join-Path $repoRoot 'frontend/node_modules'))) {
                throw 'frontend/dist is missing and cmd/relayloom embeds it: run "npm ci --prefix frontend" first, or use -All.'
            }
            Write-Host '==> Building frontend assets embedded by cmd/relayloom' -ForegroundColor Cyan
            npm run build --prefix frontend
        }

        if ($Backend) {
            Write-Host '==> Running backend unit, architecture & cmd tests' -ForegroundColor Cyan
            go test -mod=readonly -tags production ./cmd/... ./internal/domain/... ./internal/application/... ./internal/adapters/... ./internal/infrastructure/... ./internal/architecture/... ./locales
            go vet -mod=readonly -tags production ./cmd/... ./internal/...
        }

        if ($Desktop) {
            Write-Host '==> Running desktop integration tests' -ForegroundColor Cyan
            go test -mod=readonly -tags production ./internal/desktop/...
        }

        if ($Frontend) {
            Write-Host '==> Running frontend unit tests, build & E2E' -ForegroundColor Cyan
            npm test --prefix frontend
            npm run build --prefix frontend
            npm run test:e2e --prefix frontend
        }
    } finally {
        if ($overrodeGoTmp) {
            $env:GOTMPDIR = $originalGoTmp
        }
    }
} finally {
    Pop-Location
}
