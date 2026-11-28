param([Parameter(Mandatory)][string] $Exe)

$ErrorActionPreference = 'Stop'
$exePath = (Resolve-Path -LiteralPath $Exe).Path
$directory = Join-Path $env:TEMP ('relayloom-wails-smoke-' + [guid]::NewGuid())
New-Item -Type Directory $directory | Out-Null
$env:WEBVIEW2_USER_DATA_FOLDER = Join-Path $directory 'profile'
$log = Join-Path $directory 'runtime.log'
$clock = [Diagnostics.Stopwatch]::StartNew()
$primary = Start-Process -FilePath $exePath -WorkingDirectory $directory `
    -RedirectStandardError $log -RedirectStandardOutput (Join-Path $directory 'stdout.log') -PassThru
try {
    while ($clock.Elapsed.TotalSeconds -lt 12 -and -not $primary.HasExited) {
        if (Select-String -LiteralPath $log -Pattern 'binding-event-error-pass' -Quiet) { break }
        Start-Sleep -Milliseconds 100
    }
    $primary.Refresh()
    if ($primary.HasExited -or $primary.MainWindowHandle -eq 0 -or
        -not (Select-String -LiteralPath $log -Pattern 'binding-event-error-pass' -Quiet)) {
        Get-Content -LiteralPath $log
        throw 'WebView2 binding smoke failed'
    }
    "ready_ms=$($clock.ElapsedMilliseconds) host_working_set_bytes=$($primary.WorkingSet64)"
    $secondary = Start-Process -FilePath $exePath -WorkingDirectory $directory -WindowStyle Hidden -PassThru
    try {
        if (-not $secondary.WaitForExit(5000)) { throw 'Secondary continued running' }
        Start-Sleep -Milliseconds 250
        if (-not (Select-String -LiteralPath $log -Pattern 'second-instance-received' -Quiet)) {
            throw 'Primary did not receive secondary-instance notification'
        }
    } finally {
        if (-not $secondary.HasExited) { $secondary.Kill() }
    }
    if (-not $primary.CloseMainWindow()) { throw 'Could not send window close' }
    Start-Sleep -Milliseconds 250
    if ($primary.HasExited -or -not (Select-String -LiteralPath $log -Pattern 'window-hidden' -Quiet)) {
        throw 'Window close did not leave the process running'
    }
    Get-Content -LiteralPath $log | Select-String `
        'Build Info|Platform Info|Environment created|invalid synthetic revision|binding-event-error-pass|second-instance-received|window-hidden'
} finally {
    if (-not $primary.HasExited) {
        $primary.Kill()
        $primary.WaitForExit(5000) | Out-Null
    }
}
