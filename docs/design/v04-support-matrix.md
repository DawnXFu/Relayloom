# V04 · Windows 固定版本支持矩阵与客户端回填

2026-11-25 · 评审稿。决策 0008 已确定优先验证 Windows 工作台、Clash Verge Rev、Hiddify，上游 sing-box 单列。下表供审批首发声明，版本范围限于逐行取证的构建。其他系统与版本待相应证据。关联 C-01/02/04/06/07、M-AC-01～05/07/09/13～15。 [决策 0008](../../decisions/0008-mvp-review.md) · [MVP 验收与门禁](../../product/MVP.md#5-验收矩阵) · [V04 评审输入](v04-review-input.md)

## 固定版本与证据

实验环境为 Windows 11 x64 `10.0.26200`。本轮复算下列三份本机内核 EXE 的 SHA-256，均与原实验一致。GUI 版本取自原记录，待用户在客户端内回填实际版本。正式发布还需绑定工作台候选构建及安装、启动、导入和运行证据（A01、M-AC-14/15）。 [版本、摘要与复跑入口](../../research/compat-20261125/v01-v02-execution.md#复跑) · [上游来源与官方包摘要](../../research/compat-20261125/upstream-sources.md)

| 样本 | 已有证据 | 签核前缺项 |
| --- | --- | --- |
| Clash Verge Rev `2.5.10` / Mihomo Meta `v1.19.33` · YAML | 随附内核独立运行验证协议参考配置、规则、组选、UDP、DNS 与缓存。现行 API 下载的合成工作台 YAML 通过 `-t`。 | VLESS 静态节点字段的逐样本 `-t` 与运行、Hysteria 2 静态映射的范围决策。GUI 导入、同址刷新、独立规则更新、重启及设置覆盖待用户实测。 |
| 上游 sing-box `v1.14.2` / `af6e64c3` · JSON | 官方包，独立内核回环运行。VLESS 五种组合、Hysteria 2 基础适配器配置通过 `check`。现行 API 下载的域名 DoH 配置有固定版失败证据。 | I05 用实际产物验证域名 DoH 引导、规则下载与启动运行。上游内核作为独立目标取证。 |
| Hiddify `5.9.15+50915` / Hiddify Core `5.9.15`（`4e5a9a3`，hiddify-sing-box `1.15.0-alpha.13`）· JSON | 随附派生内核的合成回环、规则、DNS、监听与缓存证据。 | 工作台原样 JSON 加载及运行，GUI 识别完整配置、同址刷新、规则命中、重启及覆盖待实测。签核仅适用于此分支和构建。 |

[协议、组选与路由](../../research/compat-20261125/v01-v02-execution.md#v02--c-02--c-04--m-ac-0304050715) · [工作台产物检查](../../research/compat-20261125/c02-rule-formats.md#工作台下载产物与固定版检查) · [远程规则与重启运行证据](../../research/compat-20261125/remote-rule-results.md)

## C-01 · 来源、协议和字段

| 入口 / 容器 | 建议纳入的测试边界 | 现有实证与缺口 |
| --- | --- | --- |
| HTTPS URL → Clash 兼容 YAML 的 `proxies` | VLESS 双目标候选，Hysteria 2 按下表逐目标审批。 | 回环 HTTPS 来源 API 成功刷新；损坏响应保留前一预览和成功时间。AnyTLS 出现在样本中但底层解析不支持。I02 继续验证定时刷新、换址失败保持来源 ID、界面分别提示被忽略的组/规则/DNS/入站与不支持节点。 |
| 本地配置文件 → Clash 兼容 YAML | 同一份协议字段清单，按真实文件入口取证。 | 磁盘取样后底层解析通过。产品文件入口待 I02。原生 sing-box `outbounds` JSON 来源样本报 `SUBSCRIPTION_PARSE`，建议本批留在未支持项。 |
| 直接链接 → URI，订阅内容 → URI 列表或单层标准 Base64 | VLESS 链接与被测参数优先。Hysteria 2 底层覆盖 `hy2://`、`hysteria2://` 及单层标准 Base64 样例。 | 现行直接节点来源 API 仅支持 VLESS。Hysteria 2 的直接产品入口、编码和混合列表边界待 I02；多层封装与推广到未测协议需新增证据。 |

| 协议 / 字段范围 | Mihomo `v1.19.33` | 上游 sing-box `v1.14.2` | Hiddify 固定分支 |
| --- | --- | --- | --- |
| VLESS · UUID、端点、TLS/SNI/ALPN/指纹/证书校验与 WS path/Host | URI/YAML 样例与节点字段比对通过；待固定版逐组合检查。 | 已有字段对照；TLS/TCP+Vision、TLS/WS、TLS/gRPC、REALITY/TCP+Vision、REALITY/gRPC 通过静态 `check`。REALITY/WS、ECH 样例被拒绝。 | 待对声明组合验证工作台产物与 GUI 实际出口。 |
| Hysteria 2 · 端点、密码、SNI/ALPN/证书校验、Salamander、上下行带宽 | 手写配置回环 TCP/UDP 成功，工作台静态映射缺失。 | URI/YAML 样例的基础字段与 JSON 一致且通过 `check`；手写配置回环 TCP/UDP 成功。 | 手写配置回环 TCP/UDP 成功；产品产物待验证。 |
| AnyTLS · `anytls://` 或 Clash `type: anytls` | 三内核的手写配置均有回环 TCP/UDP 证据。当前来源解析报告 `UNSUPPORTED_NODE`，没有双目标产品产物。 | 同左。 | 同左。 |

建议先签 VLESS 为双目标实施候选，Hysteria 2 的基础范围先以 sing-box 有据的字段作为候选，是否同时补齐 Mihomo 静态映射由 V04 决定。建议暂缓 AnyTLS。端口跳跃、其他混淆及 TLS 扩展、证书固定、显式 UDP 意图按目标单独取证；整证书 SHA-256 与公钥固定值语义不同。入口混合样例须回填保留了哪些有效节点、哪些节点被拒绝、哪些非节点配置被忽略。引用节点的必需字段无法保真时，记录对象、字段、目标与原因，阻止该目标更新。 [入口和字段实证](../../research/compat-20261125/v01-field-matrix.md) · [现行 API 契约](../../../contracts/openapi.yaml)

## C-02 / C-04 · 规则、出口与运行默认值

| 能力 | 固定样本的运行证据 | 建议验收口径 |
| --- | --- | --- |
| 基础匹配与本地文件 | 两类内核验证精确域名、后缀边界、关键词、IPv4/IPv6 CIDR、显式解析时机、首匹配和规则集合中任一成员命中。Mihomo 文件用 `classical` + `yaml`（`payload`），两份 sing-box 系内核用 source JSON v1。 | I03/I05 用已声明格式复验文件导入与编译，确认完整产物中的本地依赖可访问；IP 字面量与解析所得 IP 分开取证。 |
| 远程规则与缓存 | Mihomo `classical` YAML/text 与两份 sing-box 系内核的 source JSON v1 在回环 HTTP 验证。Mihomo 用各自的 provider 缓存路径，sing-box 系用显式 `http_client`、稳定 tag、启用磁盘缓存。两成员独立刷新、503 后继续命中、规则源关闭时带缓存重启均有证据。 | 按决策 0007 由客户端下载、更新和缓存。明确下载走哪个出口、首次使用与缓存路径。两目标分别核对实际载荷和语义。仅有单一目标的原生资源时，另一目标报不兼容。实际 HTTPS 规则源、无缓存首次启动、损坏缓存、MRS/SRS 及其他格式仍待各自取证。 |
| 代理组、DIRECT/REJECT 与兜底 | 三内核的固定单成员、手选切换、两本地出口测速、TCP DIRECT/REJECT 与显式兜底均有请求观察。 | 用工作台产物验证规则调序、组成员实际选择及显式兜底；空组与悬空引用报错。测速实验限于给定样本。 |
| UDP 保真 | Mihomo UDP 命中 TCP-only 组会继续扫规则，可进后续 DIRECT；省略兜底也观察到直连。两个 sing-box 样本没有收到回显，超时无法证明 REJECT。 | I05 检查所有可达成员、后续规则及兜底，含中间 DIRECT、其他代理出口、手选与测速切换、更新后能力变化。无法保真则该目标失败，原有效产物继续服务，另一目标独立处理。 |
| 入站与 DNS | 三内核在夹具里的 mixed TCP 绑定 IPv4 回环，Mihomo 同时观察到 UDP 监听。显式合成 DNS 可验证节点引导及目标解析后命中 CIDR。省略 DNS 时的 `localhost` 行为存在差异。 | 候选为显式 `127.0.0.1` mixed 与已审核端口（现行值 Mihomo `7897`、sing-box `2080`），TUN、系统接管和额外监听关闭。明确解析器来源、按需解析、IPv4/IPv6、查询出口、失败处置；同时核对 GUI 覆盖、端口冲突及分支额外网络行为。 |

C-02 的第三方预置沿用 0009：旧随包快照与内置广告名单已移除，新增预置延后。若引入名单，按实际文件、修订、摘要、来源链、许可证、告知和交付方式逐份审核。合成名单用于规则语义与刷新验收。 [规则格式实测](../../research/compat-20261125/c02-rule-formats.md) · [缓存和下载依据](../../research/compat-20261125/remote-rule-sources.md) · [DNS、入站与 UDP](../../research/compat-20261125/c04-dns-inbound-udp.md) · [决策 0007](../../decisions/0007-client-rule-updates.md) · [决策 0009](../../decisions/0009-retire-bundled-rule-snapshots.md) · [许可证据](../../research/compat-20261125/c02-rule-licenses.md)

### sing-box 域名 DoH 引导差距

已存档的隔离产物探针经现行 API 生成并下载配置，逐份核对 SHA-256。Mihomo `v1.19.33 -t` 退出 `0`。上游 sing-box `v1.14.2 check` 对工作台报生成成功的域名 DoH JSON 退出 `1`，报 `missing domain resolver for domain server address`。同策略经 API 重生成仅把 DoH 上游换成回环 IP，确认 JSON 只有 `dns` 段变化，`check` 退出 `0`。现行适配器写出域名 DoH 服务器、TLS 名称及路由级 `default_domain_resolver`，DNS 服务器本身仍缺引导解析。回环 IP 仅作静态检查对照；工作台原样 JSON 的固定版失败应成为 I05 阻断样例。 [产物实测与命令](../../research/compat-20261125/c02-rule-formats.md#工作台下载产物与固定版检查) · [适配器](../../../backend/src/proxy_converter/adapters/singbox.py#L384)

候选修正验收应保留 DoH 主机名和 TLS 校验，验证独立、符合策略的引导路径可达且无依赖循环，用最终生成字节过 `check` 并实际启动请求；覆盖 NXDOMAIN、超时、代理节点域名与引导失败。发布层补测同一稳定 URL 的旧字节保持、首次失败未发布及另一目标独立成功。已有缺少规则 URL 的隔离证据来自历史版本下载。本轮初次复跑创建系统临时工作区时遇到 `WinError 5`。改在仓库内建立与正式数据隔离的临时目录，调用同一探针的生成与校验函数后，复现 `0 / 1 / 0`；API 下载摘要、缺规则 URL 的单目标隔离及历史 JSON 保留断言均通过。临时产物已清理。 [探针](../../research/compat-20261125/probe_rule_artifacts.py) · [I05～I07 任务卡](issues.md#i05-按目标编译并校验配置)

## 两款 GUI 用户自验回填

从仓库根目录用以下命令启动样例。每款客户端单独运行一轮，采用新打印的 YAML 或 JSON 地址，在独立测试配置启用规则模式，关闭系统代理接管和 TUN。保持样例终端运行，用原步骤的 `Test-PcsRules` 向实际 HTTP/mixed 端口发请求。记录客户端对 DNS、监听、下载路径或刷新周期的覆盖。结束后切回原配置、移除测试订阅并输入 `quit`。 [原样例及请求命令](../../research/compat-20261125/remote-rule-results.md#真实客户端自验由用户执行)

```powershell
backend/.venv/Scripts/python.exe （旧仓库归档的规则探针） manual
```

| 回填项 | Clash Verge Rev · YAML | Hiddify · JSON |
| --- | --- | --- |
| 环境：日期、Windows 版本、GUI/内核实测版本、安装/启动结果、实际端口、设置覆盖与样例提交 | 待用户回填 | 待用户回填 |
| 导入并启用完整配置：`base / added / control / profile` 预期 `matched / fallback / fallback / fallback`。填写是否识别完整配置和实际四项出口。 | 待用户回填 | 待用户回填 |
| 输入 `rules2`，工作台保持关闭，主订阅保持原样且无需刷新。预期 `matched / matched / fallback / fallback`；填 `added` 生效耗时和源端读取版本。 | 待用户回填 | 待用户回填 |
| 输入 `profile2`，在 GUI 刷新并应用同一订阅地址。预期 `matched / matched / fallback / matched`；填地址一致性和实际四项出口。 | 待用户回填 | 待用户回填 |
| 已有缓存后输入 `offline`，样例规则源返回 503，订阅和出口仍可达。完全退出并重启客户端，填启动/重新启用结果、四项出口是否延续上一步、诊断。 | 待用户回填 | 待用户回填 |
| 每步结论（通过 / 失败 / 未测）、脱敏日志或截图位置、偏差与清理完成情况 | 待用户回填 | 待用户回填 |

该样例分别提供同址主配置更新与远程名单独立更新的观察。表中 `offline` 是规则源 503，用完整缓存重启；源监听关闭已有独立内核证据。I06/I07 与 A01 使用候选工作台的稳定订阅另外验收同址、撤销、重启恢复、失败后旧产物摘要及完整发布链。 [决策 0008](../../decisions/0008-mvp-review.md#真实客户端验收用户执行待测) · [远程规则内核实测](../../research/compat-20261125/remote-rule-results.md#内核实测) · [候选包验收](issues.md#a01-贯穿验收与平台证据)

## C-07 替代路径与签核

`RESEARCH-GAP-01` 已定位 2026-11-24 专项报告原会话，归档前 20,000 字符，截于第 13 节内。现有复查记录只取得等待页。若可导出原文，关联完整档案与摘录并登记新增章节。建议在缺尾文时采用 MVP 允许的替代路径，保留归档缺口的追溯。 [缺口与原会话](../../research/compat-20261125/README.md#research-gap-01-的追溯) · [原报告摘录](../../research/compat-20261125/2026-11-24-original-report-excerpt.md)

| 替代证据 | 可沿用 | 收口条件 |
| --- | --- | --- |
| C-01 · M-AC-01/02/07/15 | V01 入口、字段、来源刷新与负例、固定版静态检查。 | 审定声明的入口与字段后，由 I02/I05 补真实入口、字段保真、负例与双目标编译，结合用户实测及 A01 核对固定版本运行。 |
| C-02 · M-AC-04/05/07/09/15 | 三内核匹配、远程更新与缓存；许可核查；现行双格式下载与历史字节。 | 审定拟用格式、下载路径和缓存后，由 I03/I05 核对产物及客户端运行，I06/I07 核对稳定订阅及失败保留。新增第三方数据时补许可。 |
| C-04 · M-AC-03/05/07/13/15 | 三内核组选、路由、UDP、显式 DNS 与监听；DoH 固定版负例。 | 审定 DNS、UDP、端口责任及发布校验门槛后，以 I05 产物复验并回填客户端实际出口、DNS、监听、设置覆盖及失败。 |

V04 最终签核请集中确认四项。

1. **声明清单。** 批准 Windows x64 先行及三组固定版本的各自范围。决定 VLESS 拟支持组合、Hysteria 2 是否纳入双目标、AnyTLS 是否暂缓，以及未覆盖字段和格式的诊断边界。用户回填 GUI 结果后再审批对应客户端的正式支持声明。
2. **运行保真。** 批准规则载荷和下载/缓存责任、DNS 引导与失败处置、入站端口与 GUI 覆盖责任、UDP 可达性和目标失败门槛。把域名 DoH 失败及 TCP-only 组后续改道列入固定版验收。
3. **C-07 路径。** 确认原文归档或替代验证。若选替代，按上表逐行记录版本、样例、观察、适用验收号与审核结论；关联能力门禁获审后再在阶段计划登记 C-07 关闭依据。
4. **C-06 与实施范围。** 正式确认平台顺序、性能预算、批准实施的模块及依赖。矩阵提交、用户自验、能力门禁和候选包发布各有独立签核。 [V04 任务卡](issues.md#v04-审定交互架构与迁移方案) · [工作流程](../../governance/WORKFLOW.md)
