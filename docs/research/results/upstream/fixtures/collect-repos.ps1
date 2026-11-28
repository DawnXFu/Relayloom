$ErrorActionPreference='Continue'
Set-Location -LiteralPath $PSScriptRoot
$repos=@('v2board/v2board','cedar2025/Xboard','Anankke/SSPanel-UIM','alireza0/s-ui','MHSanaei/3x-ui','Gozargah/Marzban','hiddify/Hiddify-Manager','sub-store-org/Sub-Store','tindy2013/subconverter')
$rows=foreach($repo in $repos){
 try {
 $m=Invoke-RestMethod -Uri "https://api.github.com/repos/$repo" -Headers @{'User-Agent'='Relayloom-research';Accept='application/vnd.github+json'} -TimeoutSec 15
 $c=Invoke-RestMethod -Uri "https://api.github.com/repos/$repo/commits/$($m.default_branch)" -Headers @{'User-Agent'='Relayloom-research'} -TimeoutSec 15
 [pscustomobject]@{repo=$repo;branch=$m.default_branch;sha=$c.sha;commitDate=$c.commit.committer.date;archived=$m.archived;stars=$m.stargazers_count;forks=$m.forks_count;pushed=$m.pushed_at;fork=$m.fork;parent=$m.parent.full_name;collected=(Get-Date).ToUniversalTime().ToString('o')}
 } catch { [pscustomobject]@{repo=$repo;error=$_.Exception.Message;collected=(Get-Date).ToUniversalTime().ToString('o')} }
}
$rows | ConvertTo-Json -Depth 5 | Set-Content -Encoding utf8 'repo-snapshot.json'
$rows | Format-Table repo,branch,sha,archived,stars,forks,error -AutoSize
