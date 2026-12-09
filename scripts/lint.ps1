#Requires -Version 7.4
<#
.SYNOPSIS
    Repository hygiene gate: formatting, module tidiness, generated dictionaries,
    version consistency and untracked build artifacts.
.DESCRIPTION
    Everything here is cheap and deterministic, so it runs on every push and again
    in the release flow. It never builds the desktop binary: scripts/test.ps1 owns
    the test gates and scripts/build-windows.ps1 owns the build flow.

    Run from anywhere; the script resolves the repository root itself.
#>
[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true

$repoRoot = Split-Path -Parent $PSScriptRoot
Push-Location $repoRoot
try {
    Write-Host '==> Go sources are gofmt clean' -ForegroundColor Cyan
    $unformatted = @(gofmt -l ./cmd ./internal ./locales ./scripts/gen-winres.go)
    if ($unformatted.Count -gt 0) {
        throw ("gofmt drift; run 'gofmt -w' on:`n" + ($unformatted -join "`n"))
    }

    Write-Host '==> Module files are tidy' -ForegroundColor Cyan
    # go mod tidy -diff exits non-zero when it would rewrite go.mod/go.sum, but
    # PSNativeCommandUseErrorActionPreference would turn that into an opaque
    # native-command exception, so the exit code is inspected by hand.
    $nativePreference = $PSNativeCommandUseErrorActionPreference
    $PSNativeCommandUseErrorActionPreference = $false
    try {
        go mod tidy -diff
        $tidyExit = $LASTEXITCODE
    } finally {
        $PSNativeCommandUseErrorActionPreference = $nativePreference
    }
    if ($tidyExit -ne 0) {
        throw 'go.mod/go.sum are not tidy; run "go mod tidy" and commit the result.'
    }

    Write-Host '==> Generated dictionaries match locales/parts' -ForegroundColor Cyan
    node locales/merge.mjs
    $localeDrift = @(& git status --porcelain -- locales)
    if ($localeDrift.Count -ne 0) {
        throw ("Generated dictionaries are stale; run 'node locales/merge.mjs' and commit`n" + ($localeDrift -join "`n"))
    }

    Write-Host '==> READMEs reference real images and keep one structure' -ForegroundColor Cyan
    # Structure and wiring only: prose and screenshot pixels are not deterministic.
    node scripts/readme-check.mjs

    Write-Host '==> Release version has one source' -ForegroundColor Cyan
    $version = (Get-Content (Join-Path $repoRoot 'VERSION') -Raw).Trim()
    if ($version -notmatch '^\d+\.\d+\.\d+$') {
        throw "VERSION must be a plain x.y.z release number, got '$version'."
    }
    $npmVersion = (Get-Content (Join-Path $repoRoot 'frontend/package.json') -Raw | ConvertFrom-Json).version
    if ($npmVersion -ne $version) {
        throw "VERSION ($version) and frontend/package.json ($npmVersion) disagree; scripts/package-windows.ps1 would refuse to package either way."
    }
    if (!(Select-String -Path (Join-Path $repoRoot 'CHANGELOG.md') -SimpleMatch "## [$version]" -Quiet)) {
        throw "CHANGELOG.md has no '## [$version]' section for the current VERSION."
    }

    Write-Host '==> Packaging definitions stay parameterized and complete' -ForegroundColor Cyan
    $issPath = Join-Path $repoRoot 'packaging/windows/relayloom.iss'
    if (!(Test-Path -LiteralPath $issPath)) { throw 'Missing packaging/windows/relayloom.iss.' }
    if (!(Test-Path -LiteralPath (Join-Path $repoRoot 'packaging/windows/ChineseSimplified.isl'))) {
        throw 'Missing packaging/windows/ChineseSimplified.isl.'
    }
    if (!(Select-String -Path $issPath -SimpleMatch 'AppVersion={#MyAppVersion}' -Quiet) -or
        !(Select-String -Path $issPath -SimpleMatch 'VersionInfoVersion={#MyWinVersion}' -Quiet)) {
        throw 'packaging/windows/relayloom.iss must source AppVersion and VersionInfoVersion from preprocessor defines, never hardcode a version.'
    }
    foreach ($asset in @('relayloom.ico', 'wizard-small.bmp', 'wizard-banner.bmp', 'wizard-banner-dark.bmp')) {
        if (!(Test-Path -LiteralPath (Join-Path $repoRoot "packaging/windows/assets/$asset"))) {
            throw "Missing installer asset packaging/windows/assets/$asset; regenerate via: go run scripts/gen-winres.go -installer-assets"
        }
    }

    Write-Host '==> No generated artifacts are tracked' -ForegroundColor Cyan
    $artifacts = @(& git ls-files -- 'release/*' 'build/*' 'frontend/dist/*' '*.exe' '*.msix')
    if ($artifacts.Count -ne 0) {
        throw ("release/build artifacts must stay untracked:`n" + ($artifacts -join "`n"))
    }

    Write-Host 'Hygiene gate passed.' -ForegroundColor Green
} finally {
    Pop-Location
}
