# G3 可复现实验证据

Windows 11 x64，2026-11-28，仓库基线 `0987e87`。本目录含实验源码及脱敏输出。

- T01 使用 [Wails 实验](t01-wails/README.md) 的独立 Go 与 npm 锁。[运行](t01-wails/smoke-fixed.txt) · [Go 最终扫描](t01-wails/go-vuln-fixed.txt) · [npm 最终扫描](t01-wails/npm-audit-fixed.txt)。
- T02/T03 分别在 `t02-sqlite`、`t03-publication` 运行 `$env:GOTOOLCHAIN='go1.27.4'` 和 `go test -v -count=1 -timeout=45s ./...`。[SQLite](t02-sqlite/result-durability.txt) · [交付](t03-publication/result-restart.txt)。
- C-03 用 Python 3.14.7 运行 `python identity_fixture.py`。平台实验运行 `python job-object-fixture.py`、`pwsh -NoProfile -File dpapi-fixture.ps1` 和 `pwsh -NoProfile -File backup-fixture.ps1 -Python <python.exe>`。备份实验使用 Python SQLite 和同一 Windows 用户，校验快照、封装密钥及密文一同恢复，损坏后提前拒绝。[平台日志](platform-result.txt)
- T05 旧工程命令及差距见 [审计](legacy-audit.md)。

## 内核实测

官方下载包和 SHA-256 如下。本仓库只归档脚本与日志。

| 压缩包 | SHA-256 |
|---|---|
| `mihomo-windows-amd64-v1-v1.19.34.zip` | `703e325bfeee582f874b06d054eaae55ab7c194645d1835411685aafa85da5ea` |
| `sing-box-1.14.4-windows-amd64.zip` | `99185d75d314a07dbba4a130c8ad986cbeb629a07927975636b341ca61f991df` |
| `sing-box-1.14.6-windows-amd64.zip` | `c298c9c295d320ac838aa284a36121cd6f1450feb6768b56fa4ed59f0d24517b` |

核对压缩包后，从 `kernel-loopback` 启动以下命令。脚本生成合成配置并使用独立随机回环端口和临时目录，HTTP 规则、TCP/UDP 回显和 DNS 解析器均由样例提供。同一目标启用代理时返回合成回复，代理停机后使用仍在线的目标验证无直连回退。二进制扫描使用 Go 官方默认漏洞数据库和 `govulncheck v1.1.4`。

```powershell
python -B probe.py --mihomo $mihomoExe --sing-box $singBoxExe
python -B probe.py --mihomo $mihomoExe --sing-box $singBoxExe --remote-rules
python -B dns_probe.py --mihomo $mihomoExe --sing-box $singBoxExe
govulncheck -mode=binary $mihomoExe
govulncheck -mode=binary $singBoxExe
```

[TCP/UDP](kernel-loopback/tcp-udp-result.txt) · [规则更新和缓存](kernel-loopback/remote-rules-result.txt) · [DNS](kernel-loopback/dns-result.txt) · [Mihomo 扫描](kernel-loopback/mihomo-vuln.txt) · [sing-box v1.14.4 扫描](kernel-loopback/sing-box-vuln.txt) · [sing-box v1.14.6 扫描](kernel-loopback/sing-box-1.14.6-vuln.txt)。
