# Proxy Converter Stack

> 实现基线：`a3adc4ce757a25016a49961a445c0c248dd659c4`（2026-11-24 治理时的 Windows 桌面现状）。下文保留该版本的原 README，命令与行内路径仍以仓库根目录为起点。 原产品方向、Issue 状态和末尾的旧决策规则按当时语境阅读。当前产品目标与决策机制见 [PRD](../product/PRD.md)和 [0001](../decisions/0001-document-authority.md)。

Windows 11 x64 桌面配置工作台。把有序来源与固定策略修订保存为配置，逐目标生成 Mihomo YAML、带 `127.0.0.1:2080` loopback mixed inbound 的 sing-box JSON 与节点链接/二维码；sing-box 只输出能忠实映射的策略语义，遇到无法表达的策略项时仅该目标失败并带诊断。产物在版本完成前即可逐项下载，完成后可下载整包。没有设备实体或“当前版本”指针，文件需手动导入客户端并验证连接。生成通过的是静态检查，不代表实际连通。

项目方向是**通用代理转换终端**。配置型生成支持 Mihomo 完整 YAML、sing-box 完整 JSON，以及节点链接文本与二维码；默认按能力顺序生成三个目标，也可选择目标子集。下文的统一分流与运行行为以 Mihomo 为准；sing-box 对无法忠实映射的策略项单独失败，其他目标仍可发布。

当前唯一产品界面是 **Electron + React + Vite**；FastAPI 由 App 内部启动和回收。生产运行不启动网页、Next.js 或 Vite 服务。旧 CLI/Sub-Store 与网页入口已从当前源码清退，历史可从 Git 提交追溯。

## 使用与开发

