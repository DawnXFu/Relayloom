# G5 批次 B · 主流外部内核安全核验与放行评估

日期：2026-11-29 · 扫描器：`govulncheck@v1.1.4`（数据库 `https://vuln.go.dev`，更新于 `2026-11-24 15:56:00 +0000 UTC`）
依据：[安全与许可基线](../technical-design/dependency-baseline.md) · [决策 0026](../decisions/0026-single-detection-kernel-and-surface-simplification.md) · [G5 验收计划](G5-PLAN.md)

> **合规声明**：所有外部内核二进制及原始扫描日志仅保存在本地忽略目录 `build/g5-kernels/`，**零内核二进制进入 Git 仓库或 Relayloom 候选包**。生产默认内核放行列表保持为空，须由用户在签核后自行取得并配置。

---

## 1. 主流内核固定版本与摘要清单（Windows x64 官方最新正式版）

| 内核 | G5 验收角色 | 官方发行版与构建环境 | 二进制文件与体积 | SHA-256（小写） | 上游许可 | `govulncheck` 符号级命中 | 放行状态 |
|---|---|---|---|---|---|---|---|
| **sing-box** | 唯一主动检测内核 + sing-box 完整目标客户端 | `v1.14.6`（2026-11-28，`go1.26.11 windows/amd64`） | `sing-box.exe`（82,407,936 B） | `fc8ccbf26ea9d351ec3d7484e6420427513aca2b3d9520b5d68f23efa2f7d419` | GPL-3.0-or-later | 24 项（9 个模块） | **已放行（G5 受控）** |
| **Mihomo** | Mihomo 完整目标客户端（不作为 Relayloom 检测内核） | `v1.19.34`（2026-11-11，`go1.26.11`，`with_gvisor`） | `mihomo-windows-amd64-compatible.exe`（61,192,704 B） | `5a0231811a80b27477ebdee15684b41946d01afbd2114534e9a4b256125ca147` | GPL-3.0 | 47 项（8 个模块） | **已放行（G5 受控）** |
| **Xray-core** | 主流纯节点客户端内核（URI/Base64 对照验证） | `v26.11.9`（2026-11-09，`go1.27.3 windows/amd64`） | `xray.exe`（34,864,640 B） | `1ca7a2cf61ba2c5d20b21a80d405b57933939751081cb289f07bd8ddf7cc3185` | MPL-2.0 | 4 项（3 个模块 + stdlib） | **已放行（G5 受控）** |

原始扫描日志位置（本地忽略目录）：
- `build/g5-kernels/sing-box-v1.14.6-vuln.txt`
- `build/g5-kernels/mihomo-v1.19.34-vuln.txt`
- `build/g5-kernels/xray-v26.11.9-vuln.txt`

---

## 2. 暴露面与可达性裁决分析

### 2.1 sing-box `v1.14.6`（检测内核 + sing-box 目标客户端）

对照 `internal/adapters/probe/runner_windows.go`（`probeConfig`）及 `internal/adapters/targetsingbox/compile.go`：
- **检测模式下 Relayloom 实际生成的最小配置**：仅包含 1 个带一次性随机凭据的本地 `127.0.0.1` `mixed` 入站、1 个目标出站（Shadowsocks / VLESS TLS/Reality / Trojan / Hysteria2）、1 条 `final` 路由，日志关闭，**无远程规则集、无管理 API、无 SSH/DHCP/DNS 入站**；进程运行在 ACL 私有临时目录与 Windows Job Object（活动进程上限 1、10s 连接超时、30s 任务超时、串行执行）内。
- **24 项命中按可达性归类**：
  1. **在 Relayloom 路径中不可达（19 项）**：
     - 管理 API / HTTP 服务端 / xDS：`go-chi/chi/v5`（3 项：GO-2026-5774/5775/5777）、`x/net/http2` 服务端（3 项：GO-2026-6617/6612/6603）、`grpc` 服务端与 xDS RBAC（4 项：GO-2026-6443/6441/6061/4762）。
     - 未启用协议/辅助模块：`x/crypto/ssh`（2 项：GO-2026-6355/6354）、`insomniacslk/dhcp`（1 项：GO-2026-6237）、`x/mod/sumdb`（2 项：GO-2026-6180/6179）、`x/crypto/openpgp`（1 项：GO-2026-5932）、`go-jose`（1 项：GO-2026-4945）、`x/net/html`（2 项：GO-2026-6866/6860）。
  2. **客户端/出站潜在可达（5 项，需受控边界）**：
     - `google.golang.org/grpc@v1.79.1`：`GO-2026-6348`（HTTP/2 DATA 分片堆内存耗尽，修复于 `v1.83.1`）——仅当连接恶意 VLESS+gRPC 对端时可能触发。检测模式由 10s/30s 超时与 Job Object 进程回收限制影响范围；客户端模式仅连用户信任节点。
     - `golang.org/x/net@v0.58.0`：`GO-2026-6611`、`GO-2026-6610`（HTTP/2 客户端帧/窗口处理，修复于 `v0.60.0`）——仅在 HTTP/2 出站、DoH 或远程规则拉取时可达。
     - `brotli@v1.1.0`（`GO-2026-6888`，修复 `v1.2.7`）与 `klauspost/compress@v1.19.1`（`GO-2026-6865`，修复 `v1.20.2`）——检测模式不拉取远程规则故不可达；完整目标客户端仅在拉取恶意压缩的远程 rule-set 时可达，须限定可信规则源 URL。
