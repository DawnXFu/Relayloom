#Requires -Version 7.4
[CmdletBinding()]
param([switch]$Msix)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true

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
    $licenses.Add((Get-Content -Raw -LiteralPath docs/implementation/I18-licenses.md).TrimEnd())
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

function Write-UnsignedMsix([string]$MakeAppx, [string]$Portable, [string]$Output) {
    $stage = Join-Path $buildRoot ('msix-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $stage | Out-Null
    try {
        Copy-Item -LiteralPath (Join-Path $Portable 'relayloom.exe'), (Join-Path $Portable 'README.txt'),
            (Join-Path $Portable 'THIRD_PARTY_LICENSES.md') -Destination $stage
        Add-Type -AssemblyName System.Drawing.Common
        foreach ($size in @(44, 50, 150)) {
            $bitmap = [Drawing.Bitmap]::new($size, $size)
            $graphics = [Drawing.Graphics]::FromImage($bitmap)
            try {
                $graphics.Clear([Drawing.Color]::FromArgb(33, 111, 174))
                for ($line = 0; $line -lt 3; $line++) {
                    $graphics.FillRectangle([Drawing.Brushes]::White, [int]($size * 0.25),
                        [int]($size * (0.27 + $line * 0.18)), [int]($size * (0.50 - $line * 0.09)), [int]($size * 0.09))
                }
                $bitmap.Save((Join-Path $stage "Logo$size.png"), [Drawing.Imaging.ImageFormat]::Png)
            } finally {
                $graphics.Dispose()
                $bitmap.Dispose()
            }
        }
        @'
<?xml version="1.0" encoding="utf-8"?>
<Package xmlns="http://schemas.microsoft.com/appx/manifest/foundation/windows10"
         xmlns:uap="http://schemas.microsoft.com/appx/manifest/uap/windows10"
         xmlns:rescap="http://schemas.microsoft.com/appx/manifest/foundation/windows10/restrictedcapabilities"
         IgnorableNamespaces="uap rescap">
  <Identity Name="Relayloom.G4.Candidate" Publisher="CN=Relayloom G4 Candidate" Version="0.1.0.0" ProcessorArchitecture="x64" />
  <Properties>
    <DisplayName>Relayloom G4 Candidate</DisplayName>
    <PublisherDisplayName>Relayloom</PublisherDisplayName>
    <Logo>Logo50.png</Logo>
  </Properties>
  <Dependencies>
    <TargetDeviceFamily Name="Windows.Desktop" MinVersion="10.0.22000.0" MaxVersionTested="10.0.26100.0" />
  </Dependencies>
  <Resources><Resource Language="zh-CN" /></Resources>
  <Applications>
    <Application Id="Relayloom" Executable="relayloom.exe" EntryPoint="Windows.FullTrustApplication">
      <uap:VisualElements DisplayName="Relayloom" Description="Relayloom G4 development candidate"
                          Square44x44Logo="Logo44.png" Square150x150Logo="Logo150.png" BackgroundColor="transparent" />
    </Application>
  </Applications>
  <Capabilities><rescap:Capability Name="runFullTrust" /></Capabilities>
</Package>
'@ | Set-Content -LiteralPath (Join-Path $stage 'AppxManifest.xml') -Encoding utf8
        & $MakeAppx pack /d $stage /p $Output /o
    } finally {
        Remove-BuildScratch $stage
    }
}

Push-Location (Split-Path -Parent $PSScriptRoot)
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
    go build -mod=readonly -tags production -ldflags "-H windowsgui" -o build/relayloom.exe ./cmd/relayloom

    $candidateRoot = (New-Item -ItemType Directory -Path build/candidate -Force).FullName
    if ((Get-Item -LiteralPath $candidateRoot).Attributes -band [IO.FileAttributes]::ReparsePoint) {
        throw 'The candidate directory must be local to build.'
    }
    $portable = Join-Path $candidateRoot 'relayloom-windows-x64'
    $nonce = [guid]::NewGuid().ToString('N')
    $stage = Join-Path $candidateRoot "stage-$nonce"
    $prior = Join-Path $candidateRoot "prior-$nonce"
    $payload = @('relayloom.exe', 'README.txt', 'THIRD_PARTY_LICENSES.md', 'SHA256SUMS.txt', 'kernels')
    $kernelSrcDir = 'build/g5-kernels/sing-box-v1.14.6/sing-box-1.14.6-windows-amd64'
    $kernelExeSrc = Join-Path $kernelSrcDir 'sing-box.exe'
    $kernelLicSrc = Join-Path $kernelSrcDir 'LICENSE'
    $expectedKernelHash = 'fc8ccbf26ea9d351ec3d7484e6420427513aca2b3d9520b5d68f23efa2f7d419'
    if (!(Test-Path -LiteralPath $kernelExeSrc) -or !(Test-Path -LiteralPath $kernelLicSrc)) {
        throw "Missing G5-approved sing-box kernel payload at $kernelSrcDir"
    }
    $actualKernelHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $kernelExeSrc).Hash.ToLowerInvariant()
    if ($actualKernelHash -ne $expectedKernelHash) {
        throw "sing-box.exe SHA-256 mismatch: got $actualKernelHash, expected $expectedKernelHash"
    }
    New-Item -ItemType Directory -Path $stage | Out-Null
    try {
        Copy-Item -LiteralPath build/relayloom.exe -Destination (Join-Path $stage 'relayloom.exe')
        $stageKernels = Join-Path $stage 'kernels'
        New-Item -ItemType Directory -Path $stageKernels | Out-Null
        Copy-Item -LiteralPath $kernelExeSrc -Destination (Join-Path $stageKernels 'sing-box.exe')
        Copy-Item -LiteralPath $kernelLicSrc -Destination (Join-Path $stageKernels 'SING_BOX_LICENSE.txt')
        @'
Relayloom G5 acceptance candidate for Windows 11 x64

Run relayloom.exe from this directory. The application uses the installed
Microsoft Edge WebView2 Runtime and stores its workspace under
%LOCALAPPDATA%\Relayloom-v2. Closing the window keeps it running in the tray.
Use Settings or the tray's Quit command to stop the local subscription listener.

Configuration generation works without any external kernel. This portable
package bundles the G5-approved sing-box v1.14.6 binary under
kernels\sing-box.exe (GPL-3.0-or-later; license in kernels\SING_BOX_LICENSE.txt)
for optional in-app active connectivity probing, with pinned SHA-256
verification. It is discovered automatically; there is no kernel path to
configure. Keep kernels\sing-box.exe next to relayloom.exe. If the component
is missing or damaged, re-extract or reinstall this package.

SHA256SUMS.txt lists the hashes of the portable files. Public release
requires G6 approval.
'@ | Set-Content -LiteralPath (Join-Path $stage 'README.txt') -Encoding utf8
        $licenseOut = Join-Path $stage 'THIRD_PARTY_LICENSES.md'
        Write-ThirdPartyLicenses $licenseOut
        $kernelLicenseBody = (Get-Content -Raw -LiteralPath $kernelLicSrc).TrimEnd()
        Add-Content -LiteralPath $licenseOut -Encoding utf8 -Value @"

## Bundled detection kernel: sing-box v1.14.6 (GPL-3.0-or-later)

- Corresponding source and release archive: https://github.com/SagerNet/sing-box/releases/tag/v1.14.6
- Bundled binary: ``kernels/sing-box.exe`` (SHA-256 ``$expectedKernelHash``)

~~~text
$kernelLicenseBody
~~~
"@
        $sumTargets = @('relayloom.exe', 'README.txt', 'THIRD_PARTY_LICENSES.md', 'kernels/sing-box.exe', 'kernels/SING_BOX_LICENSE.txt')
        $sums = foreach ($name in $sumTargets) {
            $hash = Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $stage $name)
            "$($hash.Hash.ToLowerInvariant())  $name"
        }
        Set-Content -LiteralPath (Join-Path $stage 'SHA256SUMS.txt') -Value $sums -Encoding ascii

        if (Test-Path -LiteralPath $portable) {
            $old = Get-Item -LiteralPath $portable -Force
            $unexpected = Get-ChildItem -LiteralPath $old.FullName -Force | Where-Object {
                ($_.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
                $_.Name -notin $payload -or
                ($_.PSIsContainer -and $_.Name -ne 'kernels')
            }
            $kernelsOld = Join-Path $old.FullName 'kernels'
            if (Test-Path -LiteralPath $kernelsOld) {
                $unexpectedKernels = Get-ChildItem -LiteralPath $kernelsOld -Force | Where-Object {
                    $_.PSIsContainer -or ($_.Attributes -band [IO.FileAttributes]::ReparsePoint) -or $_.Name -notin @('sing-box.exe', 'SING_BOX_LICENSE.txt')
                }
                if ($unexpectedKernels) { $unexpected = @($unexpected) + @($unexpectedKernels) }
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
    Write-Output "Portable candidate: $portable"

    if ($Msix) {
        $makeAppx = (Get-Command makeappx.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1).Source
        if (!$makeAppx) {
            $sdk = Join-Path ${env:ProgramFiles(x86)} 'Windows Kits/10/bin'
            $makeAppx = (Get-ChildItem -Path "$sdk/*/x64/makeappx.exe" -ErrorAction SilentlyContinue |
                Sort-Object FullName -Descending | Select-Object -First 1).FullName
        }
        if ($makeAppx) {
            if ((Get-AuthenticodeSignature -LiteralPath $makeAppx).Status -ne 'Valid') { throw 'MakeAppx signature is not valid.' }
            $msixPath = Join-Path $candidateRoot 'relayloom-windows-x64.msix'
            Write-UnsignedMsix $makeAppx $portable $msixPath
            Write-Output "Unsigned MSIX candidate: $msixPath"
        } else {
            Write-Warning 'MakeAppx.exe unavailable. The portable candidate is ready.'
        }
    }
} finally {
    Pop-Location
}
