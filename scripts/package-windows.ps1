#Requires -Version 7.4
[CmdletBinding()]
param(
    [string]$Version = '0.1.0',
    [switch]$Zip,
    [switch]$Msix,
    [string]$OutDir = 'release'
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true

function Resolve-ReleaseVersions([string]$Raw) {
    $clean = $Raw.Trim().TrimStart('v', 'V')
    $parts = $clean -split '\.'
    if ($parts.Count -lt 3 -or $parts.Count -gt 4) {
        throw "Version must be semver (x.y.z or x.y.z.w), got: $Raw"
    }
    foreach ($p in $parts) {
        if ($p -notmatch '^\d+$') { throw "Invalid numeric version segment '$p' in: $Raw" }
    }
    $winVersion = if ($parts.Count -eq 3) { "$clean.0" } else { $clean }
    $displayVersion = ($parts[0..2] -join '.')
    return @{ Display = $displayVersion; Windows = $winVersion }
}

function Remove-BuildScratch([string]$Path) {
    if (!(Test-Path -LiteralPath $Path)) { return }
    $directory = Get-Item -LiteralPath $Path -Force
    $prefix = $buildRoot + [IO.Path]::DirectorySeparatorChar
    if (!$directory.PSIsContainer -or !$directory.FullName.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase) -or
        ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
        (Get-ChildItem -LiteralPath $directory.FullName -Recurse -Force -Attributes ReparsePoint)) {
        throw "Scratch cleanup refused outside an ordinary build directory: $Path"
    }
    [IO.Directory]::Delete($directory.FullName, $true)
}

function Add-LicenseTexts([string]$Label, [string]$Directory) {
    $files = @(Get-ChildItem -LiteralPath $Directory -File |
        Where-Object Name -Match '^(license|copying|notice|patents|copyright|unlicense)([.-]|$)' |
        Sort-Object Name)
    if (!$files.Count) { throw "Missing license text for $Label" }
    $licenses.Add("### $Label")
    foreach ($file in $files) {
        $licenses.Add("#### $($file.Name)")
        $licenses.Add("~~~text")
        $licenses.Add((Get-Content -Raw -LiteralPath $file.FullName).TrimEnd())
        $licenses.Add("~~~")
        $licenses.Add('')
    }
}

function Write-ThirdPartyLicenses([string]$Destination) {
    $licenses = [Collections.Generic.List[string]]::new()
    $licenses.Add((Get-Content -Raw -LiteralPath licenses/THIRD-PARTY-NOTICES.md).TrimEnd())
    $licenses.Add('')
    $licenses.Add('## v2fly/domain-list-community domain snapshot (MIT)')
    $licenses.Add('~~~text')
    $licenses.Add((Get-Content -Raw -LiteralPath internal/domain/resources/offline_domains.LICENSE).TrimEnd())
    $licenses.Add('~~~')
    $licenses.Add('')
    $licenses.Add('## License and notice texts from the locked dependency set')
    $licenses.Add('')

    $goRoot = go env GOROOT
    Add-LicenseTexts 'Go standard library and runtime' $goRoot
    $modules = go list -mod=readonly -tags production -deps -f '{{if .Module}}{{.Module.Path}}|{{.Module.Version}}|{{.Module.Dir}}{{end}}' ./cmd/relayloom |
        Where-Object { $_ -and !$_.StartsWith('relayloom|') } | Sort-Object -Unique
    $wailsDirectory = $null
    foreach ($module in $modules) {
        $name, $version, $directory = $module -split '\|', 3
        Add-LicenseTexts "$name $version" $directory
        if ($name -eq 'github.com/wailsapp/wails/v3') { $wailsDirectory = $directory }
    }

    $lock = Get-Content -Raw -LiteralPath frontend/package-lock.json | ConvertFrom-Json -AsHashtable
    foreach ($key in ($lock.packages.Keys | Sort-Object)) {
        if (!$key -or $lock.packages[$key].dev) { continue }
        $locked = $lock.packages[$key]
        $directory = Join-Path frontend $key
        $package = Get-Content -Raw -LiteralPath (Join-Path $directory 'package.json') | ConvertFrom-Json
        if ($package.version -ne $locked.version) { throw "Run npm ci --prefix frontend to sync $key" }
        $label = "$($package.name) $($locked.version) ($($locked.license))"
        if ($package.name -eq '@wailsio/runtime' -and $package.version -eq '3.0.0') {
            Add-LicenseTexts $label $wailsDirectory
        } elseif ($package.name -eq '@ant-design/icons-svg' -and $package.version -eq '4.6.0') {
            Add-LicenseTexts $label 'frontend/node_modules/@ant-design/icons'
        } elseif ($package.name -eq 'is-mobile' -and $package.version -eq '5.0.0') {
            $readme = Get-Content -Raw -LiteralPath (Join-Path $directory 'README.md')
            $sections = $readme -split '(?m)^## License\s*$', 2
            if ($sections.Count -ne 2) { throw "Missing is-mobile license section" }
            $licenses.Add("### $label")
            $licenses.Add($sections[1].Trim())
            $licenses.Add('')
        } else {
            Add-LicenseTexts $label $directory
        }
    }
    Set-Content -LiteralPath $Destination -Value $licenses -Encoding utf8
}

