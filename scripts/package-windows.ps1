#Requires -Version 7.4
<#
.SYNOPSIS
    Assembles Windows release artifacts for an explicitly stated version.
.DESCRIPTION
    This is the release flow, not the build flow. It requires -Version, requires
    that VERSION and frontend/package.json declare the same number, requires a
    clean working tree, stamps the embedded PE resources with that version and
    leaves the checkout clean again once the artifacts are assembled.

    It publishes nothing: no tag, no push, no GitHub Release. -Zip and -Msix
    only decide which artifact shapes land in release/.

    For a throwaway build of the current worktree use scripts/build-windows.ps1;
    run scripts/test.ps1 for the verification gate.
.PARAMETER Version
    Release version, x.y.z or x.y.z.w. Mandatory, and it must match VERSION.
    Pre-release suffixes are rejected; they belong to development builds.
.PARAMETER Zip
    Also produce relayloom-v<version>-windows-x64.zip (containing only relayloom.exe).
.PARAMETER Msix
    Also produce an unsigned MSIX when makeappx.exe is available.
.PARAMETER OutDir
    Release directory. Defaults to release/, which is gitignored.
.EXAMPLE
    ./scripts/package-windows.ps1 -Version 0.2.0 -Zip
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Version,
    [switch]$Zip,
    [switch]$Msix,
    [string]$OutDir = 'release'
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true

. (Join-Path $PSScriptRoot 'lib/relayloom-build.ps1')

Push-Location (Get-RelayloomRepoRoot)
$buildRoot = $null
$stamped = $false
$licensesInjected = $false
try {
    Assert-RelayloomWorkspace
    Assert-RelayloomBuildHost
    $versions = Resolve-ReleaseVersion $Version
    # One declared number: VERSION, mirrored by the npm metadata.
    Assert-VersionConsistency $versions.Display
    # A release must be built from exactly what is committed: the stamp below
    # rewrites tracked files, so a dirty tree would make the artifact and the
    # commit it claims to represent disagree.
    Assert-RelayloomTreeClean 'Release packaging'

    $buildRoot = Initialize-RelayloomBuildRoot
    Invoke-FrontendBuild $buildRoot
    Assert-BindingsCurrent $buildRoot

    $destination = if ([IO.Path]::IsPathRooted($OutDir)) { [IO.Path]::GetFullPath($OutDir) } else {
        [IO.Path]::GetFullPath((Join-Path (Get-RelayloomRepoRoot) $OutDir))
    }
    $stage = Join-Path $buildRoot ('stage-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $stage | Out-Null
    try {
        $stamped = $true
        Set-WindowsResourceStamp $versions.Windows
        $licensesInjected = $true
        Set-EmbeddedLicenses
        Build-RelayloomBinary -OutFile (Join-Path $stage 'relayloom.exe') -AppLabel $versions.Display
        New-PortableLayout -Directory $stage -DisplayVersion $versions.Display -Zip:$Zip
        Publish-PortableLayout -Stage $stage -Destination $destination `
            -Payload (Get-RelayloomPayload -DisplayVersion $versions.Display -WithMsix:$Msix -WithZip:$Zip)
    } finally {
        if ($licensesInjected) { Restore-EmbeddedLicenses; $licensesInjected = $false }
        if ($stamped) { Restore-WindowsResourceStamp; $stamped = $false }
        Remove-BuildScratch $stage
    }
    Write-Output "Portable release: $destination"

    if ($Msix) {
        $makeAppx = Get-MakeAppx
        if ($makeAppx) {
            $msixPath = Join-Path $destination 'relayloom-windows-x64.msix'
            New-UnsignedMsix $makeAppx $destination $msixPath $versions.Windows
            Write-Output "Unsigned MSIX release: $msixPath"
        } else {
            Write-Warning 'MakeAppx.exe unavailable. The portable release is ready.'
        }
    }

    Assert-RelayloomTreeClean 'Release packaging'
    Write-Output "Version: $($versions.Display) (PE $($versions.Windows)); nothing was tagged or published."
} finally {
    if ($licensesInjected) { Restore-EmbeddedLicenses }
    if ($stamped) { Restore-WindowsResourceStamp }
    Pop-Location
}
