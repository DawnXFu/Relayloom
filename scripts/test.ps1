#Requires -Version 7.4
<#
.SYNOPSIS
    Runs Relayloom Go and/or frontend test suites with a workspace-local GOTMPDIR.
.DESCRIPTION
    Pinning GOTMPDIR to build/go-tmp keeps temporary Go test binaries inside one
    predictable, gitignored directory (easy to exclude in local antivirus tools
    and consistent across sandboxed and unsandboxed shells).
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
    $goTmp = Join-Path $repoRoot 'build/go-tmp'
    New-Item -ItemType Directory -Path $goTmp -Force | Out-Null
    $originalGoTmp = $env:GOTMPDIR
    try {
        $env:GOTMPDIR = $goTmp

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
        $env:GOTMPDIR = $originalGoTmp
    }
} finally {
    Pop-Location
}