便携 ZIP 的构建与本机验证见 [桌面说明](../../desktop/README.md)。正式发行资产要求干净已提交标签；开发实验包不能作为正式 Release。当前 Mihomo 阶段尚未达到正式发行条件：[全节点掉线明确拒绝 #30](https://github.com/DawnXFu/proxy-converter-stack/issues/30) 与 [已知非中国 IP 出口 #34](https://github.com/DawnXFu/proxy-converter-stack/issues/34) 已在候选包 `648c727` 与真内核上复验通过（证据见 `docs/implementation/closing-evidence-2026-11-20.md`）；`#30`、`#34`、`#22` 已于 2026-11-20 按本机证据关闭，`#37`（[客户端导入](https://github.com/DawnXFu/proxy-converter-stack/issues/37)）与统一配置 02–07 在重构前按「不计划」收口，规格与验收条留在各 Issue 正文。重构后的发行方案另定。

仓库根目录现为桌面主检出，直接使用本页命令开发；不再使用嵌套的 .desktop-next 工作树。本机验收包统一放在 `dist/portable/`，对应 ZIP、SHA256 和 latest.json 同目录保存；构建器的最新产物索引仍是 `tmp/portable/latest.json`。`tmp/` 仅保存忽略的本地备份、历史构建和缓存，不作为源码或产品数据目录。旧网页未提交工作已保存在本地分支 `codex/archive-web-before-desktop-20261018`，历史设计生成脚本从当前源码退出，仍可从 Git 历史追溯。

源码开发需要 Node/npm、Python 3.12+ 与 uv，在仓库根目录运行：

```powershell
uv sync --project backend
npm --prefix desktop ci
npm --prefix desktop run typecheck
npm --prefix desktop run build
npm --prefix desktop start
```

App 从开发用 backend/.venv 选择解释器，也可用 PC_PYTHON 指定；发行包使用随包冻结后端。源码启动使用独立的 LocalAppData 数据目录；只读取该目录中的 schema 2 工作区，遇到其它 schema 直接拒绝且不改动文件，不扫描或导入旧 runtime/ 与 backend/runtime/。

当前五个页签：**配置管理 → 来源 → 统一策略 → 生成检查 → 配置版本**。在「来源」页创建机场订阅或自建内联节点（创建时一次提交 `nodes`；要改节点需删除来源并重建），在「配置管理」页按顺序引用来源并固定已保存的策略修订；配置级地区与排除项整体覆盖来源设置，省略才沿用来源设置。内联来源仅接受 VLESS（REALITY + Vision/TCP、REALITY + gRPC、TLS + TCP/WebSocket/gRPC）；其中 `tcp`/`raw` 归一为 TCP，无法无损表达的参数（如 `authority`、`ech`）按字段拒绝。节点链接/二维码目标支持 VLESS、VMess、Shadowsocks（包括 Shadowsocks 2022）、Trojan 和 Hysteria 2；目标 URI 无法表达的节点逐项跳过并报告来源、节点名和脱敏原因，不回显凭据。生成页选择配置与目标（Mihomo、节点链接/二维码和 sing-box 默认全选），版本页展示逐目标状态并提供产物和 ZIP 下载；已有版本的配置不可删除。应用不记录某个客户端当前导入哪一版；要回退就下载旧版本重新导入。切换页面或隐藏窗口保留草稿；生成期间拒绝正常退出，取消必须到终态后才能退出；托盘失败时保持窗口可见。

### 来源与配置生成

「来源」页是节点输入的唯一边界，分两类：机场订阅（保存加密 URL，刷新时服务端抓取并解析预览，可按节点全名排除）和自建内联（仅多行 `vless://`，即内联来源仅支持 VLESS；逐行解析，字段级错误定位到行）。来源改动递增 `source_book.revision`；配置型生成提交 `config_id`、`config_revision` 和目标列表（省略时按能力顺序生成 Mihomo、节点链接/二维码与 sing-box），提交与发布时复核配置及来源簿快照，配置修订不符返回 409 `REVISION_CONFLICT`。配置引用已保存的策略版本，当前策略后续改动不影响这份固定版本。只有选择 `node_links` 或 `singbox` 时才在任务开始时抓取订阅；只生成 `mihomo` 时订阅仍写成 `proxy-providers`，由客户端运行期拉取。抓取失败或订阅容器无效时回退到加密保存的最新可用快照，并记录快照时间和脱敏原因。结构有效的混合 URI 列表即使含有个别无法无损表示的节点，也会保存为新的可用快照；节点链接目标诊断来源、节点名和脱敏原因，sing-box 目标诊断来源标识、节点序号和脱敏原因，同时继续导出兼容节点。没有可用快照只会使依赖它的节点链接和 sing-box 目标失败。订阅刷新失败会写 `preview.error` 并保留旧预览与成功快照时间。

每个来源可在「地区筛选」中多选预置地区码。筛选按机场原节点名或内联别名识别，空白名单代表不限地区，启用白名单时只保留匹配所选地区的节点。按名排除独立生效，订阅预览仍显示原始列表。未知地区码保存返回 422 `REGION_UNKNOWN`。后端回归覆盖筛选导出、旧修订拒绝与清空恢复，内核实测覆盖全名排除、未知地区和刷新后动态纳入新节点。复跑与报告见[桌面验收说明](../../desktop/README.md#地区筛选与固定选择35)。

选择 `mihomo` 目标时会生成一份 Mihomo 配置：配置引用的订阅写成 `proxy-providers[<source_id>]`（`type: http`、解密后的订阅 URL、稳定 `path: ./providers/<source_id>.yaml`、`interval: 3600`、`override.additional-prefix: "[来源名] "`，排除项写成 `exclude-filter`，配置有效的地区白名单另写 provider 级 `filter`），内联节点直接进 `proxies`；策略组里的 `source_nodes` 展开为「内联节点名 + `use: [<source_id>...]`」，内联节点的地区白名单在生成期直接过滤。provider 的 path 由来源 id 决定，因此两家机场出现同名节点也不会混淆身份，节点在配置里以 `[来源名] 原名` 区分。运行期由 mihomo 内核自行按 URL 拉取和刷新，软件关闭不影响更新；代价是首次加载需联网，且本软件无法验证客户端到节点的实际连通性。

`override.additional-prefix` 已用随包内核 Mihomo Meta v1.19.33 实测：`verge-mihomo -t` 通过，运行时 `/providers/proxies/<id>` 返回的节点名带上了 `[来源名] ` 前缀，因此不需要回退到 `filter`/稳定 path 之外的命名空间方案。这条实测由 `desktop/scripts/check-provider-namespace.py` 复现（生成配置 → 本地 HTTP 订阅源 → 真内核 → 读回 controller API 与内核自己的 provider 缓存），结果存 `desktop/evidence/provider-namespace-report.json`（#40 配置/版本 API：零设备生成下载后关闭应用，真实内核首次抓取并缓存 provider；配置级地区/全名排除覆盖来源级设置，来源名区分节点；刷新订阅后内核独立再取一次；核对规则尾序与 `REJECT` 兜底）。

配置型产物按版本和目标隔离保存，版本记录配置名、配置修订及各目标的产物摘要；版本详情与单个文件/ZIP 下载按索引定位并复验 SHA-256。生成不读取设备数据，也没有“当前版本”映射或恢复接口。状态文件只有 schema 2 一种格式，没有升级或转换路径：遇到其它 schema 时启动直接失败，文件保持原样。

一个生成任务在选择了节点链接或 sing-box 目标时先抓取配置引用的订阅并共享同一份任务快照，再依次运行所选目标；每个目标单独显示排队、阶段和终态，并保留自己的诊断，任务详情显示各来源抓取状态、快照时间和脱敏回退原因。一个目标失败不会阻止其他目标完成。首个成功目标发布后即建立生成中的版本，已发布文件可以立即下载；全部目标结束后，任务显示成功、部分成功、失败或取消，有已发布产物的版本可下载 ZIP；全部目标失败时不创建版本。若有失败目标，可用新幂等键创建重试任务，只重试失败、取消或中断的目标，重试会重新抓取订阅并将产物写入新版本。取消在提交边界前生效；重启会中断未完成任务，保留已发布目标并完成其版本。

状态格式为 `schema: 2`，是唯一受支持的格式。清理或损坏时按[启动预检](../design/startup-preflight.md)的六类条件拒绝启动，不做自动迁移、重建或猜测。历史发布版本按原 ID 与 `releases/<id>/` 目录保留，可通过详情、文件与 ZIP 下载流程访问。

窗口使用与页面顶栏合并的标题区域，保留 Windows 原生窗口按钮；空白顶栏可拖动窗口，不显示 Electron 默认的英文菜单栏。

统一策略唯一方案的路由是三态落点（新安装默认值即此）：本机/私网与个人例外 → DIRECT；保留与未分配段 → REJECT；境外域名 → 对应代理组；国内域名、中国 IP → DIRECT；内核 GeoIP 库能认出国家的非中国 IP → 代理组；其余（未归类域名、解析失败、GeoIP 库里没有的地址）→ `NOT,((GEOIP,CN))` 判为代理组：2026-11-20 的真内核实测里，这些目标确实进组（`www.google.com`、`example.com`、解析失败的 `nx-t1.invalid`、库外地址 `198.18.0.1` 都产生经组的 `CONNECT`），组内成员全不可用时同一个请求以 `[REJECT]` 结束。规则顺序固定为「本机/私网 DIRECT → 保留段 REJECT → `RULE-SET,foreign-domain,PROXY` → `RULE-SET,cn-domain,DIRECT` → `RULE-SET,cn-ip,DIRECT` → `GEOIP,CN,DIRECT` → `NOT,((GEOIP,CN)),PROXY` → `MATCH,REJECT`」，末条不再回退直连；`MATCH,REJECT` 保留为规则被删改时的兜底，日常不可达（`NOT` 已覆盖余下流量）。IP 段这条路线只有纯字面 CIDR 兜底（`0.0.0.0/8`、`192.0.2.0/24`、`198.51.100.0/24`、`203.0.113.0/24`、`224.0.0.0/4`、`240.0.0.0/4` 与 v6 的 `100::/64`、`2001:db8::/32`、`ff00::/8`），因此「库里有国家但实际未租用」的碎裂空档（如 `25.0.0.0/8`）仍会被判为境外——这是已知差额，见 `docs/implementation/closing-plan-2026-11-20.md` §2.8。

三份规则源都由 mihomo 原生 `rule-providers` 承载，`update_seconds: 86400`（每日刷新），首次使用需联网下载。`foreign-domain` 是**正向**境外域名集合，取 [Loyalsoldier/clash-rules](https://github.com/Loyalsoldier/clash-rules) release 分支的 `proxy.txt`（GFWList + GreatFire + 非 CN TLD 的正向并集，behavior `domain`，GPL-3.0，release 分支每日构建）；仓库里不存在 `geolocation-!cn` 之类的补集写法，因为补集把「没见过」当成「境外」，正好与三态口径相反——不在正向列表里的域名先落到 `NOT,((GEOIP,CN))` 的代理组落点，而不是 `MATCH` 兜底。`cn-domain` 与 `cn-ip` 仍取 [MetaCubeX/meta-rules-dat](https://github.com/MetaCubeX/meta-rules-dat)（GPL-3.0）`meta` 分支的 `geosite/cn`、`geoip/cn`：按上游 README，`geosite:cn` 以 [ios_rule_script ChinaMax_Domain](https://github.com/blackmatrix7/ios_rule_script/tree/master/rule/Clash/ChinaMax) 为源，geoip 数据与 [Loyalsoldier/v2ray-rules-dat](https://github.com/Loyalsoldier/v2ray-rules-dat) 同源；该分支每日构建，2026-11-18 核对时 `geo/geosite/cn.yaml` 最近提交为 `2026-11-18T03:49:01Z`。产物不冻结规则内容：只写 URL，由内核按 `update_seconds: 86400` 拉取当时的最新版本，因此包内没有锁定快照；实测那次下载到的三个规则文件大小与 sha256 记在 `desktop/evidence/udp-leak.json` 的 `rule_providers`。该族依赖 DNS 动态解析：域名集合都不命中时，不带 no-resolve 的 `cn-ip` 集合会现场解析目标域名再判 IP；解析失败的目标同样落到 `NOT` 之后的代理组（实测 `nx-t1.invalid` 经组拨出）。

落点边界如实列出：`geoip/cn` 不含港澳台 IP，正向境外列表也不含港澳台域名，因此港澳台目标按境外处理 → 对应代理组（组内全灭时 `[REJECT]`）；早先「按未知 → REJECT」的说法已按 2026-11-20 实测更正，`168.95.1.1` 实测落 `NOT,((GEOIP,CN))` → 代理组。私网与保留地址（`localhost`、`*.lan`、`*.local`、`127.0.0.0/8`、`10.0.0.0/8`、`172.16.0.0/12`、`192.168.0.0/16`、`169.254.0.0/16`、`100.64.0.0/10`、`::1/128`、`fc00::/7`、`fe80::/10`）→ DIRECT，这些规则排在规则集之前，且 IP 规则带 no-resolve。DNS 失败与成功解析如何区分、fake-ip 下域名／IP 规则各看哪一层、IPv6 判定路径，以及客户端自带 DNS 和 TUN／系统代理接管的后果，见 三态落点边界报告（旧仓库归档）：前三项有真内核实测（`desktop/evidence/dns-failure-ipv6.json`、`udp-leak.json`），后两项标注未实测并写明观察方法。

国内域名与显式直连使用阿里／腾讯双 DoH；境外与未知域名默认使用 Cloudflare／Google／Quad9 三个独立服务，经最终代理组查询；节点域名独立直连解析，避免代理启动循环。DNS 域名分类引用与路由相同的 domain 规则源，私有域名使用系统 DNS；不再用 CN GeoIP 筛选境外 DNS 答案。解析器冗余不能替代代理节点冗余；一份通用配置里的节点冗余来自来源，单个机场或自建节点仍是故障边界。

UDP 与 TCP 走同一套三态规则，没有 `NETWORK,udp,…` 之类的特例：节点声明 `udp: true` 时数据报经代理组送出；节点只支持 TCP（`udp: false`）或节点不可用时，内核会把该数据报判失败或按组兜底拒绝，不会退回 DIRECT。这条由真内核实测背书：`desktop/scripts/kernel-handshake/check-udp-leak.py` 用应用自己生成的配置起 Mihomo Meta v1.19.33，经 SOCKS5 UDP ASSOCIATE 发真实数据报（流媒体域名 → STREAMING、未知 IP → `NOT` → 代理组（组内无可用成员时 `[REJECT]`）、CN IP 对照 → `cn-ip` DIRECT，再把节点改成 `udp: false` 复测），结果存 `desktop/evidence/udp-leak.json`；仓库内的静态用例 `backend/tests/test_udp_no_direct.py` 守住同一口径（末条 REJECT、组无 DIRECT 成员与兜底、无 UDP 特例规则、DNS 全走 `#PROXY`）。

统一策略只有一套分流方案，界面固定展示「统一分流方案」及其说明，只提供一个「套用统一方案」按钮，没有模板下拉。历史的两套 ACL4SSR 静态快照（精简版来自官方 NoReject，9,153 条；完整版来自官方 Full，16,689 条）已从选择入口撤下，仍作为数据随包分发：后端兼容测试继续校验、保存并生成它们（精简版微软直连、Apple/FCM/国外媒体代理；完整版微软/Apple/游戏/国内媒体直连，AI/国外媒体代理并拦截广告；均以代理兜底），自检里也保留了两份快照通过 `policy.validate` 的回归。静态族把国内 IP、域名、关键字和进程规则全部写入生成的 Mihomo `rules`，无 RULE-SET、远程规则源、GEOIP/GEOSITE 数据库下载，判定顺序是“先用内置规则、规则不命中再解析”：除末尾 7,404 条 ChinaIp 快照外，所有 IP 规则都带 no-resolve，域名／关键字／进程规则离线命中即定；只有一路都不命中时，才在 ChinaIp 段触发一次解析，命中快照即直连，否则落入 MATCH 走代理。

统一分流方案的代理组按用途拆分（#35）：除 `PROXY`（默认出口，默认成员 `AUTO`）与 `AUTO`（延迟测速）外，AI、流媒体、社交、开发、游戏各有一个 `select` 主组和一个 `<用途>-AUTO` 的 `url-test` 子组，主组默认选中自己的子组。规则把对应域名指向本组：AI 站点（后端 `AI_HOSTS`，含 OpenAI／Anthropic／Gemini 等）→ AI，视频与音乐流媒体 → 流媒体，社交 → 社交，GitHub／npm 等开发设施 → 开发，Steam 商店与社区 → 游戏（Steam 下载 CDN 仍直连）；原有「境外域名代理／国内直连／中国 IP 直连」的顺序不变，末条兜底从代理改为 `MATCH,REJECT`。每个生成的组都写 `empty-fallback: REJECT`：组里没有可用节点时，命中它的流量被拒绝，不会回退直连；组因此不再让整份生成失败，空组会以 `REJECT` 作为唯一成员出现在产物里，并在生成报告里留一条 `GROUP_EMPTY_REJECT` 警告（severity warning），面板「代理组」页的对应卡片同时显示红标「空组：命中即拒绝」与出口文案「拒绝（无可用节点，不回退直连）」。`REJECT` 只在三个位置合法：规则目标、组的 `empty-fallback`、组的成员（可以手动把某组钉成拒绝）；组类型仍只有 `select`／`url-test`，用户不能新建名为 `REJECT` 或类型为 `reject` 的组（保存返回 422，检查报 `GROUP_NAME_RESERVED`）。组内成员只有等价的 `source_nodes` 占位符和已声明组名，机场节点从不写进组——它们经 `proxy-providers` 与组上的 `use:` 动态进入，机场增删节点后重新生成不会留下悬空引用。个人例外若指向某个用途组而当前策略没有该组（旧策略文档），该行降级为 `PROXY` 并给 `PERSONAL_TARGET_FALLBACK` 警告，套用新模板后自动恢复。面板「代理组」页每张卡片直接显示中文用途与「出口：…」。组内固定选择（把某组钉到具体节点）在节点变化后的语义由真内核实测背书（`desktop/scripts/kernel-handshake/check-fixed-selection.py`，应用生成的配置 + Mihomo Meta v1.19.33，11 checks，证据 `desktop/evidence/fixed-selection-report.json`）：固定节点被删除（订阅里消失并重拉 provider）→ 组自动回到该用途组的 `<用途>-AUTO` 测速子组；同名节点回来 → 固定选择自动恢复（内核按名字记忆，名字回来选择就回来）；删除 provider 缓存后重启内核 → 选择仍在（选择持久在内核 `cache.db`，不随 provider 重载丢失）；**单纯掉线（节点仍在订阅里、只是探测不通）→ 固定选择保留、不自动切换，节点恢复后续用**——掉线不等于删除，不动用户的选择。跨设备持久化一条：固定选择属内核运行态、不写进生成产物，把同一份配置导入另一台设备不会带上选择（全新目录同配置读回的是 `AUTO`）。静态用例 `backend/tests/test_fixed_selection.py` 守 `store-selected: true` 与每个 `select` 组的首成员是其测速子组。每个 `*-AUTO` 组的健康检查参数（`interval`、`tolerance`、`timeout`、`max-failed-times`）在「代理组」面板可逐个调整并写入生成产物；默认 `interval` 300 秒（与 Mihomo 官方示例、ACL4SSR 一致），其余留空时沿用内核默认值（`tolerance` 0、`timeout` 5000、`max-failed-times` 5）。`interval` 决定全掉线被确认的时延：有流量经过时会立刻触发复核（实测 0.62s 判死、判死到首个 `[REJECT]` ≤1.21s）；完全无流量时只靠周期探测，判死≈`interval`（300 秒实测 299.44s 判死、0.06s 后出现 `[REJECT]`）；节点恢复后改选要等下一轮探测（实测 273.76s）。调小可更快明确拒绝，代价是更频繁的节点探测。

广告拦截是策略文档上的独立开关 `ad_block`，默认关闭（Kanban #36）：关闭时生成产物里 0 条广告规则；开启时把仓库内 ACL4SSR 快照（`Clash/BanAD.list` + `BanProgramAD.list`，共 1,576 条：1,523 条 domain-suffix、25 条 keyword、19 条 IP 段、9 条 domain）以显式 `REJECT` 规则内联进产物，注入位置在个人例外之后、第一条规则集之前，被既有规则遮蔽的条目自动跳过（统一方案加默认个人表下 11 条，实际注入 1,565 条），生成报告留一条 `AD_BLOCK_APPLIED` 警告写明规范数／注入数／跳过数。规则快照在编译期冻结进 `desktop/src/features/policy/templates/ad-block.json` 与后端字面量 `core/ad_block.py`，两份逐条一致且测试强制相等；生成只读仓库内快照，不联网拉取。来源、许可（CC BY-SA 4.0）与快照日期（2026-10-17，ACL4SSR 提交 `575637d`）在面板开关旁的说明与 `desktop/assets/rules/ACL4SSR/PROVENANCE.json` 可查。

策略分两层：固定层只有「统一分流方案」这一份整份模板（含 groups、DNS 意图与规则源），个人层是独立文件 `desktop/src/features/policy/templates/personal.json`，只有规则、没有组与 DNS 意图。套用统一方案时，个人层都会自动插到私网规则之后、第一条规则集／静态列表之前，所以重复套用不丢个人例外，也不会被复制进静态快照（静态快照由 geo-split 模板的固定规则编译而来）。当前个人层 9 条：`cug.edu.cn`、`sciencedirect.com`、`oray.com`／`oray.net`／`orayimg.com`、`sunlogin` 关键字与 `AweSun.exe`／`SunloginClient.exe` 进程走直连，`zhehentiaohe` 关键字走代理；直连域名会顺带进入 `nameserver-policy`。新安装的默认策略就是“统一分流方案 + 个人层”。

快照固定到 ACL4SSR 提交 `575637d`，不在运行时更新；ChinaIp 原文件标注更新于 2025-04-12，它是静态族兜底解析的唯一依据，快照越旧越容易把新增国内网段判成代理。授权、原始规则和逐项转换记录随 App 保存在 `assets/rules/ACL4SSR/`，遵循 CC BY-SA 4.0；少量 Mihomo 不支持的 URL-REGEX 已明确记录，未伪装成域名规则。模板原始 JSON 由 `desktop/scripts/compile-static-presets.py` 从内置源重建（测试要求逐字节可复现），随构建保存在 `dist/policy-templates/`；旧备用模板、历史策略快照和重复 seed 文件已移除。规则编辑器每页 50 条，支持页内排序与跳页；策略上限 30,000 条、请求上限 4 MiB。来源、适配和覆盖边界见 静态模板调研（旧仓库归档）。

套用统一方案只改草稿，检查并保存后才生效；已有 AppData 策略与版本不会被新安装默认值覆盖。统一策略完整映射到 Mihomo；sing-box 输出完整 JSON 与 loopback-only `127.0.0.1:2080` mixed inbound，并保留可忠实表达的分组、路由、DNS、节点传输与安全设置。无法表达的语义（例如 `PASS`／`REJECT-DROP`、IP 规则的 `no_resolve`、缺失 sing-box URL 的活动规则集、GeoIP 规则、多个默认解析器，以及 `client_supported_proxy` 下用于直连的非 domain 活动规则集）会使 sing-box 目标单独失败并返回诊断；其他目标可继续成功。活动规则集接受源 JSON 或二进制 `.srs` URL，并按扩展名声明 `source`／`binary`。默认 `geo-split` 的三个规则源没有 `singbox_url`，所以默认策略下 sing-box 会先因活动规则集缺少 sing-box URL 而失败；即使补齐 URL，默认策略还有 `geoip` 规则和三个默认解析器，仍不能完整保真。Shadowrocket 只提供节点链接文本与二维码，不生成 .conf，分流与 DNS 使用客户端自己的配置，不参与统一策略的兼容性检查。历史 .conf 产物仍可下载。

## 当前架构

```mermaid
flowchart LR
    ui[React 工作台 / 本地静态资源] --> preload[受限具名 preload 桥接]
    preload --> main[Electron 主进程 / 会话与原生保存]
    main -->|本次实例的 loopback HTTP| api[FastAPI / 授权与版本检查]
    api --> app[来源 / 配置 / 策略 / 生成 / 版本服务]
    app --> core[节点解析 / 策略编译 / 校验]
    core --> adapters[输出格式注册表 / Mihomo 与 sing-box 配置 / 节点链接与二维码]
    app --> storage[受控状态 / 加密凭据 / 产物]
```

渲染端不知道后端端口、运行令牌、会话 cookie 或 CSRF 值。主进程只接受冻结允许列表中的具名操作；不提供任意 URL、文件写入或命令执行。后端绑定回环随机端口，主进程校验进程/实例身份和契约摘要后才开放业务。

| 模块 | 职责与入口 |
|---|---|
| 工作台与本地路由 | [desktop/src/main.tsx](../../desktop/src/main.tsx)、[app/](../../desktop/src/app/)、[features/](../../desktop/src/features/) |
| 类型化业务通信 | [desktop/src/api/client.ts](../../desktop/src/api/client.ts)、[types.ts](../../desktop/src/types.ts) |
| 窗口、托盘、进程、下载 | [main.cjs](../../desktop/electron/main.cjs)、[preload.cjs](../../desktop/electron/preload.cjs) |
| 后端启动协议 | [launch.py](../../desktop/backend/launch.py) |
| HTTP 入口与安全 | [web/](../../backend/src/proxy_converter/web/) |
| 应用服务 | [application/](../../backend/src/proxy_converter/application/) |
| 转换核心与输出 | [core/](../../backend/src/proxy_converter/core/)、[adapters/](../../backend/src/proxy_converter/adapters/) |
| 状态、加密、实例锁和产物 | [storage/](../../backend/src/proxy_converter/storage/) |
| HTTP 契约与桌面允许列表 | [OpenAPI](../../contracts/openapi.yaml)、[受限桥接](../../desktop/electron/preload.cjs) |

读功能时沿 features → api/client → 具名 preload → main 允许列表 → web/routes → application 追踪；需要算法与输出细节时再进入 core、adapters。主进程不解析或修改业务状态文件。

## 关键流程与约束

统一分流方案生成时会对实际渲染的 YAML 做导出前场景预演，任务面板显示代表流量的字面命中、出口和判定，阻断项会在写入版本前终止生成。是否预演按**渲染出来的结构**判定，不看文档名称或版本字段：三份规则源 `foreign-domain`、`cn-domain`、`cn-ip` 齐全且兜底为 `MATCH,REJECT` 的统一方案文档才套这组场景（当前 `geo-split-mihomo-v5`），用户改文档名不影响预演；旧版结构（如 `geo-split-mihomo-v4` 为 `MATCH,PROXY`）照常生成、不套用这组场景，其结构差异另见设计说明；仅节点交付也不预演。动态规则集内容与节点可用性由客户端运行时决定，静态预演通过不代表连接成功。

| 流程 | 行为 |
|---|---|
| 保存来源 | sources.create 一次提交订阅 URL 或 1–64 条内联 VPS 节点；后端验证节点格式并加密保存，只返回脱敏摘要。内联节点变更通过删除并重建来源，已有版本产物不变 |
| 生成并发布 | configs.create/update 保存有序来源引用和已保存策略修订；generation.create 显式携带 `config_id`、`config_revision`、可选 `targets` 与 `retry_of` 及幂等键 → 快照配置及来源簿 → 按能力顺序独立生成各目标 → 首个成功目标即发布到不可变版本；页面展示目标阶段、诊断与部分结果 |
| 下载与历史 | versions.list/get 查询配置快照和逐目标产物摘要；版本生成期间可下载已发布文件，ZIP 在任务结束后可用，下载前复验 SHA-256。下载旧版本并手动重新导入客户端，没有自动恢复或设备映射 |
| 安全退出与恢复 | 生成准入和关闭共用退出闸门；活动任务拒绝退出；正常停止 worker 后释放实例锁；主进程死亡通过所有者管道回收后端，重启将未完成任务和目标标记 interrupted，保留已发布目标、校验产物并完成版本 |

刷新和恢复窗口只继续观察，不自动重提写请求。「配置版本」页按需读取版本索引和详情，展示配置名、修订、任务与逐目标产物；生成期间可下载已发布目标的文件，任务结束后可下载 ZIP。下载只读取所选版本已发布的产物，不使用当前输入重生成。配置版本是生成产物批次；软件版本是整个 App 的发行版本。

## 数据与验证

产品数据位于 `%LOCALAPPDATA%/ProxyConverterStack/` 的 data、logs、profile 三个子目录；新 App 首次启动创建空数据，不读取、移动或清理旧 runtime/ 与 backend/runtime/。删除程序目录不删除这些外部数据。备份必须将状态、密钥和产物视作整体。

测试只使用隔离合成输入：

```powershell
uv run --project backend pytest -q backend/tests
npm --prefix desktop run contract:check
$env:PC_EXPERIMENT_PYTHON=(Resolve-Path backend/.venv/Scripts/python.exe).Path
npm --prefix desktop run selfcheck
npm --prefix desktop run selfcheck:issue40
npm --prefix desktop run selfcheck:issue43
npm --prefix desktop run selfcheck:issue46
npm --prefix desktop run selfcheck:owner
```

自动检查报告与未验证边界见 [桌面验收说明](../../desktop/README.md) 和 desktop/evidence/；不能把源码检查或本机运行等同于无开发环境机器验收。

### App 严格校验 ≠ 内核宽松解析

导入链接时后端会拒绝无法无损表达的参数（422，字段级原因），但机场 URI 一旦直接进内核配置，走的是内核自己的宽松解析。本仓用本机 mihomo v1.19.33 实测（只运行、不改内核）：非法 uuid 不报错，内核改用 `UUIDv5(uuid.Nil, 原文)` 派生一个 uuid 静默发上线；`flow` 短于 16 字符时完全跳过检查、直接丢弃；未知 `network`（如 `splithttp`）照常加载并按纯 TCP 的 VLESS 发包；只有长度 ≥16 且不等于 `xtls-rprx-vision` 的 `flow` 才会在加载时报 `unsupported xtls flow type` 退出。因此本产品只承诺自己解析过的五个组合，不承诺任意 URI 在内核侧完整保真；`mihomo -t` 或"配置加载成功"都不算协议可用证明。

复跑这组证据（覆盖五组合真握手 + 上面四条解析边界，退出码 0 表示逐项对齐）：

```bash
backend/.venv/Scripts/python.exe desktop/scripts/kernel-handshake/run.py
```

结果落 `desktop/evidence/kernel-handshake-report.json`，头部绑定当前包 `zip_sha256` 与 `build_source_commit`。

## 文档与决策维护

当前实现以本 README、[桌面说明](../../desktop/README.md)、[后端说明](../../backend/README.md) 为入口。规格与任务正文/状态以 [#14](https://github.com/DawnXFu/proxy-converter-stack/issues/14) 和 [任务索引](../../docs/implementation/README.md) 为准。docs/design/ 与早期 review 材料保留日期和历史状态，不作为当前运行入口。

README 记录当前是什么；commit 正文按需说明背景、选择及原因、影响和验证；软件 Release 汇总用户可见变化、取舍、兼容/迁移、验证与限制，并链接相关 commit/Issue。模块边界、关键流程或运行入口改变时同步更新本 README。不新增独立 ADR、Wiki 或重复规格正文。
