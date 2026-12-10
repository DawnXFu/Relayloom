#Requires -Version 7.4
<#
.SYNOPSIS
    Builds the Windows x64 desktop binary from the current worktree.
.DESCRIPTION
    This is the build flow, not the release flow. It never writes to release/,
    never requires a clean worktree and never claims a release version: without
    -Version the binary reports 0.0.0-dev+<commit> in its tray menu, and the
    embedded PE version resource stays whatever the checkout carries.

    Use scripts/package-windows.ps1 when you need release artifacts with a real
    version number. Run scripts/test.ps1 for the verification gate.
.PARAMETER Version
    Optional base version (x.y.z). The result stays a development build:
    <Version>-dev+<commit>. Use package-windows.ps1 for a release version.
.PARAMETER OutDir
    Output directory. Defaults to build/out, which is gitignored.
.PARAMETER Zip
    Also produce a portable zip next to the binary.
.PARAMETER VerifyBindings
    Regenerate the TypeScript bindings and fail on drift. Off by default because
    it downloads the wails3 toolchain.
.EXAMPLE
    ./scripts/build-windows.ps1
.EXAMPLE
    ./scripts/build-windows.ps1 -Version 0.2.0 -Zip -VerifyBindings
#>
[CmdletBinding()]
param(
    [string]$Version,
    [string]$OutDir = 'build/out',
    [switch]$Zip,
    [switch]$VerifyBindings
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true

. (Join-Path $PSScriptRoot 'lib/relayloom-build.ps1')

Push-Location (Get-RelayloomRepoRoot)
$buildRoot = $null
try {
    Assert-RelayloomWorkspace
    Assert-RelayloomBuildHost
    $displayVersion = Resolve-DevelopmentVersion $Version
    $buildRoot = Initialize-RelayloomBuildRoot

    Invoke-FrontendBuild $buildRoot
    if ($VerifyBindings) { Assert-BindingsCurrent $buildRoot }

    $destination = if ([IO.Path]::IsPathRooted($OutDir)) { [IO.Path]::GetFullPath($OutDir) } else {
        [IO.Path]::GetFullPath((Join-Path (Get-RelayloomRepoRoot) $OutDir))
    }
    $stage = Join-Path $buildRoot ('stage-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $stage | Out-Null
    $licensesInjected = $false
    try {
        # The resource stamp is a release concern: a build leaves the tracked
        # icon and version resource files exactly as the checkout has them.
        if (Test-RelayloomEmbeddedLicenseFilesClean) {
            $licensesInjected = $true
            Set-EmbeddedLicenses
        }
        Build-RelayloomBinary -OutFile (Join-Path $stage 'relayloom.exe') -AppLabel $displayVersion
        New-PortableLayout -Directory $stage -DisplayVersion $displayVersion -Zip:$Zip
        Publish-PortableLayout -Stage $stage -Destination $destination `
            -Payload (Get-RelayloomPayload -DisplayVersion $displayVersion -WithZip:$Zip)
    } finally {
        if ($licensesInjected) { Restore-EmbeddedLicenses }
        Remove-BuildScratch $stage
    }

    Write-Output "Development build: $destination"
    Write-Output "Tray reports: Relayloom $displayVersion"
    if (!(Test-RelayloomResourceFilesClean)) {
        throw 'A build must not rewrite the tracked PE resource files; stamping them belongs to package-windows.ps1.'
    }
} finally {
    Pop-Location
}
