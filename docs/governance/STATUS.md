# 项目阶段状态

## 当前正式状态（2026-11-29）

**G1～G4 已正式关闭，G5 已获授权并进入正式验收。** 开发候选基线为 `g4/mvp` 的 `daf20be`（G4 闭合记录 `d6e1c86`）。 [G4 闭合 0027](../decisions/0027-g4-freeze-closure.md) · [G5 授权 0028](../decisions/0028-g5-acceptance-authorization.md) · [门禁台账](GATES.md) · [G5 验收计划](../validation/G5-PLAN.md)

G4 回归复核通过。Go production tests 119 项（含子用例），Go vet 通过，前端单测 5 项及 TypeScript 类型检查通过。Windows x64 便携包和未签名 MSIX 候选已就绪。 [候选与交接](../implementation/I18.md)

2026-11-30：用户批准 [0030](../decisions/0030-single-entry-source-and-ui-redesign.md)，来源与入口改为 1:1，自建节点集中到专用手动来源并新增批量编辑接口，`SourceSummary` 补齐卡片摘要；后端与文档已实施，前端 Stage 2/3 按卡片式界面推进。G5 验收按更新后的 [MVP v2.2](../requirements/MVP-v2.2.md) 与 [G5 验收计划](../validation/G5-PLAN.md) 执行。

2026-11-30：用户批准并实施 [0031](../decisions/0031-activity-logs-inline-detection-and-zero-config-kernel.md)。新增左侧“日志”活动流水（最近 500 条、脱敏、分类/级别筛选、清空仅清视图）；移除顶栏“任务/诊断”入口；检测改为来源/节点就地启动、显示进度并可取消，批量检测复用一次内核暂存并逐条推进；修正未取得延迟时显示 `0 ms` 的问题；设置页移除内核路径与核验，随包 `kernels/sing-box.exe` 自动发现，SHA-256、版本、私有临时目录与 Job Object 隔离保持不变。Go production tests 145 项通过，Go vet 通过，前端单测 23 项、TypeScript 检查与生产构建通过。Windows 便携候选已按新二进制重打包，`relayloom.exe` SHA-256 为 `d275681cde8c041d61ed68421f51d137bf6de2ca1b23a3c18a43a360ff8625d1`（2026-11-30）。G5 真机与真实订阅/内核验收仍待执行。

2026-11-30：用户批准并实施 [0032](../decisions/0032-settings-refinement-grouped-logs-and-smooth-probe.md)。设置模型精简为唯一延迟测试地址（`DetectionURL`，默认 gstatic 204）、可关闭的定时刷新（`RefreshMinutes=0`，经运行时 `AutoRefreshDisabled` 兼容旧表 `CHECK`）、可配置的关闭窗口行为（托盘/退出），并新增打开数据目录与查看开源许可。设置页改为居中定宽单列四卡片，左侧“日志/设置”归入“系统”分组。活动日志按操作聚合：检测、配置生成与来源刷新各占一行，支持对象名、耗时与可展开逐项明细；前端日志页改为紧凑折叠列表。检测点击改为 0ms 乐观态与纯 CSS 单环旋转，移除单节点红色禁止符。Go production tests 150 项、Go vet、前端单测 25 项、TypeScript 检查与生产构建通过；Windows 便携候选已按新二进制重打包（摘要见 [G5 验收计划](../validation/G5-PLAN.md) 1.3）。

2026-12-01：用户在产品走查后批准并实施 [0033](../decisions/0033-unified-source-editor-clash-logs-and-custom-probe-targets.md)。代理来源统一为“编辑来源”入口：静态 `text` / `file` / `manual` 来源可按 `sourceId` 批量导入、仅改名、排序与删除，且保持 `Manual=false`；远程 `url` 订阅拒绝原地编辑，只允许改名称与订阅地址。检测指示器改为 16×16 SVG 双关键帧并消除卡片残留焦点框；全站删除/危险操作迁移到居中确认卡片，Drawer 仅保留长列表浏览；日志页改为 Clash Verge 风格浅色双行列表与单行过滤条（含大小写/正则开关与非法正则降级）；延迟测试支持 1..32 项自定义目标，旧 `TestURL` 无损迁移为 `custom-legacy` 目标。Go production tests 154 项、Go vet、前端单测 27 项、TypeScript 检查与生产构建通过；Windows 便携候选已重打包（摘要见 [G5 验收计划](../validation/G5-PLAN.md) 1.4），打包前需先退出正在运行的候选程序。

