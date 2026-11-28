# G3 实验依赖基线

2026-11-28 · Windows x64。各版本绑定对应实验和扫描日期。正式发行依赖待 C-06/C-07 审核。

| 依赖 | 实验版本 | 许可来源及放行状态 |
|---|---|---|
| Go | 1.27.4，1.27.1/1.27.3 仅早期证据 | `GOROOT/LICENSE`。实验 Wails 二进制用 1.27.3 命中 GO-2026-6859，1.27.4 重编后 govulncheck v1.1.4 退出 0。 |
| Wails、WebView2 | Wails 与 `@wailsio/runtime` 3.0.0、WebView2 158.0.4370.45 | Wails MIT；WebView2 使用现有系统运行时，安装分发条款、引导及干净系统待验。 |
| Windows 打包 | MakeAppx 10.0.26100.9457 | Microsoft Windows SDK NuGet，验证 Authenticode。工具只用于构建独立样例，签名安装与 MSIX 发布许可待验。 |
| Node、React 与编译工具 | Node 24.21.0；React/ReactDOM 19.2.7；TypeScript 5.9.3；Vite 7.3.8；esbuild 0.28.1 | React/Vite/esbuild MIT、TypeScript Apache-2.0。Vite 7.3.2/esbuild 0.27.7 命中 1 高、1 低，修订锁定后 npm audit 返回 0 项。传递依赖实际分发清单待定。 |
| SQLite 驱动 | modernc.org/sqlite 1.63.0 | 驱动仓库包内 `LICENSE` 为 BSD-3-Clause 条款；附带 SQLite 与传递依赖单独纳入许可清单。 |
| Mihomo | v1.19.34 官方 Windows x64 v1 包 | 上游 GPL-3.0，分发义务待核对。`govulncheck -mode=binary` 报 47 项符号级命中，当前版本仅作为回环证据。 |
| sing-box | v1.14.4、v1.14.6 官方 Windows x64 | 包附 GPL-3.0-or-later，分发义务待核对。v1.14.4 报 27 项、官网稳定版 v1.14.6 报 24 项符号级命中。 |

## 内核安全裁决

依据 Windows 二进制原始扫描，优先处理可由对端触发的资源耗尽、崩溃及安全检查绕过。符号级扫描缺少从产品配置出发的调用路径与完整严重度数据，以下为暴露面裁决。I12/I13/I16 负责对固定候选版本补齐严重度、启用路径、处置及复扫证据。 [Mihomo 扫描](evidence/g3-spikes/kernel-loopback/mihomo-vuln.txt) · [sing-box 扫描](evidence/g3-spikes/kernel-loopback/sing-box-1.14.6-vuln.txt)

| 暴露面 | 优先处置 |
|---|---|
| HTTP/2、gRPC、WebSocket | 两内核的 HTTP/2 客户端和服务端问题按方向归并。sing-box gRPC 的授权绕过、崩溃和内存耗尽归为同一传输面，启用前优先核验 `grpc` v1.83.1 或修复构建。Mihomo 的对端 WebSocket 内存分配问题 GO-2026-6940 需优先处理，补丁基线 `gobwas/ws` v1.5.0。禁用对应入站只能控制服务端路径，出站须独立审查。HTTP/2 优先核验 `x/net` v0.62.0 或相应上游补丁。 |
| Brotli、压缩、HTML、文本、DNS | 两内核共用的 Brotli 和压缩问题按依赖归并，先核对 provider、HTTP 响应及规则加载的解码路径。可达时优先使用 Brotli v1.2.7、`klauspost/compress` v1.20.2 或对应补丁，同时限制响应、解压和内存。HTML 渲染及 DNS 记录解析按实际入口核对，保持不可信原文脱敏及纯文本展示。 |
| SSH、DHCP、管理面、签名及平台辅助功能 | SSH 认证、agent 与通道缺陷合并审查，默认关闭 SSH、agent、DHCP 和管理 API。sing-box Chi 转发头认证问题随管理面禁用处置。OpenPGP、JOSE、sumdb、Windows 字符串转换及出站地址绕过核对显式调用和输入边界，生产启用前为可达重大项补丁或提供隔离证据。 |

**开发准入约束**。扫描所列版本仅用于受控环境中的合成回环试验。使用固定来源和摘要、非提权进程、合成凭据及 Relayloom 生成的最小配置。启动前须确认试验环境强制限制外网访问，提供进程资源上限及回收约束。环境不具备这些条件时，相关工作包先跑配置生成、进程替身及持久化测试。Job Object 回收证据仅覆盖进程生命周期，网络限制独立验证。I01～I11、I14/I15 可使用合成产物推进其可独立验证的路径，任务交付依赖仍按 G3-06 执行。

**启用条件**。I12/I13/I16 在处理真实数据或对端前，按二进制摘要、平台、协议和配置记录放行范围。对严重、高危或实际可达重大项优先更换已修复上游构建并复扫，或限定不可达配置并提供调用路径、边界测试及隔离证据。拒绝未放行的用法并诊断，避免静默降级。I16 验证临时目录 ACL、进程树回收、网络边界和超时资源限制。I18 汇总剩余风险及许可。当前没有可供产品启用的已放行内核版本。

## 许可与分发路径

- 本机开发及自测直接从上游取得内核，在独立进程使用其配置和命令行。实验目录保存源码、命令和结果，内核二进制由测试环境另行取得。向第三方交付测试包与正式分发均须核对实际交付物。
- 首选发行路径由用户从官方发布渠道独立取得并选取经验证版本。Relayloom 通过稳定 CLI 和配置文件调用，校验实际版本及摘要，安装包和镜像仅包含 Relayloom 及其已审核依赖。I16 实现缺失或版本不符的诊断，I18 固定测试环境和获取说明，G5 验证安装与检测流程。
- 如选择随包分发或镜像内核，I18 核对交付物的逐项许可与独立程序边界，并按 GPLv3 §4–6 保留版权、许可和通知，按适用方式提供精确对应源码、构建及安装所需材料。补丁构建亦纳入对应源码与变更通知。G6 检查最终包、下载渠道与源码可用性。预置规则逐项核对授权。

正式依赖由 I01/I18 固定和复扫，安装及运行证据归 G5。实验前端 lock 仅覆盖样例，Ant Design、React Router、TanStack Query、dnd-kit 尚待纳入正式清单。 [GNU GPLv3](https://www.gnu.org/licenses/gpl-3.0.html) · [GNU GPL FAQ](https://www.gnu.org/licenses/gpl-faq.html)

[官方 Mihomo 发布](https://github.com/MetaCubeX/mihomo/releases/tag/v1.19.34) · [官方 sing-box 发布](https://github.com/SagerNet/sing-box/releases/tag/v1.14.6) · [实验和扫描日志](evidence/g3-spikes/README.md)