- **评估建议**：`v1.14.6` 已是当前上游最新正式版。建议在 **受控 G5 验收范围**（用户信任的节点与规则 URL、ACL 临时目录 + Job Object 隔离）内**有条件放行**，同时持续跟踪上游升级 `grpc >= v1.83.1`、`x/net >= v0.62.0`、`brotli >= v1.2.7`、`klauspost/compress >= v1.20.2` 的后续版本。

### 2.2 Mihomo `v1.19.34`（仅作为 Mihomo 完整目标客户端）

依据 [0026](../decisions/0026-single-detection-kernel-and-surface-simplification.md)，Relayloom 宿主**不再调用或管理 Mihomo 内核**；Mihomo 仅在 G5 中作为用户侧目标客户端验收生成的 YAML。
- **47 项命中按可达性归类**：
  1. **在 Relayloom 生成 YAML 中不可达（约 36 项）**：`x/crypto/ssh` 及 `ssh/agent`（15+ 项）、`x/net/html`（8+ 项）、`x/text/secure/precis`（1 项）、`x/sys/windows` `NewNTUnicodeString`、`x/net/http2` 服务端项及未启用的外部管理面。
  2. **客户端出站/远程 provider 潜在可达（关键关注项）**：
     - `github.com/gobwas/ws@v1.4.0`：`GO-2026-6940`（对端声明帧长导致无界内存分配，修复于 `v1.5.0`）——在 VLESS+WebSocket 出站连接不可信对端时可达。
     - `golang.org/x/net@v0.35.0`（含 HTTP/2 客户端 `GO-2026-6611/6610/4918` 及代理绕过 `GO-2025-3503`）。
     - `brotli@v1.1.1`（`GO-2026-6888`）与 `klauspost/compress@v1.17.9`（`GO-2026-6865`）——在拉取远程 `rule-providers` 时可达。
- **评估建议**：`v1.19.34` 是当前上游最新正式版。建议**仅限 G5 客户端导入与受控流量验收**（使用用户信任节点与规则源，不暴露管理端口），并在支持矩阵中记录上游依赖版本滞后风险。

### 2.3 Xray-core `v26.11.9`（主流纯节点客户端参考内核）

- **4 项命中**：
  - `GO-2026-6859`（`net/http@go1.27.3` HTTP/1 服务端竞态，客户端不可达）、`GO-2026-5932`（`openpgp`，未启用）。
  - `GO-2026-6865`（`klauspost/compress@v1.20.1`）与 `GO-2026-6278`（`gorilla/websocket@v1.5.3` WebSocket 掩码弱 PRNG）。
- **评估建议**：漏洞面最小（仅 4 项且无高危远程 OOM/RCE），许可为 MPL-2.0，适合作为 G5 纯节点 URI/Base64 目标的参考运行客户端（或配合 v2rayN 验收）。

---

## 3. Relayloom 设置页可直接填入的 sing-box 放行参数（签核后生效）