2026-12-01：用户批准并实施 [0034](../decisions/0034-lifecycle-simplification-templates-geo-and-i18n.md)（Phase 1）。规则集一律公共，移除策略私有规则集及其公共化接口，历史私有集合按公共读取且删除策略不级联；缺失引用以加密 `tombstone_label` 保存原名并经 `ListTombstoneLabels` 暴露，界面不再显示原始 UUID，同名替换只作显式按钮；规则页新增批量删除与合并新建，确认令牌一次性、绑定 `change_seq`、5 分钟过期；移除启动预置写入，路由/DNS 模板只创建策略骨架并附加已有规则集，不再自动创建规则资源；配置私有代理组及公共化保持不变。Go production tests 160 项、Go vet、前端单测 29 项、TypeScript 检查与生产构建通过，Wails 绑定已重新生成。本次未重打包，G5 固定候选仍为 1.4 摘要；正式验收前须从当前源码重打包。Phase 2（GeoIP/GeoSite、Geo 数据 URL、`.rlpack.json`）与 Phase 3（Faction-C 共享字典 i18n）仅记录路线，未实施、未授权。

2026-12-01：用户批准并实施 [0035](../decisions/0035-geo-rules-and-rule-packs.md)（Phase 2）。规则节点新增 `geo` 来源（GeoSite/GeoIP，严格分类代码校验）与按目标区分的远程规则（Mihomo YAML/Text/MRS、sing-box source/binary，MRS 拒绝 `mixed`），历史 `Remote` 保持兼容；设置页新增“Geo 规则源配置”，Geo 地址与 sing-box `{name}.srs` 模板写入运行时设置 JSON（不改变 `schemaVersion = 1`，空值表示不下发），修改后自动触发配置再生成；Mihomo 编译 `GEOSITE`/`GEOIP` 并下发 `geodata-mode`/`geo-auto-update`/`geox-url`，sing-box 将 Geo 展开为远程 `.srs` 规则集，地址缺失报 `TARGET_RULE_INCOMPATIBLE`/`TARGET_DNS_INCOMPATIBLE`，不静默丢弃；新增 `.rlpack.json` v1 规则包与四个按通用/中国大陆分组的内置纯数据包，规则页以“导入规则包”（预览、逐项勾选、自动补齐依赖）和“导出规则包”（单项/批量、剥离工作区 ID 与修订号）取代“恢复默认规则集”，启动仍不写入任何预置资源。Relayloom 不下载、不内置 Geo 数据库。Go production tests 179 项（19 个包）、Go vet、前端单测 38 项、TypeScript 检查与生产构建通过，Wails 绑定已重新生成。Phase 3 全应用 i18n 仍未授权；本次未重打包，G5 固定候选仍为 1.4 摘要。

