$ErrorActionPreference = 'Stop'
$scope = [System.Security.Cryptography.DataProtectionScope]::CurrentUser
$key = [System.Security.Cryptography.RandomNumberGenerator]::GetBytes(32)
$context = [System.Text.Encoding]::UTF8.GetBytes('relayloom-g3-synthetic-workspace')
$payload = [System.Text.Encoding]::UTF8.GetBytes('synthetic-artifact')
$nonce = [System.Security.Cryptography.RandomNumberGenerator]::GetBytes(12)
$cipher = [byte[]]::new($payload.Length)
$tag = [byte[]]::new(16)
$aes = [System.Security.Cryptography.AesGcm]::new($key, 16)
try {
    $aes.Encrypt($nonce, $payload, $cipher, $tag, $context)
} finally {
    $aes.Dispose()
}
$wrapped = [System.Security.Cryptography.ProtectedData]::Protect($key, $context, $scope)
$recovered = [System.Security.Cryptography.ProtectedData]::Unprotect($wrapped, $context, $scope)
if (-not [System.Linq.Enumerable]::SequenceEqual[byte]($key, $recovered)) {
    throw 'DPAPI key round trip failed'
}
$restored = [byte[]]::new($payload.Length)
$aes = [System.Security.Cryptography.AesGcm]::new($recovered, 16)
try {
    $aes.Decrypt($nonce, $cipher, $tag, $restored, $context)
    if (-not [System.Linq.Enumerable]::SequenceEqual[byte]($payload, $restored)) {
        throw 'AEAD artifact round trip failed'
    }
    $cipher[0] = $cipher[0] -bxor 1
    try {
        $aes.Decrypt($nonce, $cipher, $tag, $restored, $context)
        throw 'Tampered artifact accepted'
    } catch [System.Security.Cryptography.AuthenticationTagMismatchException] {
        'AEAD tamper rejection PASS'
    }
} finally {
    $aes.Dispose()
    [Array]::Clear($key)
    [Array]::Clear($recovered)
}
'Windows DPAPI CurrentUser + AES-256-GCM synthetic artifact recovery PASS'