依据 `internal/infrastructure/kernel/validator.go` 的精确匹配规则（`parseVersion` 去除 `v` 前缀，SHA-256 为小写 64 位十六进制）：

- **版本号（Version）**：`1.14.6`
- **SHA-256**：`fc8ccbf26ea9d351ec3d7484e6420427513aca2b3d9520b5d68f23efa2f7d419`
- **本机验证副本路径（仅本地测试用）**：`build/g5-kernels/sing-box-v1.14.6/sing-box-1.14.6-windows-amd64/sing-box.exe`

---

## 4. 用户签核裁决（2026-11-29 已批准）

用户于 2026-11-29 正式确认批准以下三个版本在 **G5 受控验收边界（仅可信测试节点与规则源、零捆绑分发）** 内放行：

- [x] 批准 **sing-box `v1.14.6`**（SHA-256 `fc8ccbf26ea9d351ec3d7484e6420427513aca2b3d9520b5d68f23efa2f7d419`）在 G5 受控范围内放行，用于主动检测与 sing-box 完整目标客户端验收。
- [x] 批准 **Mihomo `v1.19.34`**（SHA-256 `5a0231811a80b27477ebdee15684b41946d01afbd2114534e9a4b256125ca147`）在 G5 受控范围内放行，用于 Mihomo 完整目标客户端验收。
- [x] 批准 **Xray-core `v26.11.9`**（SHA-256 `1ca7a2cf61ba2c5d20b21a80d405b57933939751081cb289f07bd8ddf7cc3185`）作为 G5 纯节点目标参考客户端内核。

---

## 5. 已放行真实内核配置校验与握手实测（2026-11-29）

使用 Relayloom 真实编译器（`targetsingbox`、`targetmihomo`、`targeturi`，基线 `daf20be`）生成覆盖全部 7 类 MVP 节点形态（Shadowsocks、VLESS TLS/WS/gRPC/Reality、Trojan、Hysteria2）、3 类代理组（fixed/select/urltest）、5 类分流匹配（domain/suffix/keyword/IPv4 CIDR/IPv6 CIDR + 显式 `REJECT` 兜底）及含/不含 DNS 策略的产物，直接交由已放行的真实内核二进制校验：

| 验证项 | 真实内核与命令 | 结果 | 关联 AC |
|---|---|---|---|
| URI/Base64 编译 | `targeturi.Compile`（7 节点） | **PASS**（1,324 bytes） | M-AC-07/22 |
| sing-box 无 DNS 配置校验 | `sing-box.exe check -c singbox-nodns.json`（`v1.14.6`） | **PASS**（4,273 bytes，退出 0） | M-AC-03/05/15/23 |
| Mihomo 无 DNS 配置校验 | `mihomo-windows-amd64-compatible.exe -t -f mihomo-nodns.yaml`（`v1.19.34`） | **PASS**（2,805 bytes，`test is successful`，12ms） | M-AC-03/05/15/23 |
| sing-box 含 DNS 策略校验（代理 DoH + UDP 引导） | `sing-box.exe check -c singbox-withdns.json`（`v1.14.6`） | **PASS**（4,963 bytes，退出 0） | M-AC-15/23 |
| Mihomo 不兼容域名引导拦截 | `targetmihomo.Compile`（代理域名 DoH + 显式引导） | **PASS**（准确返回 `TARGET_DNS_BOOTSTRAP_INCOMPATIBLE`，未静默降级） | M-AC-23 |
| Mihomo 含兼容 DNS 策略校验（IP DoH + UDP 直连规则） | `mihomo-windows-amd64-compatible.exe -t -f mihomo-withdns.yaml`（`v1.19.34`） | **PASS**（3,212 bytes，`test is successful`，11ms） | M-AC-15/23 |
| Relayloom 真实检测内核放行握手 | `kernel.Validator.WithApprovedBinary` + 真实 `sing-box.exe`（`1.14.6` / `fc8ccbf2...f7d419`） | **PASS**（ACL 私有暂存目录拷贝、SHA-256 校验、`version` 握手与清理全部通过） | M-AC-18/19/24 |

> 说明：本节为真实内核静态配置校验与握手证据，尚不含真实外网 TCP/UDP/DNS 流量；真实流量与 GUI 覆写记录归批次 C/D。