2026-12-01：用户批准并实施 [0036](../decisions/0036-shared-dictionary-i18n.md)（Phase 3，Faction C 共享字典 i18n）。`locales/parts/*.json` 15 个分片合并为 1838 键的 `zh-CN` / `en-US` 单一词典（`err.*` 423、`diag.*` 448、`activity.*` 53），Go 端 `//go:embed` 内嵌、前端直接 JSON 导入，`node locales/merge.mjs` 校验键集合与占位符集合一致。运行时设置新增 `Language`（`auto` / `zh-CN` / `en-US`），`auto` 按 Windows 显示语言解析，保存后同步托盘菜单并在页面内即时重渲染，不重载、不丢草稿。`Problem` / `FieldIssue` 新增 `messageKey` + `params`（`internal/desktop` 共 398 处 `problemKey`），`ParseRuleFile` 改为结构化 `RuleFileError` 并由 `err.rule.invalidLine|invalidFamily` 渲染行号；诊断全部走 `diag.<CODE>.*`，活动日志写入 `titleKey` / `detailKey` / `labelKey` / `valueKey` 与参数、旧条目按保存文本回退，日志级别在筛选、行内与复制文本中统一。前端页面、弹窗、分栏编辑器与共享辅助模块全部迁入词典，内置规则包按 `pack.id` 展示并在导入时按当前语言命名，`toggleDual` 修正为把 `singbox_*` 共用格式填入 sing-box 一侧，日志与编辑器固定宽度改为最小宽度避免英文截断。`go vet ./...`、`go test -tags production ./...` 189 项（20 个包）、`npm --prefix frontend test` 48 项、`npm --prefix frontend run build`（含 `tsc --noEmit`）及 `pwsh -NoProfile -File scripts/package-windows.ps1`（含 Wails 绑定零 diff 检查）全部通过；Windows 便携候选已重打包（摘要见 [G5 验收计划](../validation/G5-PLAN.md) 1.6）。

