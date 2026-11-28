param([Parameter(Mandatory)][string] $Python)

$ErrorActionPreference = 'Stop'
$pythonPath = (Resolve-Path -LiteralPath $Python).Path
$work = Join-Path $env:TEMP ('relayloom-g3-backup-' + [guid]::NewGuid())
New-Item -ItemType Directory $work | Out-Null
$payload = [Text.Encoding]::UTF8.GetBytes('synthetic-state-and-artifact')
$context = [Text.Encoding]::UTF8.GetBytes('relayloom-g3-fixture:v1')
$key = [Security.Cryptography.RandomNumberGenerator]::GetBytes(32)
$nonce = [Security.Cryptography.RandomNumberGenerator]::GetBytes(12)
$cipher = [byte[]]::new($payload.Length)
$tag = [byte[]]::new(16)
$aes = [Security.Cryptography.AesGcm]::new($key, 16)
try { $aes.Encrypt($nonce, $payload, $cipher, $tag, $context) } finally { $aes.Dispose() }
$scope = [Security.Cryptography.DataProtectionScope]::CurrentUser
$wrapped = [Security.Cryptography.ProtectedData]::Protect($key, $context, $scope)
[Array]::Clear($key)
[IO.File]::WriteAllBytes((Join-Path $work 'sealed.key'), $wrapped)
$encoded = [Convert]::ToBase64String([byte[]] ($nonce + $tag + $cipher))
$create = @'
import base64, pathlib, sqlite3, sys
root = pathlib.Path(sys.argv[1])
with sqlite3.connect(root / 'workspace.db') as db:
    db.execute('pragma journal_mode=wal')
    db.execute('create table artifact (revision integer, ciphertext blob)')
    db.execute('insert into artifact values (7, ?)', (base64.b64decode(sys.argv[2]),))
    db.execute('pragma user_version=1')
    db.commit()
    db.execute('vacuum into ?', (str(root / 'snapshot.db'),))
'@
& $pythonPath -c $create $work $encoded
if ($LASTEXITCODE) { throw 'Snapshot creation failed' }

$names = 'snapshot.db', 'sealed.key'
$manifest = [ordered]@{ version = 1; files = [ordered]@{} }
foreach ($name in $names) {
    $manifest.files[$name] = (Get-FileHash -LiteralPath (Join-Path $work $name)).Hash
}
$manifestPath = Join-Path $work 'manifest.json'
$manifest | ConvertTo-Json -Depth 3 | Set-Content -LiteralPath $manifestPath
$bundle = Join-Path $work 'backup.zip'
Compress-Archive -LiteralPath ($names + 'manifest.json' | ForEach-Object { Join-Path $work $_ }) -DestinationPath $bundle
$restore = Join-Path $work 'restore'
Expand-Archive -LiteralPath $bundle -DestinationPath $restore

function Read-BackupManifest($directory) {
    $manifest = Get-Content -LiteralPath (Join-Path $directory 'manifest.json') -Raw | ConvertFrom-Json
    if ($manifest.version -ne 1) { throw 'unsupported version' }
    foreach ($name in $names) {
        $actual = (Get-FileHash -LiteralPath (Join-Path $directory $name)).Hash
        if ($actual -ne $manifest.files.$name) { throw 'checksum mismatch' }
    }
}
Read-BackupManifest $restore
$read = @'
import base64, pathlib, sqlite3, sys
path = pathlib.Path(sys.argv[1]).resolve().as_uri()
with sqlite3.connect(path + '?mode=ro', uri=True) as db:
    assert db.execute('pragma user_version').fetchone() == (1,)
    assert db.execute('pragma integrity_check').fetchone() == ('ok',)
    revision, payload = db.execute('select revision, ciphertext from artifact').fetchone()
    assert revision == 7
    print(base64.b64encode(payload).decode())
'@
$value = & $pythonPath -c $read (Join-Path $restore 'snapshot.db')
if ($LASTEXITCODE) { throw 'Snapshot read failed' }
$blob = [Convert]::FromBase64String($value)
$key = [Security.Cryptography.ProtectedData]::Unprotect([IO.File]::ReadAllBytes((Join-Path $restore 'sealed.key')), $context, $scope)
$restored = [byte[]]::new($blob.Length - 28)
$aes = [Security.Cryptography.AesGcm]::new($key, 16)
try {
    $aes.Decrypt([byte[]]$blob[0..11], [byte[]]$blob[28..($blob.Length-1)], [byte[]]$blob[12..27], $restored, $context)
} finally {
    $aes.Dispose()
    [Array]::Clear($key)
}
if (-not [Linq.Enumerable]::SequenceEqual[byte]($restored, $payload)) { throw 'Incorrect restoration' }
'Integrated snapshot, wrapped key, ciphertext and digest recovery PASS'

$restoredKeyPath = Join-Path $restore 'sealed.key'
$damaged = [IO.File]::ReadAllBytes($restoredKeyPath)
$damaged[0] = $damaged[0] -bxor 1
[IO.File]::WriteAllBytes($restoredKeyPath, $damaged)
try {
    Read-BackupManifest $restore
    throw 'Damaged sealed key accepted'
} catch {
    if ($_.Exception.Message -ne 'checksum mismatch') { throw }
    'Damaged backup rejected before DPAPI or workspace activation PASS'
}