function Write-UnsignedMsix([string]$MakeAppx, [string]$Portable, [string]$Output, [string]$WinVersion) {
    $stage = Join-Path $buildRoot ('msix-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $stage | Out-Null
    try {
        Copy-Item -LiteralPath (Join-Path $Portable 'relayloom.exe'), (Join-Path $Portable 'LICENSE'),
            (Join-Path $Portable 'README.txt'), (Join-Path $Portable 'THIRD_PARTY_LICENSES.md') -Destination $stage
        Add-Type -AssemblyName System.Drawing.Common
        $masterIcon = [Drawing.Image]::FromFile((Join-Path $repoRoot 'assets/icon.png'))
        try {
            foreach ($size in @(44, 50, 150)) {
                $bitmap = [Drawing.Bitmap]::new($size, $size)
                $graphics = [Drawing.Graphics]::FromImage($bitmap)
                try {
                    $graphics.Clear([Drawing.Color]::Transparent)
                    $graphics.InterpolationMode = [Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
                    $graphics.SmoothingMode = [Drawing.Drawing2D.SmoothingMode]::HighQuality
                    $graphics.PixelOffsetMode = [Drawing.Drawing2D.PixelOffsetMode]::HighQuality
                    $graphics.DrawImage($masterIcon, 0, 0, $size, $size)
                    $bitmap.Save((Join-Path $stage "Logo$size.png"), [Drawing.Imaging.ImageFormat]::Png)
                } finally {
                    $graphics.Dispose()
                    $bitmap.Dispose()
                }
            }
        } finally {
            $masterIcon.Dispose()
        }
        @"
<?xml version="1.0" encoding="utf-8"?>
<Package xmlns="http://schemas.microsoft.com/appx/manifest/foundation/windows10"
         xmlns:uap="http://schemas.microsoft.com/appx/manifest/uap/windows10"
         xmlns:rescap="http://schemas.microsoft.com/appx/manifest/foundation/windows10/restrictedcapabilities"
         IgnorableNamespaces="uap rescap">
  <Identity Name="Relayloom.Desktop" Publisher="CN=Relayloom" Version="$WinVersion" ProcessorArchitecture="x64" />
  <Properties>
    <DisplayName>Relayloom</DisplayName>
    <PublisherDisplayName>Relayloom</PublisherDisplayName>
    <Logo>Logo50.png</Logo>
  </Properties>
  <Dependencies>
    <TargetDeviceFamily Name="Windows.Desktop" MinVersion="10.0.22000.0" MaxVersionTested="10.0.26100.0" />
  </Dependencies>
  <Resources><Resource Language="zh-CN" /></Resources>
  <Applications>
    <Application Id="Relayloom" Executable="relayloom.exe" EntryPoint="Windows.FullTrustApplication">
      <uap:VisualElements DisplayName="Relayloom" Description="Relayloom Desktop Workbench"
                          Square44x44Logo="Logo44.png" Square150x150Logo="Logo150.png" BackgroundColor="transparent" />
    </Application>
  </Applications>
  <Capabilities><rescap:Capability Name="runFullTrust" /></Capabilities>
</Package>
"@ | Set-Content -LiteralPath (Join-Path $stage 'AppxManifest.xml') -Encoding utf8
        & $MakeAppx pack /d $stage /p $Output /o
    } finally {
        Remove-BuildScratch $stage
    }
}

Push-Location (Split-Path -Parent $PSScriptRoot)
$repoRoot = (Get-Location).Path
$buildExisted = Test-Path -LiteralPath 'build'
try {
    $platform = go env GOOS GOARCH
    if (!$IsWindows -or ($platform -join '/') -ne 'windows/amd64') { throw 'Windows amd64 Go is required.' }
    $buildRoot = (New-Item -ItemType Directory -Path build -Force).FullName
    if ((Get-Item -LiteralPath $buildRoot).Attributes -band [IO.FileAttributes]::ReparsePoint) {
        throw 'The build directory must be local to the checkout.'
    }
    $temp = Join-Path $buildRoot 'tmp'
    $bindings = Join-Path $buildRoot 'bindings'
    if ((Test-Path -LiteralPath $temp) -or (Test-Path -LiteralPath $bindings)) {
        throw 'build/tmp and build/bindings are reserved as fresh scratch directories for this build.'
    }

    New-Item -ItemType Directory -Path $temp | Out-Null
    $originalTemp, $originalTmp, $originalCompileCache = $env:TEMP, $env:TMP, $env:NODE_DISABLE_COMPILE_CACHE
    try {
        $env:TEMP = $env:TMP = $temp
        $env:NODE_DISABLE_COMPILE_CACHE = '1'
        npm --prefix frontend run build
    } finally {
        $env:TEMP, $env:TMP, $env:NODE_DISABLE_COMPILE_CACHE = $originalTemp, $originalTmp, $originalCompileCache
        Remove-BuildScratch $temp
    }

    New-Item -ItemType Directory -Path $bindings | Out-Null
    try {
        go run github.com/wailsapp/wails/v3/cmd/wails3@v3.0.0 generate bindings -ts -i -names -clean=false -d build/bindings ./cmd/relayloom
        git diff --no-index --ignore-cr-at-eol -- frontend/src/bindings build/bindings
    } finally {
        Remove-BuildScratch $bindings
    }

    if ([string]::IsNullOrWhiteSpace($OutDir)) { throw 'OutDir cannot be empty.' }
    $portable = if ([IO.Path]::IsPathRooted($OutDir)) {
        [IO.Path]::GetFullPath($OutDir)
    } else {
        [IO.Path]::GetFullPath((Join-Path $repoRoot $OutDir))
    }
    $portableParent = Split-Path -Parent $portable
    New-Item -ItemType Directory -Path $portableParent -Force | Out-Null
    if ((Get-Item -LiteralPath $portableParent -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) {
        throw "The release parent directory cannot be a reparse point: $portableParent"
    }

    $versions = Resolve-ReleaseVersions $Version
    $displayVersion = $versions.Display
    $winVersion = $versions.Windows
    $zipName = "relayloom-v$displayVersion-windows-x64.zip"

    $nonce = [guid]::NewGuid().ToString('N')
    $stage = Join-Path $buildRoot "stage-$nonce"
    $prior = Join-Path $buildRoot "prior-$nonce"
    $payload = @('relayloom.exe', 'LICENSE', 'README.txt', 'THIRD_PARTY_LICENSES.md', 'SHA256SUMS.txt', 'relayloom-windows-x64.msix', $zipName)
    if (!(Test-Path -LiteralPath 'LICENSE')) {
        throw 'Missing root LICENSE file.'
    }
    New-Item -ItemType Directory -Path $stage | Out-Null
    try {
        go run scripts/gen-winres.go -version $winVersion
        go build -mod=readonly -tags production -ldflags "-H windowsgui" -o (Join-Path $stage 'relayloom.exe') ./cmd/relayloom
        Copy-Item -LiteralPath LICENSE -Destination (Join-Path $stage 'LICENSE')
        @"
Relayloom v$displayVersion (Windows x64 Portable)

Run relayloom.exe from this directory. Relayloom is licensed under the Mozilla
Public License 2.0 (MPL-2.0; see LICENSE). The application uses the installed
Microsoft Edge WebView2 Runtime and stores its workspace under
%LOCALAPPDATA%\Relayloom-v2. Closing the window keeps it running in the tray.
Use Settings or the tray's Quit command to stop the local subscription listener.

Source import, configuration authoring, target export (Mihomo YAML, sing-box
JSON, URI/Base64), and local subscription delivery work without any external
proxy kernel. No third-party kernel binary is bundled in this package.

For optional in-app active connectivity probing, open Settings to download an
official pinned kernel (sing-box, Mihomo, or Xray-core) on demand or import and
explicitly trust a local executable into %LOCALAPPDATA%\Relayloom-v2\kernels\.

SHA256SUMS.txt lists the SHA-256 checksums of the distributed files.
"@ | Set-Content -LiteralPath (Join-Path $stage 'README.txt') -Encoding utf8
        $licenseOut = Join-Path $stage 'THIRD_PARTY_LICENSES.md'
        Write-ThirdPartyLicenses $licenseOut
        $sumTargets = @('relayloom.exe', 'LICENSE', 'README.txt', 'THIRD_PARTY_LICENSES.md')
        if ($Zip) {
            $zipPath = Join-Path $stage $zipName
            Compress-Archive -Path ($sumTargets | ForEach-Object { Join-Path $stage $_ }) -DestinationPath $zipPath -Force
            $sumTargets += $zipName
        }
        $sums = foreach ($name in $sumTargets) {
            $hash = Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $stage $name)
            "$($hash.Hash.ToLowerInvariant())  $name"
        }
        Set-Content -LiteralPath (Join-Path $stage 'SHA256SUMS.txt') -Value $sums -Encoding ascii

        if (Test-Path -LiteralPath $portable) {
            $old = Get-Item -LiteralPath $portable -Force
            $unexpected = Get-ChildItem -LiteralPath $old.FullName -Force | Where-Object {
                ($_.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
                $_.PSIsContainer -or
                $_.Name -notin $payload
            }
            if (!$old.PSIsContainer -or ($old.Attributes -band [IO.FileAttributes]::ReparsePoint) -or $unexpected) {
                throw "Unexpected files in $portable. Existing directory preserved."
            }
            Move-Item -LiteralPath $old.FullName -Destination $prior
        }
        try {
            Move-Item -LiteralPath $stage -Destination $portable
        } catch {
            if (Test-Path -LiteralPath $prior) { Move-Item -LiteralPath $prior -Destination $portable }
            throw
        }
        Remove-BuildScratch $prior
    } finally {
        Remove-BuildScratch $stage
    }
    Write-Output "Portable release: $portable"

    if ($Msix) {
        $makeAppx = (Get-Command makeappx.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1).Source
        if (!$makeAppx) {
            $sdk = Join-Path ${env:ProgramFiles(x86)} 'Windows Kits/10/bin'
            $makeAppx = (Get-ChildItem -Path "$sdk/*/x64/makeappx.exe" -ErrorAction SilentlyContinue |
                Sort-Object FullName -Descending | Select-Object -First 1).FullName
        }
        if ($makeAppx) {
            if ((Get-AuthenticodeSignature -LiteralPath $makeAppx).Status -ne 'Valid') { throw 'MakeAppx signature is not valid.' }
            $msixPath = Join-Path $portable 'relayloom-windows-x64.msix'
            Write-UnsignedMsix $makeAppx $portable $msixPath $winVersion
            Write-Output "Unsigned MSIX release: $msixPath"
        } else {
            Write-Warning 'MakeAppx.exe unavailable. The portable release is ready.'
        }
    }
} finally {
    if ($buildRoot -and (Test-Path -LiteralPath $buildRoot) -and !$buildExisted -and (@(Get-ChildItem -LiteralPath $buildRoot -Force).Count -eq 0)) {
        [IO.Directory]::Delete($buildRoot, $false)
    }
    Pop-Location
}