2026-12-01 已实施 [0037](../decisions/0037-unified-ruleset-rule-packs-and-single-instance.md)。统一单层规则集及四种来源，提供远程、Geo、离线三个纯规则包，支持同名跳过或创建副本。Windows 单实例唤醒在打开 SQLite 前生效，独立工作区原生测试确认第二进程退出码为 `0`、主窗口从托盘恢复并聚焦。词典合并为 1,760 键。Go vet、15 个测试包的 199 项用例、47 项前端单测、TypeScript、Vite 与隔离 Windows 打包通过，Wails 绑定零 diff。新便携候选已核验，G5 真实客户端及干净 Windows 验收仍待执行。 [候选记录](../validation/G5-PLAN.md#17-2026-12-01-第六次重打包记录0037)

2026-12-01 G5 真机走查暴露 `C2-1/C2-2/C2-4/C3-2/C4-1/C4-2` 缺陷及产品/许可边界问题，用户正式批准 [0038](../decisions/0038-mpl2-kernel-adapters-and-workbench-consolidation.md)：确立 `MPL-2.0` 开源协议、移除随包内核改用按需下载/本地导入的 `sing-box`/`Mihomo`/`Xray-core` 三适配器、并将代理组/规则集/分流/DNS 合并入配置工作台（4 入口架构），已拆解为 `R01`～`R05` 推进重构（见 [计划书](../implementation/PLAN.md)）。

## 下一步

2026-12-03：已完成 **0040 Phase A（决策与追溯）** 文档编制：[0040 决策](../decisions/0040-config-first-ui-and-workspace-policies.md) 与 [0040 UI 与策略规格](../technical-design/0040-UI-AND-POLICY-SPEC.md) 确立 4 组 8 入口配置优先工作台与工作区级 `RuleSet`/`RoutingPolicy`/`DnsPolicy` 所有权，同时保留 0039 配置私有来源/节点/代理组与 0038 `MPL-2.0` 多内核适配器，并同步更新 [PRD v2.2](../requirements/PRD-v2.2.md)、[MVP v2.2](../requirements/MVP-v2.2.md) 与 [计划书](../implementation/PLAN.md)（`0040-B`～`0040-H`）。当前源码、SQLite schema（`v3`）与便携包均未改动，待用户审核批准后再按阶段推进实施；G5 真机验收与 G6 发布仍待独立完成与授权。

2026-12-03 已完成 [0039 配置后端规格](../technical-design/CONFIGURATION-BACKEND-SPEC.md) 全部实施、前端配置工作台与双语词典对齐（1,943 键）、`AC-0039-01`～`07` 验收（含真实 `Mihomo Meta v1.19.34` 换源切换节点与现有 demo 工作区备份/转换/启用），并完成单文件便携包重打包（SHA-256 `087d58f4dccca975d1ed7af829a5907ddcce12b4b83c4a96864635ddf87c7971`）。证据见 [0039 验收证据](../validation/0039-EVIDENCE.md) 与 [计划书](../implementation/PLAN.md)。

2026-12-04：已完成 **0040 Phase B～E**：Design System 与 4 组 8 入口工作台（B/C）、资源与系统页归一（D）、策略领域与 `v3 → v4` 持久化迁移（E）。证据：词典 2243 键、前端单测 75/75、生产构建通过、`go vet -tags production ./...` 0 问题、非 desktop 包全部通过、desktop 67 PASS / 1 SKIP、Wails 绑定零 diff；迁移测试覆盖备份、版本拒绝、v3 合法数据容忍（悬空引用、空上游、长名称）与损坏载荷回滚。复审两轮（修复后 PASS），详见 [计划书](../implementation/PLAN.md) 0040 台账。下一步为 Phase F（分流策略目录与详情页）与 Phase G（DNS 策略），随后 Phase H 全量回归；G5 真机验收与 G6 发布仍待独立授权。

2026-12-04：已完成 **0040 Phase F**（分流策略一级目录与详情页）。目录含搜索/新建/复制/删除（`PolicyUsage` 影响确认）、模式与末尾兜底摘要；详情含策略设置、真实生效顺序（本地/订阅分层与“本地优先”明示）、唯一末尾兜底保护与引用配置。校验与后端 `ValidateRoutingPolicy` / `validateDormantRoutingLayer` 对齐：名称/规则名按 UTF-8 字节 160、replace 空本地层 Final、overlay 非法本地 Final 显式修复、follow dormant 层、Final 不得携带规则集；删除/复制经草稿守卫。证据：词典 2309 键、前端单测 87/87（`phaseFViewModels.test.mjs` 12 项）、生产构建通过；独立复审两轮（第一轮 D1–D6 修复后第二轮 PASS）。复审遗留轻微项已记入 [计划书](../implementation/PLAN.md)。下一步 Phase G（DNS 策略），随后 Phase H 全量回归。

2026-12-04：已完成 **0040 Phase G**（DNS 策略一级目录与详情页）。目录展示名称、模式（follow/local）、引用配置数、默认解析器、解析器数、域名匹配数，支持搜索/新建/复制/删除与影响确认；详情含五大区块，follow 只读、`follow ↔ local` 显式确认（覆盖休眠本地层时文案明示），切换 local 时以上游定义克隆并重映射默认/引导/匹配 ID。校验与 `ValidateDnsPolicy` / `validateDNSLayer` 对齐：名称字节上限、解析器/匹配上限、地址协议与 path/端口/zone/userinfo/域名边界、引导环、默认解析器、匹配规则集存在且适用、历史悬空引用按 `prevMatches` 精确容错。证据：词典 2362 键、前端单测 109/109（`phaseGDnsViewModels.test.mjs` 22 项）、生产构建通过；独立复审 PASS，并在聚焦确认中关闭 G-1～G-4 与三项地址边界问题。下一步 Phase H 全量回归与手工走查。

2026-12-04：**0040 Phase H 自动化回归完成**。`node locales/merge.mjs --check`（2362 键）、`npm --prefix frontend test`（109/109）、`npm --prefix frontend run build`、`go vet -tags production ./...`（0 问题）、非 desktop 全包通过、`internal/desktop` 仓库内预编译二进制 68 PASS / 1 SKIP、Wails 绑定重新生成零 diff；三项 0040-E 遗留测试（迁移部分写入回滚、`PolicyName` 中间 rune 截断、共享策略双配置再生成与诊断）已补齐并经独立复审 PASS。`go test ./...` 直接执行 desktop 二进制仍被本机安全软件拦截（`Access is denied`），按 `go test -c` + 仓库内 `TMP`/`TEMP` 运行。**尚未完成**：1440/1024/640/390 视口手工走查；重打包与 G5 证据刷新需用户单独授权；未提交、未推送。

2026-12-04：**架构清理与重构（R1～R6，Batch 1～4B）全部完成**。依据 `local-review/architecture-remediation-plan.md` 完成：高危止血与死代码清理（R1）、统一结构化领域校验 `ValidationIssue` 与确定性 `Connection` 指纹（R2）、重建 `application` 用例层并削薄 `desktop` 剥离 `delivery`/`platform` 基础设施（R3）、抽象 `TargetCompiler` 并消除 `adapters` 横向依赖及收口 `sqlite` 19 张表 DDL（R4）、拆分前端巨型页面与引入 `RuleSet.builtinKey`（R5）、收拢 `desktop.OpenHost` 宿主装配与补齐 5 项 Go 分层依赖测试及前端静态门禁（R6），仓库内 `.tmp`/`.tmp_test` 已清理。协调侧验证通过：`node locales/merge.mjs --check`（2272 键）、`npm --prefix frontend test`（113/113）、`npm --prefix frontend run build`、`go vet -tags production ./...`、`go test -v ./internal/architecture/...`（5/5）、非 desktop Go 全包 `226 passed in 25 packages`、`cmd/relayloom` 零 `infrastructure` 导入；Worker 原生终端预编译 `internal/desktop` 全量 PASS（本机 `wails3` 未安装未重跑绑定生成）。**尚未完成**：1440/1024/640/390 视口手工走查、真实外网与打包/G5 证据刷新、Git 提交与 G6 发布（均待用户单独授权）。

按 [G5 验收计划](../validation/G5-PLAN.md) 与走查清单继续完成剩余人工/真实外网场景项后，形成 G5 闭合决策；G6 发布及合入/推送另行授权。

## 历史阶段状态（2026-11-26）

更新于 2026-11-26 · [PRD v2.1](../requirements/PRD.md) · [MVP v2.1](../requirements/MVP.md) · [决策 0010](../decisions/0010-new-project-baseline.md) · [0011](../decisions/0011-rename-everything-to-relayloom.md)

| 阶段 | 状态 | 门禁与证据 |
|---|---|---|
| 项目基线 | 已完成 | 新仓库独立建立（`2026-11-26_Relayloom`），旧仓库归档只读；继承代码与 0001–0009 决策，见[0010](../decisions/0010-new-project-baseline.md)。旧名称与技术标识已全部替换为 Relayloom，见[0011](../decisions/0011-rename-everything-to-relayloom.md)。 |
| 数据层与启动安全 | 已完成 | 状态事务、实例锁、密钥盒与[启动预检](../technical-design/startup-preflight.md)齐备；`backend/tests/test_i01_preflight.py` 覆盖 6 类拒绝条件。 |
| 对象与引用 | 已完成派生层 | `backend/src/relayloom/core/references.py` 从状态派生对象与引用；被引用的来源与策略版本禁止删除（409 `SOURCE_IN_USE` / `CONFIG_IN_USE`）。 |
| 订阅刷新语义 | 规则已定，实现待核对 | 只按成功获取的最新列表更新节点；整份解析为零视为未获取、保留旧数据；不判定节点可用性；来源与配置不自动改动；变化提示但不断。见 [PRD](../requirements/PRD.md) §4.1 与 [0012](../decisions/0012-subscription-refresh-and-lifetime.md)。 |
| 工作台手动连通测试 | 未实现 | 需先定“测试是否改变任何状态”（TBD-14 / 门禁 C-07）。 |
| 刷新变化提示 | 未实现 | 需要提示，不阻断生成；呈现形式待定（TBD-13）。 |
| 桌面界面 | 原型已验收，实现待推进 | 布局 A 与 [Relayloom 基线](../../DESIGN.md)。 |
| 平台与性能 | 已签核 | Windows x64 首发，macOS/Linux 后续；候选与待验证项见[支持矩阵](../technical-design/support-matrix.md)。 |
| 测试与发布 | 后端回归可用 | `backend/tests` 全量通过（详见下文）；桌面 `typecheck`/`build`/`contract:check` 通过。发布需另行授权。 |

现有实现不因文档更新而自动改变；未执行验收的项目不标为通过。

## 历史回归基线（Python 后端与 Electron 桌面）

- 后端全量复跑 **380 passed，1 warning**（2026-11-28）。已修正文档迁移后的契约副本路径。 [复跑证据](../technical-design/G3-02-validation-results.md)
- 桌面：`npm --prefix desktop run typecheck`、`npm run build`、`npm run contract:check` 均通过（2026-11-26）。
- 契约：`backend/tests/test_contract.py` 校验 `contracts/openapi.yaml` 与实现一致。
- 遗留警告：Starlette 测试客户端引用 `anyio.abc.BlockingPortal` 弃用别名，属上游问题。

## 生命周期管理历史（2026-11-27）

本节保留当时的阶段管理记录，上表保留原功能进度与证据。当时处于 G1 复核 / G2 产品设计收尾，正式门禁结论见 [GATES](GATES.md)，阶段定义见 [LIFECYCLE](LIFECYCLE.md)。P1 代码实施暂停至适用门禁批准；不重复已确认需求和既有回归。

## G1 需求复核进展（2026-11-27）

已确认定位、资源/策略/配置三层方向、PP-01/02/03/04/08；见 [0014](../decisions/0014-resource-policy-config-separation.md) 与 [PRD v2.2 修订草案](../requirements/PRD-v2.2-draft.md)。本轮 PP-05 与 PP-07 检测核心边界已确认，见 [0015](../decisions/0015-failure-protection-and-research-pause.md)。上下游公开生态调研正文已汇合，见 [综合](../research/G1-SYNTHESIS.md)；真实授权样本、详细证据包归档和实际运行验收待补。PP-06/07 核心产品需求已确认，见 [0016](../decisions/0016-source-entry-node-and-compatibility.md)。下一轮直接从 PP-09 引用与复制边界开始，再讨论对象生命周期及配置/交付边界，整体重审 PRD 和 MVP。G1 未关闭；G2/G3 与 P1 实施不启动。旧功能状态表和测试记录仍为原基线证据，不视为新版验收。

## G1 完整候选已编制（2026-11-27）

PP-09～14 逐项确认完毕，见 [0017](../decisions/0017-lifecycle-policy-configuration-delivery.md)。[PRD v2.2](../requirements/PRD-v2.2.md) 和 [MVP v2.2](../requirements/MVP-v2.2.md) 已整合完整需求、首版范围、24 项候选验收及 7 项专项实施条件；DNS 方案 B 明确确认，其余首版细节按授权自主裁定。当前下一步为用户整体审核，不重复逐项 MVP 讨论。兼容实测与原始研究证据包待补，旧回归不等于新版验收。G1 未关闭，G2/G3/P1 不启动；v2.1 批准正文保留，未经批准不正式替代。

## G1 冻结前整体审核（2026-11-27）

已完成 [冻结前审核与批准材料](../requirements/G1-FREEZE-REVIEW.md)：未发现需要重议 PP-01～14 的重大方向冲突；候选补正及验收检查点待整体批准并合并正文。24 项 AC 未执行、C-01～07 未关闭，研究原件与实测仍待补。G1 未关闭，未进入 G2/G3/P1，保留既有未提交文档成果。

## G3 技术方向批准与初版候选规格（2026-11-28，本轮验证前的记录）
[0024](../decisions/0024-g3-architecture-approval.md) 记录用户正式批准六项技术方向。G3-01～07 候选材料已编制，T02/T03 部分实测通过，详见 [技术设计](../technical-design/README.md)、[整体审核](../technical-design/G3-07-freeze-review.md)。C-01～07 未关闭，G3 总门禁仍开放；24 AC 未执行。不启动 G4。现场 HEAD 0987e87，既有未提交成果保留。
