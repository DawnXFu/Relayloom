# Shared implementation behind the two independent Windows flows:
#   scripts/build-windows.ps1    - build a working tree, no release identity
#   scripts/package-windows.ps1  - assemble release artifacts for a stated version
#
# Dot-source this file; it defines functions only and runs nothing on its own.
# Every function that shells out expects the caller's location to be the
# repository root, which Assert-RelayloomWorkspace verifies.

$script:RelayloomRepoRoot = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '../..'))
# build/ is gitignored: scratch space, staging directories and default output all
# live under it so neither flow can pollute a tracked path by accident.
$script:RelayloomBuildRoot = Join-Path $script:RelayloomRepoRoot 'build'
# gen-winres.go rewrites these tracked files; only the release flow stamps them
# and it restores them afterwards, so a build never dirties the checkout.
$script:RelayloomResourceFiles = @(
    'cmd/relayloom/rsrc_windows_amd64.syso',
    'cmd/relayloom/tray_icon.png',
    'frontend/src/assets/logo.png'
)
# Build/release scripts populate these tracked placeholders before `go build` so
# LICENSE and THIRD_PARTY_LICENSES.md are embedded into relayloom.exe, then
# restore them to HEAD in a finally block.
$script:RelayloomEmbeddedLicenseFiles = @(
    'internal/desktop/embedded_licenses/LICENSE',
    'internal/desktop/embedded_licenses/THIRD_PARTY_LICENSES.md'
)

function Get-RelayloomRepoRoot { $script:RelayloomRepoRoot }
function Get-RelayloomBuildRoot { $script:RelayloomBuildRoot }

function Assert-RelayloomWorkspace {
    $current = [IO.Path]::GetFullPath((Get-Location).Path)
    if ($current -ne $script:RelayloomRepoRoot) {
        throw "Run this script from the repository root (expected $($script:RelayloomRepoRoot), got $current)."
    }
}

# Asserts the host can produce a Windows x64 binary at all.
function Assert-RelayloomBuildHost {
    $platform = (go env GOOS GOARCH) -join '/'
    if (!$IsWindows -or $platform -ne 'windows/amd64') {
        throw "Windows amd64 Go is required (host is $platform)."
    }
}

# Resolves a release version: x.y.z or x.y.z.w, optional leading v.
# Returns the display version and the 4-part Windows file/product version.
function Resolve-PortableVersion([string]$Raw) {    $clean = $Raw.Trim().TrimStart('v', 'V')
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

# Rejects anything that is not a plain release version. A pre-release suffix or
# build metadata belongs to a development build and must not reach release/.
function Resolve-ReleaseVersion([string]$Raw) {
    if ($Raw -match '[+-]') {
        throw "A release version must be numeric (x.y.z), got: $Raw. Development builds use scripts/build-windows.ps1 instead."
    }
    return Resolve-PortableVersion $Raw
}

# VERSION is the single declared number for the project. CHANGELOG records what
# changed; the npm metadata mirrors the same number so no file disagrees about
# what release this is.
function Get-DeclaredVersion {
    $path = Join-Path $script:RelayloomRepoRoot 'VERSION'
    if (!(Test-Path -LiteralPath $path)) { throw 'Missing VERSION file at the repository root.' }
    $raw = (Get-Content -Raw -LiteralPath $path).Trim()
    if ([string]::IsNullOrWhiteSpace($raw)) { throw 'VERSION is empty.' }
    return (Resolve-PortableVersion $raw).Display
}

function Get-NpmPackageVersion {
    $package = Get-Content -Raw -LiteralPath (Join-Path $script:RelayloomRepoRoot 'frontend/package.json') | ConvertFrom-Json
    return $package.version
}

# A release must not invent a version that no file declares, and the npm package
# metadata must agree with it.
function Assert-VersionConsistency([string]$DisplayVersion) {
    $declared = Get-DeclaredVersion
    if ($declared -ne $DisplayVersion) {
        throw "VERSION declares $declared but -Version is $DisplayVersion. Update VERSION before releasing a new number."
    }
    $npm = Get-NpmPackageVersion
    if ($npm -ne $declared) {
        throw "frontend/package.json declares $npm but VERSION declares $declared. Keep them in sync (npm pkg set version=$declared --prefix frontend)."
    }
}

function Get-RelayloomCommit([int]$Length = 7) {    $sha = (& git rev-parse --short=$Length HEAD).Trim()
    if ($LASTEXITCODE -ne 0 -or [string]::IsNullOrWhiteSpace($sha)) { throw 'git rev-parse failed; this must run inside the repository.' }
    return $sha
}

# A development build identifies itself by commit and never claims a release
# version: 0.0.0-dev+sha, plus a -dirty marker when the tree has local changes.
function Resolve-DevelopmentVersion([string]$Raw) {
    $sha = Get-RelayloomCommit
    $dirty = if (Test-RelayloomTreeClean) { '' } else { '-dirty' }
    if ([string]::IsNullOrWhiteSpace($Raw)) { return "0.0.0-dev+$sha$dirty" }
    $base = (Resolve-PortableVersion $Raw).Display
    return "$base-dev+$sha$dirty"
}

function Test-RelayloomTreeClean {
    $status = @(& git status --porcelain)
    if ($LASTEXITCODE -ne 0) { throw 'git status failed; this must run inside the repository.' }
    return $status.Count -eq 0
}

# The build flow may run on a dirty worktree, but it must leave the tracked PE
# resource files alone: stamping them is the release flow's job.
function Test-RelayloomResourceFilesClean {
    $status = @(& git status --porcelain -- $script:RelayloomResourceFiles)
    if ($LASTEXITCODE -ne 0) { throw 'git status failed; this must run inside the repository.' }
    return $status.Count -eq 0
}

function Test-RelayloomEmbeddedLicenseFilesClean {
    $status = @(& git status --porcelain -- $script:RelayloomEmbeddedLicenseFiles)
    if ($LASTEXITCODE -ne 0) { throw 'git status failed; this must run inside the repository.' }
    return $status.Count -eq 0
}

function Assert-RelayloomTreeClean([string]$Purpose) {
    $status = @(& git status --porcelain)
    if ($status.Count -ne 0) {
        throw "$Purpose requires a clean working tree; commit or stash these paths first:`n$($status -join "`n")"
    }
}

function Remove-BuildScratch([string]$Path) {
    if (!(Test-Path -LiteralPath $Path)) { return }
    $directory = Get-Item -LiteralPath $Path -Force
    $prefix = $script:RelayloomBuildRoot + [IO.Path]::DirectorySeparatorChar
    if (!$directory.PSIsContainer -or !$directory.FullName.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase) -or
        ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
        (Get-ChildItem -LiteralPath $directory.FullName -Recurse -Force -Attributes ReparsePoint)) {
        throw "Scratch cleanup refused outside an ordinary build directory: $Path"
    }
    [IO.Directory]::Delete($directory.FullName, $true)
}

function Initialize-RelayloomBuildRoot {
    $root = (New-Item -ItemType Directory -Path $script:RelayloomBuildRoot -Force).FullName
    if ((Get-Item -LiteralPath $root).Attributes -band [IO.FileAttributes]::ReparsePoint) {
        throw 'The build directory must be local to the checkout.'
    }
    return $root
}

# Reuses a scratch directory for the length of one build step. A previous run
# killed mid-build leaves its scratch behind; the path is validated as an ordinary
# directory under build/, so discarding it is safe. Two runs of the same flow at
# once still collide, and that stays deliberate: one build per checkout.
function Reset-BuildScratch([string]$Path) {
    Remove-BuildScratch $Path
    New-Item -ItemType Directory -Path $Path | Out-Null
}

# Builds the Vite bundle that cmd/relayloom embeds. TEMP is redirected into
# build/ so a sandboxed or antivirus-scanned TEMP cannot fail the build midway.
function Invoke-FrontendBuild([string]$BuildRoot) {
    $temp = Join-Path $BuildRoot 'tmp'
    Reset-BuildScratch $temp
    $originalTemp, $originalTmp, $originalCompileCache = $env:TEMP, $env:TMP, $env:NODE_DISABLE_COMPILE_CACHE
    try {
        $env:TEMP = $env:TMP = $temp
        $env:NODE_DISABLE_COMPILE_CACHE = '1'
        npm --prefix frontend run build
    } finally {
        $env:TEMP, $env:TMP, $env:NODE_DISABLE_COMPILE_CACHE = $originalTemp, $originalTmp, $originalCompileCache
        Remove-BuildScratch $temp
    }
}

# Regenerates the TypeScript bindings into build/ and diffs them against the
# committed copies, so a signature change cannot ship without its bindings.
# Opt-in for local builds: the generator is a Go tool that the first run has to
# download, which is why a local build does not pay that cost by default.
function Assert-BindingsCurrent([string]$BuildRoot) {
    $wailsVersion = go list -mod=readonly -m -f '{{.Version}}' github.com/wailsapp/wails/v3
    if (!$wailsVersion) { throw 'Could not determine the Wails version from go.mod.' }
    $generator = "github.com/wailsapp/wails/v3/cmd/wails3@$wailsVersion"
    $bindings = Join-Path $BuildRoot 'bindings'
    Reset-BuildScratch $bindings
    try {
        try {
            go run $generator generate bindings -ts -i -names -clean=false -d build/bindings ./cmd/relayloom
        } catch {
            $hint = @(
                'Could not run the wails3 bindings generator.',
                'Its first run downloads the tool (network access required once; the module cache covers later runs).',
                'Pre-warm it with either of these, then retry:',
                "  go run $generator version",
                '  ./scripts/build-windows.ps1 -VerifyBindings',
                ''
            ) -join [Environment]::NewLine
            throw ($hint + [Environment]::NewLine + $_)
        }
        git diff --no-index --ignore-cr-at-eol -- frontend/src/bindings build/bindings
    } finally {
        Remove-BuildScratch $bindings
    }
}

# Rewrites the embedded PE icon/version/manifest resources for one version.
# The caller owns restoring them: see Restore-WindowsResourceStamp.
function Set-WindowsResourceStamp([string]$WindowsVersion) {
    go run scripts/gen-winres.go -version $WindowsVersion
}

function Restore-WindowsResourceStamp {
    # Only the files this flow stamped are restored; anything else the caller
    # left dirty is their business. The release flow asserts a clean tree first,
    # so this always returns the checkout to the commit being released.
    & git restore --source=HEAD -- $script:RelayloomResourceFiles
    if ($LASTEXITCODE -ne 0) { throw 'Could not restore the stamped Windows resource files.' }
}

function Set-EmbeddedLicenses {
    if (!(Test-Path -LiteralPath 'LICENSE')) { throw 'Missing root LICENSE file.' }
    $embedDir = Join-Path $script:RelayloomRepoRoot 'internal/desktop/embedded_licenses'
    New-Item -ItemType Directory -Path $embedDir -Force | Out-Null
    Copy-Item -LiteralPath (Join-Path $script:RelayloomRepoRoot 'LICENSE') -Destination (Join-Path $embedDir 'LICENSE') -Force
    Write-ThirdPartyLicenses (Join-Path $embedDir 'THIRD_PARTY_LICENSES.md')
}

function Restore-EmbeddedLicenses {
    & git restore --source=HEAD -- $script:RelayloomEmbeddedLicenseFiles
    if ($LASTEXITCODE -ne 0) { throw 'Could not restore the embedded license placeholder files.' }
}

# Compiles the desktop binary. AppLabel is what the tray reports, so a
# development build never shows a release version it does not have.
function Build-RelayloomBinary([string]$OutFile, [string]$AppLabel) {
    go build -mod=readonly -tags production `
        -ldflags "-H windowsgui -X main.appVersion=$AppLabel" `
        -o $OutFile ./cmd/relayloom
}

function Add-LicenseTexts([string]$Label, [string]$Directory) {
    $files = @(Get-ChildItem -LiteralPath $Directory -File |
        Where-Object Name -Match '^(license|copying|notice|patents|copyright|unlicense)([.-]|$)' |
        Sort-Object Name)
    if (!$files.Count) { throw "Missing license text for $Label" }
    $licenses.Add("### $Label")
    foreach ($file in $files) {
        $licenses.Add("#### $($file.Name)")
        $licenses.Add('~~~text')
        $licenses.Add((Get-Content -Raw -LiteralPath $file.FullName).TrimEnd())
        $licenses.Add('~~~')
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
    $wailsVersion = $null
    foreach ($module in $modules) {
        $name, $version, $directory = $module -split '\|', 3
        Add-LicenseTexts "$name $version" $directory
        if ($name -eq 'github.com/wailsapp/wails/v3') {
            $wailsDirectory = $directory
            $wailsVersion = $version
        }
    }

    $lock = Get-Content -Raw -LiteralPath frontend/package-lock.json | ConvertFrom-Json -AsHashtable
    foreach ($key in ($lock.packages.Keys | Sort-Object)) {
        if (!$key -or $lock.packages[$key].dev) { continue }
        $locked = $lock.packages[$key]
        $directory = Join-Path frontend $key
        $package = Get-Content -Raw -LiteralPath (Join-Path $directory 'package.json') | ConvertFrom-Json
        if ($package.version -ne $locked.version) { throw "Run npm ci --prefix frontend to sync $key" }
        $label = "$($package.name) $($locked.version) ($($locked.license))"
        # @wailsio/runtime ships no LICENSE file of its own (npm "files" is
        # dist+types only), so its notice reuses the Wails Go module's LICENSE.
        # Require the same upstream version before reusing its MIT notice.
        if ($package.name -eq '@wailsio/runtime') {
            if ($wailsVersion -cne "v$($package.version)") {
                throw "Update Wails Go and @wailsio/runtime together: Go $wailsVersion, npm $($package.version)."
            }
            if ($package.license -ne 'MIT' -or $locked.license -ne 'MIT') {
                throw "Review the upstream license for $label before reusing the Wails MIT notice."
            }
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

# Writes the distributable layout (binary already in place):
# relayloom.exe, optional single-exe zip, and SHA256SUMS.txt.
# LICENSE and THIRD_PARTY_LICENSES.md are embedded inside relayloom.exe.
function New-PortableLayout(
    [string]$Directory,
    [string]$DisplayVersion,
    [switch]$Zip
) {
    $exePath = Join-Path $Directory 'relayloom.exe'
    if (!(Test-Path -LiteralPath $exePath)) { throw "relayloom.exe missing from $Directory" }
    $sumTargets = @('relayloom.exe')
    if ($Zip) {
        $zipName = "relayloom-v$DisplayVersion-windows-x64.zip"
        $zipPath = Join-Path $Directory $zipName
        Compress-Archive -Path $exePath -DestinationPath $zipPath -Force
        $sumTargets += $zipName
    }
    $sums = foreach ($name in $sumTargets) {
        $hash = Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $Directory $name)
        "$($hash.Hash.ToLowerInvariant())  $name"
    }
    # Written as LF on purpose: the GNU coreutils format is what `sha256sum -c`
    # reads, and a CRLF manifest fails verification outside a Windows shell.
    $manifest = (($sums -join "`n") + "`n")
    [IO.File]::WriteAllText((Join-Path $Directory 'SHA256SUMS.txt'), $manifest, [Text.Encoding]::ASCII)
}

# Publishes into a destination that holds nothing, so a half-written result is
# the only risk and removing what was already placed undoes it. This is also the
# path that survives a destination another process holds open: Windows refuses to
# rename such a directory but accepts files inside it.
function Publish-IntoEmptyDirectory([string]$Stage, [string]$Destination) {
    $placed = [Collections.Generic.List[string]]::new()
    try {
        foreach ($item in Get-ChildItem -LiteralPath $Stage -Force) {
            Move-Item -LiteralPath $item.FullName -Destination $Destination
            $placed.Add((Join-Path $Destination $item.Name))
        }
    } catch {
        foreach ($path in $placed) {
            try { Remove-Item -LiteralPath $path -Recurse -Force -ErrorAction Stop } catch { }
        }
        throw
    }
}

# Fails before anything is replaced when a file in the destination is in use, so
# the error names the file instead of leaving a half-replaced release behind.
function Assert-OwnArtifactsReplaceable([string]$Destination, [string[]]$Names) {
    foreach ($name in $Names) {
        $path = Join-Path $Destination $name
        try {
            [IO.File]::Open($path, 'Open', 'ReadWrite', 'None').Dispose()
        } catch {
            throw "Cannot replace $path because another process is using it. Close Relayloom if it runs from that folder, then retry."
        }
    }
}

# Replaces the previous release inside a directory that cannot be renamed: the
# caller has already checked that every file there is this flow's own output.
# New content goes in before stale artifacts are pruned, so a failure anywhere
# still leaves a complete release rather than one with files missing.
function Publish-ReplacingOwnArtifacts([string]$Stage, [string]$Destination, [string[]]$Prior) {
    Assert-OwnArtifactsReplaceable $Destination $Prior
    $placed = [Collections.Generic.List[string]]::new()
    foreach ($item in Get-ChildItem -LiteralPath $Stage -Force) {
        Copy-Item -LiteralPath $item.FullName -Destination (Join-Path $Destination $item.Name) -Force
        $placed.Add($item.Name)
    }
    foreach ($name in $Prior) {
        if ($name -notin $placed) { Remove-Item -LiteralPath (Join-Path $Destination $name) -Force -Recurse }
    }
}

# Promotes a fully assembled staging directory into place, refusing to replace a
# directory that holds files this flow never wrote. Artifacts this flow produces
# (an older relayloom zip or MSIX from a previous release) are replaced, so
# release/ can host successive releases without manual cleanup.
function Publish-PortableLayout([string]$Stage, [string]$Destination, [string[]]$Payload) {
    $parent = Split-Path -Parent $Destination
    New-Item -ItemType Directory -Path $parent -Force | Out-Null
    if ((Get-Item -LiteralPath $parent -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) {
        throw "The output parent directory cannot be a reparse point: $parent"
    }
    if (Test-Path -LiteralPath $Destination) {
        $old = Get-Item -LiteralPath $Destination -Force
        if (!$old.PSIsContainer -or ($old.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw "The output path exists and is not an ordinary directory: $Destination"
        }
        $existing = @(Get-ChildItem -LiteralPath $old.FullName -Force)
        $unexpected = $existing | Where-Object {
            ($_.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
            $_.PSIsContainer -or
            ($_.Name -notin $Payload -and $_.Name -notmatch '^relayloom.*\.(zip|msix)$')
        }
        if ($unexpected) {
            $names = ($unexpected | ForEach-Object Name) -join ', '
            throw "Unexpected files in $Destination ($names). Existing directory preserved: move them away or choose -OutDir."
        }
        if (!$existing.Count) {
            # Nothing to preserve, so the swap below buys nothing and can fail on
            # a directory an Explorer window or a shell is sitting in.
            Publish-IntoEmptyDirectory $Stage $Destination
            return
        }
        $owned = @($existing | ForEach-Object Name)
    }
    $prior = Join-Path $script:RelayloomBuildRoot ('prior-' + [guid]::NewGuid().ToString('N'))
    if (Test-Path -LiteralPath $Destination) {
        try {
            Move-Item -LiteralPath $Destination -Destination $prior
        } catch {
            # The swap needs the directory itself renameable, which fails while
            # another process sits in it. Everything left in there is this flow's
            # own reproducible output, so replacing the files in place is safe.
            try {
                Publish-ReplacingOwnArtifacts $Stage $Destination $owned
                Write-Warning "Replaced the previous release file by file in $Destination (the directory is held open)."
            } catch {
                throw "Could not replace the previous release in $Destination.$([Environment]::NewLine)$_"
            }
            return
        }
    }
    try {
        Move-Item -LiteralPath $Stage -Destination $Destination
    } catch {
        if (Test-Path -LiteralPath $prior) { Move-Item -LiteralPath $prior -Destination $Destination }
        throw
    }
    # The new release is in place at this point, so a previous release that cannot
    # be removed yet (a running app still holds its image) is not a failed publish.
    try {
        Remove-BuildScratch $prior
    } catch {
        Write-Warning "Published, but the previous release could not be removed yet: $prior. Delete it once whatever holds it is closed."
    }
}

function New-UnsignedMsix([string]$MakeAppx, [string]$Portable, [string]$Output, [string]$WindowsVersion) {
    $stage = Join-Path $script:RelayloomBuildRoot ('msix-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $stage | Out-Null
    try {
        Copy-Item -LiteralPath (Join-Path $Portable 'relayloom.exe') -Destination $stage
        Add-Type -AssemblyName System.Drawing.Common
        $masterIcon = [Drawing.Image]::FromFile((Join-Path $script:RelayloomRepoRoot 'assets/icon.png'))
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
  <Identity Name="Relayloom.Desktop" Publisher="CN=Relayloom" Version="$WindowsVersion" ProcessorArchitecture="x64" />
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

# Resolves makeappx.exe from PATH or the Windows SDK, refusing an unsigned copy.
function Get-MakeAppx {
    $makeAppx = (Get-Command makeappx.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1).Source
    if (!$makeAppx) {
        $sdk = Join-Path ${env:ProgramFiles(x86)} 'Windows Kits/10/bin'
        $makeAppx = (Get-ChildItem -Path "$sdk/*/x64/makeappx.exe" -ErrorAction SilentlyContinue |
            Sort-Object FullName -Descending | Select-Object -First 1).FullName
    }
    if (!$makeAppx) { return $null }
    if ((Get-AuthenticodeSignature -LiteralPath $makeAppx).Status -ne 'Valid') { throw 'MakeAppx signature is not valid.' }
    return $makeAppx
}

# The payload names a portable directory may contain; anything else means the
# destination was not written by this flow and must not be replaced.
function Get-RelayloomPayload([string]$DisplayVersion, [switch]$WithMsix, [switch]$WithZip) {
    $payload = @('relayloom.exe', 'SHA256SUMS.txt')
    if ($WithMsix) { $payload += 'relayloom-windows-x64.msix' }
    if ($WithZip) { $payload += "relayloom-v$DisplayVersion-windows-x64.zip" }
    return $payload
}
