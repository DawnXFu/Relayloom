# 工程开发计划

0040 UI 架构与工作区策略恢复的正式决策与技术规格见 [0040 决策](../decisions/0040-config-first-ui-and-workspace-policies.md) 与 [0040 UI 与策略规格](../technical-design/0040-UI-AND-POLICY-SPEC.md)。以下 `0040-B`～`0040-H` 待用户审核 Phase A 后按依赖领项执行。

## 0040 UI 架构与工作区策略重建台账

| 项 | 状态 | 范围与核心交付 | 依赖 | 关联 AC | 证据 |
|---|---|---|---|---|---|
| **0040-A** | [x] 已通过审核 | Phase A 决策与追溯：[0040 决策](../decisions/0040-config-first-ui-and-workspace-policies.md)、[0040 UI 与策略规格](../technical-design/0040-UI-AND-POLICY-SPEC.md)、PRD/MVP 修订条款、`PLAN.md` 台账与需求到 AC 追溯矩阵 | 无 | `AC-0040-01`～`08`（追溯就绪） | [0040 规格](../technical-design/0040-UI-AND-POLICY-SPEC.md#4-需求追溯矩阵与验收清单) · 独立复审 PASS |
| **0040-B** | [x] 已通过审核 | Design System 固化：`ui/foundation`（语义 Token 与 Ant Design 映射）、`ui/primitives`、`ui/patterns`（含 `PageTitle`/`PageToolbar`/`SectionGroup`/`ObjectCard`/`ObjectRow`/`ResourceLink`）、拆分 `CardList.tsx`/`workbench.tsx`/`style.css`、组件用法目录页 | `0040-A` | `AC-0040-01` | `node locales/merge.mjs --check`（2034 键）、`npm --prefix frontend test`（58/58）、`npm --prefix frontend run build` 通过；独立审核 PASS |
| **0040-C** | [x] 已通过审核 | Shell、4 组 8 入口导航与配置页重建：`PageId`/`NavigationIntent`/`returnTo`、配置总览平等卡片网格（无 Hero/底部交付表/分段筛选）、配置详情双组结构（等高来源/代理组卡、集中单行“更改配置组成”、右下 `ResourceLink`、交付与诊断） | `0040-B` | `AC-0040-02` | `node locales/merge.mjs --check`（2120 键）、`npm --prefix frontend test`（66/66）、`npm --prefix frontend run build` 通过；独立审核 PASS |
| **0040-D** | [x] 已通过审核 | 资源与系统页按模板归一：`sources`（按配置分组、三分离节点卡与就地检测）、`groups`（按配置分组私有组）、`rulesets`（目录与编辑器，保持 0039 v3 归属口径）、`logs` 与 `settings` | `0040-C` | `AC-0040-03` | `node locales/merge.mjs --check`（2170 键）、`npm --prefix frontend test`（72/72）、`npm --prefix frontend run build` 通过；独立审核 PASS |
| **0040-E** | [x] 已通过审核 | 策略领域与持久化落地：`RoutingPolicy` / `DnsPolicy` / 公共 `RuleSet` Go 领域模型、`Configuration` 引用与 `categoryBindings` / `resolverOutboundBindings`、SQLite `v3 → v4` 原子迁移与回滚、`PolicyService` / `ConfigService` 绑定与 Wails 重生成 | `0040-A`（可与 `0040-B/C` 并行，接线前需完成） | `AC-0040-04`、`AC-0040-07` | `node locales/merge.mjs --check`（2243 键）、`npm --prefix frontend test`（75/75）、`npm --prefix frontend run build` 通过、`go vet -tags production ./...` 0 问题、非 desktop 包全部通过、desktop 67 PASS / 1 SKIP、Wails 绑定零 diff；v3→v4 迁移 9 项测试（空库+备份、版本拒绝并保留字节、双层/冲突、禁用 DNS、v3 合法悬空引用/空上游/长名称容忍、损坏载荷回滚）；sing-box 零路由与路由刷新诊断对齐；独立复审两轮（修复后 PASS） |
| **0040-F** | [x] 已通过审核 | 分流策略一级目录与详情页：搜索/新建/复制/删除（`PolicyUsage` 影响确认与缺失引用诊断）、真实生效顺序、本地叠加优先顺序明示、唯一末尾兜底保护、`returnTo` 返回配置 | `0040-C`、`0040-E` | `AC-0040-05`、`AC-0040-07` | `node locales/merge.mjs --check`（2309 键）、`npm --prefix frontend test`（87/87，含 `phaseFViewModels.test.mjs` 12 项纯函数用例）、`npm --prefix frontend run build` 通过；名称/规则名按 UTF-8 字节 160 校验、复制预检与后端 `validSourceName` 对齐、replace 空本地层 Final、overlay 非法本地 Final 显式修复、follow dormant 层校验、删除/复制经草稿守卫并与后端 `ValidateRoutingPolicy` / `validateDormantRoutingLayer` 对齐；后端端点沿用 0040-E 的 `PolicyService` 测试；独立复审两轮（D1–D6 修复后 PASS） |
| **0040-G** | [x] 已通过审核 | DNS 策略一级目录与详情页：搜索/新建/复制/删除、`follow` 只读保护与显式切换 `local`、默认解析器/解析器/引导循环/域名匹配编辑、`returnTo` 返回配置 | `0040-C`、`0040-E` | `AC-0040-06`、`AC-0040-07` | `node locales/merge.mjs --check`（2362 键）、`npm --prefix frontend test`（109/109，含 `phaseGDnsViewModels.test.mjs` 22 项纯函数用例）、`npm --prefix frontend run build` 通过；目录六字段与五大区块齐全，follow 只读、`follow ↔ local` 显式确认（本地覆盖文案明示）、克隆重映射 default/bootstrap/match；校验与 `ValidateDnsPolicy` / `validateDNSLayer` 对齐（名称字节、解析器/匹配上限、地址协议与 path/port/zone/userinfo、域名 ASCII/尾点/前导零 IPv4、引导环、默认解析器、匹配规则集存在且适用、`prior` 同层精确容错）；删除/复制经草稿守卫，`returnTo`/`configScopeId` 与 Phase F 一致；独立复审 PASS + 聚焦确认（G-1～G-4 及三项地址边界修复） |
| **0040-H** | [ ] 自动化回归完成 | 整体验收与回归：`node locales/merge.mjs --check`、`npm --prefix frontend test`、`npm --prefix frontend run build`、`go vet ./...`、`go test -tags production ./...`、Wails 绑定零 diff；如获授权则重打包并刷新 G5 证据 | `0040-D`、`0040-F`、`0040-G` | `AC-0040-08`、`M-AC-01`～`24` | 2026-12-04 自动化回归：`node locales/merge.mjs --check`（2362 键）、`npm --prefix frontend test`（109/109）、`npm --prefix frontend run build`、`go vet -tags production ./...`（0 问题）、非 desktop 全包通过、`internal/desktop` 仓库内预编译二进制 68 PASS / 1 SKIP、Wails 绑定零 diff；三项 0040-E 遗留测试已补齐并经独立复审 PASS。`go test ./...` 直接执行 desktop 二进制仍被本机安全软件拦截（`Access is denied`），改用 `go test -c` + 仓库内 `TMP`/`TEMP` 运行。**未完成**：1440/1024/640/390 视口手工走查；重打包与 G5 证据刷新需用户单独授权 |

0040-E 复审建议的测试补强已在 `0040-H` 补齐（2026-12-04，独立复审 PASS）：`TestV3ToV4MigrationRollsBackAfterPartialWrites`（部分写入后外键失败，断言 v3 状态字节不变、无 v4 残留、备份一致）、`TestPolicyNameTruncatesAtRuneBoundary`（11 个子用例，覆盖 2/3/4 字节 rune 中间截断）、`Test0040SharedPolicyRefreshAndDiagnosticsForBothConfigurations`（同一策略被两配置引用时的刷新、修订、引用与双配置诊断）。

0040-F 复审遗留的轻微项（不阻断，纳入 `0040-H` 走查）：策略名按 trim 后字节校验已随复审补正；`validRuleName` 对 `\r\n\x00` 的拒绝未镜像（单行输入不可达）、overlay 非法 Final / replace 隐藏订阅层的校验序号可能与可见行号差 1、删除影响请求在途时编辑器未随 `action.busy` 禁用（极窄的二次守卫窗口）。

0040-G 复审遗留的轻微项（不阻断，纳入 `0040-H` 走查）：`validRuleName` 对 `\r\n\x00` 的拒绝未镜像（单行输入不可达）；`ruleSetsQuery.error` 未在详情页展示；目录行在 `action.busy` 时仍可进入；DNS 页跨 feature 复用 routing 的用量映射（建议后续下沉共享模块）；`local` 模式休眠订阅层仅 `matches > 1000` 的上限未镜像；`follow → local` 在显式确认后以订阅定义覆盖休眠本地层属有意行为（确认文案已明示）。

## 架构清理与重构台账（2026-12-04）

依据本地审查修复计划（`local-review/architecture-remediation-plan.md`，`R1`～`R6` 共 20 项），经 Orca 编排 Run `run_271aeaaae33b` 串行执行完成 Batch 1～4B：

| 批次 | 状态 | 范围与核心交付 | 依赖 | 证据 |
|---|---|---|---|---|
| **Batch 1（R1）** | [x] 已完成 | `ConfigService.configuration()` 区分 `RESOURCE_READ_FAILED` 与 `NOT_FOUND` 并补 `ConfigurationByID`；`ImportRulePack` 单事务原子导入（`ImportRuleSets`）；`PolicyService.pending` 惰性过期与上限淘汰；`packs_windows.go` 走 `openSelectedFile` 安全校验并统一 `FileHandles`；集中 `shared/queryKeys.ts` 与按域失效；清理 5 个前端死文件及 `.rl-catalog-*` 死样式 | `0040-H` | `node locales/merge.mjs --check`（2362 键）、`npm --prefix frontend test`（109/109）、`go vet -tags production ./...`、`go test ./internal/architecture/...` 通过 |
| **Batch 2（R2 + R4-03/04）** | [x] 已完成 | 删除剩余 3 个零引用前端旧文件（`ConfigGroupsTab`/`ConfigSourcesTab`/`Diagnostics`）；统一 `ValidationIssue`/`ValidationResult` 与逐字段 `FieldIssue`；实现 `Connection.Equal`/`canonicalBytes` 替换 `reflect.DeepEqual`；显式容错选项替代 `prior`；切断 `kernel`/`sqlite` 对 `application` 反向依赖并将 `DetectionGate` 收归工作区；收口 19 张表 DDL 至 `schema.go` 并拆出 6 个窄仓储，纯 SQL/JSON 文件去 `_windows.go` | Batch 1 | `node locales/merge.mjs --check`（2377 键）、`npm --prefix frontend test`（109/109）、`go vet`、`go test ./internal/architecture/...`、`go list ./internal/infrastructure/...` 零 `application` 依赖 |
| **Batch 3A（R4-01/02 + R3-01/02）** | [x] 已完成 | 定义 `TargetCompiler` 与 `CompilerRegistry` 消除生成格式 `switch`；共享协议校验下沉 `domain/protocol`、URI 编解码下沉 `domain/uriwire`，消除 `sourceinput`/`targetconfig`/`targeturi` 横向依赖与 `targeturi` `reflect`；`probe` 改用 `BuildConfigMap`；新建 `application` 用例层（`packs`/`policies`/`configurations`/`sources`/`generation`），`desktop` 跨服务自建实例归零，拆分 `assembleMihomo`（<=71 行），`GeoSettings.Validate()` 改返语义码 | Batch 2 | `node locales/merge.mjs --check`（2377 键）、`npm --prefix frontend test`（109/109）、`go vet`、`go test ./internal/architecture/...`、`go list ./internal/adapters/...` 横向依赖已消除 |
| **Batch 3B（R3-03/04/05）** | [x] 已完成 | 提取 `infrastructure/delivery`（HTTP 订阅服务器）与 `infrastructure/platform`（Win32/ACL/原子写/进程 helper）；`desktop` 生产代码消除 `database/sql`/`net/http`/`os/exec`/`unsafe`/`x/sys/windows` 导入；`probe` 通过 `Stager` 解耦 `kernel`；订阅读取独立快照锁、`backgroundServices` 显式协调、统一 `SourceService` 锁与 `PlanRefresh` 下沉；`desktop` 函数 <=77 行；`errors.go` 统一映射并清理 39 个重复语言键 | Batch 3A | `node locales/merge.mjs --check`（2270 键）、`npm --prefix frontend test`（109/109）、`go vet`、`go test -v ./internal/architecture/...`（3/3）、`go list ./internal/desktop ./internal/adapters/...` 越层导入清零 |
| **Batch 4A（R5）** | [x] 已完成 | 提取 `useVersionedDraft`/`useImpactConfirm`/`useServiceMutation` 与 `PolicyCatalogShell`/`CopyPolicyModal`；拆分 `DnsPoliciesPage`（1373→393）、`RoutingPoliciesPage`（1060→393）、`CompositionDetailPage`（1007→341）、`SourcesPage`（820→378）；移除 `relayloom:navigate` 与裸 `sessionStorage`；统一 `DetailModal`/`PickerModal`/`ConfirmImpactModal`；新增不可变 `RuleSet.builtinKey`；拆分 `features.css` 并移除全局 `.ant-select-dropdown` 覆盖 | Batch 3B | `node locales/merge.mjs --check`（2272 键）、`npm --prefix frontend test`（109/109）、`npm --prefix frontend run build`、`go vet`、`go test ./internal/architecture/...`（3/3） |
| **Batch 4B（R6 + 清理）** | [x] 已完成 | 新增 `desktop.OpenHost`（[host.go](../../internal/desktop/host.go)）封装 SQLite、WebViewProfile、9 事件与 5 服务；`cmd/relayloom/main.go` 剥离 `sqlite`/`kernel` 直接导入；`bridge_windows.go` 钉死 Wails `0/10/0` 契约并扩充测试；`watchDesktopActivation` 增加错误回调并补单测；扩展 [dependencies_test.go](../../internal/architecture/dependencies_test.go) 为 5 项全分层门禁（含 `os`/`io/fs`、`infrastructure`、`adapters` 白名单、`desktop`、`cmd/relayloom`）；新增 [architectureGates.test.mjs](../../frontend/tests/architectureGates.test.mjs)；清理 `.tmp`/`.tmp_test` | Batch 4A | 协调侧全量复核通过（2026-12-04）：`node locales/merge.mjs --check`（2272 键）、`npm --prefix frontend test`（113/113）、`npm --prefix frontend run build`（`tsc --noEmit` + Vite）、`go vet -tags production ./...`（0 问题）、`go test -v ./internal/architecture/...`（5/5）、非 desktop Go 包 `226 passed in 25 packages`、`go list ./cmd/relayloom` 零 `infrastructure` 导入；Worker 侧原生环境预编译运行 `internal/desktop` 全量 PASS（协调侧受沙盒网络隔离影响，预编译二进制回环测试被沙盒拦截 17 项、其余 53 PASS / 1 SKIP）；`wails3` 本机未安装未重跑生成 |

0039 的工作顺序、实施工项与验收证据见 [配置后端规格](../technical-design/CONFIGURATION-BACKEND-SPEC.md) 与 [0039 验收证据](../validation/0039-EVIDENCE.md)。

## 0039 配置后端实施与验收台账（已完成）

| 项 | 状态 | 范围与核心交付 | 证据 |
|---|---|---|---|
| **0039-01** | [x] | 配置私有快照（`ConfigurationSnapshot`）、对象身份边界、Mihomo 完整 YAML 拆分/提供者抓取解析（`internal/adapters/sourceinput/mihomo*.go`）与事务原子导入（`ImportConfiguration`）、分层树定位（`GetConfigurationTree`） | [0039-EVIDENCE AC-01](../validation/0039-EVIDENCE.md#ac-0039-01--完整配置导入树定位与原子回滚) · [端到端测试](../../internal/desktop/configuration_0039_windows_test.go) |
| **0039-02** | [x] | 无指纹去重独立创建、配置内节点链接/规则集手动导入（`ImportNodeLinks` / `ImportRuleSet`）及 `Copy` 配置内全套 ID 重接 | [0039-EVIDENCE AC-02](../validation/0039-EVIDENCE.md#ac-0039-02--独立创建无去重配置内人工导入与副本重接) · [端到端测试](../../internal/desktop/configuration_0039_windows_test.go) |
| **0039-03** | [x] | 配置级运行时写锁（`CONFIGURATION_UPDATING`）覆盖全部配置写入口、不破坏确认令牌、工作区恢复代次拦截（`WORKSPACE_CHANGED` / `SOURCE_REQUEST_CANCELLED`）与失败保留旧版本 | [0039-EVIDENCE AC-03](../validation/0039-EVIDENCE.md#ac-0039-03--配置写锁隔离工作区代次拦截与失败保底) · [端到端测试](../../internal/desktop/configuration_0039_windows_test.go) |
| **0039-04** | [x] | 上游 ID 匹配、唯一指纹回退、歧义分配新身份、删除抑制（`Suppressed`）、手动接管成员粘滞失效与显式 `Reselect` 恢复、唯一匹配才解除抑制（含本地 YAML 配置的 HTTP 提供者恢复） | [0039-EVIDENCE AC-04](../validation/0039-EVIDENCE.md#ac-0039-04--节点身份匹配抑制粘滞失效与恢复管理) · [刷新领域单测](../../internal/domain/resources/configuration_refresh_test.go) |
| **0039-05** | [x] | 人工分流叠加（`routing-overlay`）优先于订阅且唯一末尾兜底、全量替换（`routing-replace`）、DNS 跟随/人工覆盖、必需出口失效阻断生成且不改走 `DIRECT` | [0039-EVIDENCE AC-05](../validation/0039-EVIDENCE.md#ac-0039-05--本地分流叠替dns-分层与缺口禁直连) · [端到端测试](../../internal/desktop/configuration_0039_windows_test.go) |
| **0039-06** | [x] | 更换节点来源保留代理组 ID、分流绑定与本机订阅地址，单目标不兼容隔离，真实 Mihomo v1.19.34 客户端切换组内节点并路由验证；前端配置工作台、Wails 绑定与 1,943 键双语词典修复及重打包 | [0039-EVIDENCE AC-06](../validation/0039-EVIDENCE.md#ac-0039-06--更换来源与真实-mihomo-选点) · [Mihomo 实时测试](../../internal/desktop/configuration_mihomo_live_windows_test.go) |
| **0039-07** | [x] | 实际 `%LOCALAPPDATA%\Relayloom-v2` 持锁备份（SHA-256 `9d2724...`）、独立副本转换（schema 1 → 3）、全部旧对象去向登记、实际工作区启用（SHA-256 `f06619...`）与 `OpenWorkspace` 回读及回退校验 | [0039-EVIDENCE AC-07](../validation/0039-EVIDENCE.md#ac-0039-07--现有-demo-备份转换与实际工作区启用) · [转换器](../../cmd/relayloom-demo-convert/main_windows.go) |

G4 已于 2026-11-29 正式闭合。2026-12-01 用户在 G5 走查后批准 [0038](../decisions/0038-mpl2-kernel-adapters-and-workbench-consolidation.md) 架构收敛与多内核检测适配器重构，按 `R01`～`R05` 分阶段以 TDD 推进，完成后重新进入 G5 真机验收。 [闭合记录 0027](../decisions/0027-g4-freeze-closure.md) · [G5 验收计划](../validation/G5-PLAN.md)

## 0038 架构收敛与 Issue 拆解（已完成实施与自动化回归）

| Issue | 阶段 | 范围与核心交付 | 依赖 | 关联需求 / AC |
|---|---|---|---|---|
| **R01** | Phase A · [x] | 确立根目录 `MPL-2.0` `LICENSE`；实现 `kernel.Manager`（`sing-box` / `Mihomo` / `Xray-core` 官方清单流式下载+SHA-256/版本校验安装、本地 `.exe` 导入放行、卸载切换、`KernelGate`+ACL+Job Object）；重构 `scripts/package-windows.ps1` 移除随包内核 | 无 | WS-08、DET-03、M-12/13、M-AC-15/18/19/24 |
| **R02** | Phase A · [x] | 实现 `probe.Adapter` 接缝及三适配器（`singbox` / `mihomo` / `xray`），支持 `Supports(Connection)` 前置协议检查与不兼容提示（`PROBE_KERNEL_UNSUPPORTED_PROTOCOL`），并在桌面 `WorkspaceService`/`TasksService` 暴露内核管理与安装进度事件 | R01 | DET-01～04、M-13、M-AC-18/19 |
| **R03** | Phase B · [x] | 领域与 SQLite 收敛为 `Source` + 自包含 `Configuration`（内嵌 `Groups[]`、`RuleSets[]`、分流规则+出口绑定合一、`DNS`、复制配置、`.rlpack.json` 配置内导入/导出）；更新三目标编译器与调度器；删除废弃策略/公共组/墓碑表与多余 Wails Service（7→4） | 无（接口需对接 R01/R02） | COL-01/02、RS-01～06、POL-01～10、DNS-01～06、CFG-01～08、M-03～10 |
| **R04** | Phase C · [x] | 重构前端为 4 页极简导航（配置 / 来源 / 日志 / 设置）与配置详情 4 页签工作台；新增设置页内核管理卡片与测速前置安装引导；修复 `C2-1`（缺失提示）、`C2-2`（WebView2 `<Select>` 下拉）、`C3-2`（单节点停止检测）、`C4-1`（规则包按钮不换行）；同步双语词典 `locales/merge.mjs`（1,850 键） | R02、R03 | M-03～14、G5 走查修复 |
| **R05** | Phase D · [x] | 全量自动化回归通过：`node locales/merge.mjs --check`（1,850 键）、`npm --prefix frontend test`（51/51）、`npm --prefix frontend run build`、`go vet -tags production ./...`、`go test -count=1 -tags production ./...`（全包含 `internal/desktop` 与架构检查通过）、`scripts/package-windows.ps1`（Wails 绑定零 diff，单文件便携 EXE `29,671,936 B`） | R01～R04 | M-AC-01～24 |

## G5 候选代码整理

- [x] 来源编辑（SRC-01～06，M-AC-01/02/12/16）。分离节点查询、URI 列表解析、快照存储和编辑操作。批量导入、替换与排序共用版本冲突处理、原子快照提交及提交后通知。`go test -mod=readonly -tags production ./internal/desktop ./cmd/relayloom` 通过。
- [x] 检测执行（DET-01～04，M-AC-18/19）。将任务队列、执行、结果查询和活动日志各自归位。检测内核按批暂存，每项仅报告一次，批次级故障保留为任务原因。`go test -mod=readonly -tags production ./internal/adapters/probe ./internal/desktop ./cmd/relayloom` 通过。
- [x] 桌面前端（SRC-01/03、RS-01～06、POL-01/02、DNS-01/02、DET-01，M-AC-01/04/05/18/21/23）。拆分来源、规则和策略页面的编辑器。节点删除共用影响预览，分流与 DNS 共用可引用规则集的筛选，来源检测的待处理状态与任务请求集中管理。前端 27 项单测、TypeScript 未使用项检查与生产构建通过。全量 Go 生产回归 154 项，Go vet 通过。
- [x] 单层规则集、纯规则包及 Windows 单实例（RS-01～06、M-04/M-05、M-AC-04/05/21/23/24）。完成三包校验、同名导入、启动唤醒及中英文界面回归。Go 生产测试 199 项、前端单测 47 项和便携打包通过。 [0037 验证](../decisions/0037-unified-ruleset-rule-packs-and-single-instance.md#6-实施与验证2026-12-01)

## G4 执行台账

- 2026-11-29 · [0026](../decisions/0026-single-detection-kernel-and-surface-simplification.md) 批准单一检测内核、方案 A、接口收敛与所有权/引用图。对应 I12～I18、M-AC-01/12 等。 [开发证据](I18.md)

2026-11-28 · 用户已批准关闭 G3 并启动 G4。I02～I18 按工作包依赖推进。I16 接入真实对端前须完成内核放行。完整目标生成采用单独的 Go 校验路径。 [0025](../decisions/0025-g3-freeze-g4-authorization.md) · [工作包与 AC](../technical-design/G3-06-implementation-test-plan.md) · [专项分工](../technical-design/G3-07-freeze-review.md) · [内核使用边界](../technical-design/dependency-baseline.md)

- [x] I01 · 工程骨架、CI、工具链锁、分层依赖测试及 G2 通用组件。WS-05/08，M-AC-15/24。 [开发证据](I01.md)
- [x] I02 · 本地工作区、数据库事务、密钥、ACL、备份恢复和启动保护。WS-01/02/04/08，M-AC-10/12/13/24。 [开发证据](I02.md)
- [x] I03 · 类型化桌面接口、事件及诊断、原生文件 handle、前端查询与草稿。WS-03～06、PUB-07，M-AC-12/13/24。 [开发证据](I03.md)
- [x] I04 · 输入识别、逐条解析、保真矩阵、请求身份与元信息、原始记录。SRC-01～06，M-AC-01/02/15/16。 [开发证据](I04.md)
- [x] I05 · 多入口独立刷新、关联及稳定身份、缺失诊断、定时与变更通知。SRC-04～09，M-AC-02/11/16/17。 [开发证据](I05.md)（0030 起来源与入口改为 1:1，多入口回归替换为多来源隔离回归）
- [x] I06 · 代理组、动态范围及所有权图、循环检查、复制、公共化与删除。COL-01/02、LIFE-01～06、POL-05～07，M-AC-03/06/12/20/22。 [开发证据](I06.md)
- [x] I07 · 规则集节点、远程定义、OR 嵌套、许可及规则库。RS-01～06，M-AC-04/05/20/23。 [开发证据](I07.md)
- [x] I08 · 分流策略、分类身份与兜底。POL-01～04/08～10，M-AC-05/06/21。 [开发证据](I08.md)
- [x] I09 · DNS 策略、解析器和逻辑出口。DNS-01～06，M-AC-23。 [开发证据](I09.md)
- [x] I10 · 配置资源范围、私有组、策略引用与出口绑定、目标生命周期。依赖 I06/I08/I09。CFG-01～08，M-AC-06/07/08/11/20～23。 [开发证据](I10.md)
- [x] I11 · 目标 IR、兼容预检、连接选择与 URI/Base64 适配。依赖 I04/I05/I10。SRC-09、GEN-01～07，M-AC-07/09/15/17/22。 [开发证据](I11.md)
- [x] I12 · Mihomo 完整配置适配器与合成验证。依赖 I07/I08/I09/I11。 [开发证据](I12-I13.md)
- [x] I13 · sing-box 完整配置适配器与合成验证。依赖 I07/I08/I09/I11。 [开发证据](I12-I13.md)
- [x] I14 · 自动生成调度、原子最近有效产物及失败恢复。依赖 I02/I05/I10～I13。 [开发证据](I14.md)
- [x] I15 · 本机订阅与文件交付。依赖 I03/I14。 [开发证据](I15.md)
- [x] I16 · 独立检测与隔离。依赖 I03/I05。 [开发证据](I16.md)
- [x] I17 · G2 页面逐域集成。按域依赖 I03/I05～I16。 [开发证据](I17.md)
- [x] I18 · 开发回归、安装候选与交接。依赖 I01～I17。 [开发证据](I18.md) · [许可清单](I18-licenses.md)

## 历史实施记录

更新于 2026-11-26 · 基线见[决策 0010](../decisions/0010-new-project-baseline.md)，阶段见[状态](../governance/STATUS.md)

本文件保留旧实施计划及历史证据；G1 v2.2 已冻结，但新版计划须经 G2/G3 批准后重审，以下旧任务不可直接领项。已完成项只作基线，不再重复勾选；未完成项按依赖排列，完成后在本文件补证据链接。需求见 [PRD v2.2](../requirements/PRD-v2.2.md)，首版范围见 [MVP v2.2](../requirements/MVP-v2.2.md)。

## 已完成

| 项 | 产出 | 证据 |
|---|---|---|
| 数据层与启动安全 | 状态事务、实例锁、密钥盒、[启动预检](../technical-design/startup-preflight.md) | `backend/tests/test_i01_preflight.py` |
| 对象与引用派生 | `core/references.py`：对象、引用、反向查找、悬空引用 | `backend/tests/test_i01_references.py` |
| 删除保护 | 被配置引用的来源、被配置或版本引用的策略修订拒绝删除（409） | 同上；契约 `contracts/openapi.yaml` |
| 旧产品内容剥离 | 迁移模块、副本清单、旧构建证据与旧自检脚本移除；状态只认一种格式 | [0010](../decisions/0010-new-project-baseline.md)、[0011](../decisions/0011-rename-everything-to-relayloom.md) |

## 待办

| # | 项 | 依赖 | 验收要点 |
|---|---|---|---|
| P1 | 订阅刷新语义落地核对 | 无 | 成功获取才更新节点；解析为零保留旧数据；不判定可用性；不自动改来源/配置 |
| P2 | 手动连通测试 | P1 | 先定“测试是否影响任何状态”，再做端点与界面 |
| P3 | 刷新变化提示 | P1 | 呈现形式待用户定；不阻断刷新 |
| P4 | 桌面界面按基线推进 | P1–P3 的接口确定 | 布局 A、窄窗与键盘走查 |
| P5 | ~~桌面端与旧 Issue 绑定的 selfcheck 剥离~~ 已完成 | — | 旧 `evidence/`、`checks.*.manifest.json`、kernel-handshake 与 selfcheck 脚本已删除 |
| P6 | 候选包与真实客户端验收 | P1–P5 | Windows x64 首发；逐项关联需求与验收 |

## 需要用户决定

1. 旧仓库是否打归档标签、是否保留 git 历史。
2. P2 的手动连通测试允许影响哪些状态（仅记录、还是写回节点可用性）。
3. P3 的变化提示形式（页内提示、任务记录、还是仅在版本页对比）。

## 生命周期约束（0013）

本计划是实施任务台账，不是生命周期总计划。阶段顺序与门禁见 [生命周期](../governance/LIFECYCLE.md) 和 [门禁](../governance/GATES.md)。当前先 G1 复核、G2 收尾、G3 技术设计审核；P1 代码实施暂缓，P6 归属验收与发布的交付工作。保留此前完成项及证据。

## G1 暂停实施补充（0015）

P1–P6 保留为原实施计划，不据此启动任务；节点检测核心边界已确认（导入与主动检测、结果仅供参考），旧 P1/P2 条款待新版需求与验收重审。[上下游调研综合](../research/G1-SYNTHESIS.md) 已完成；[0016](../decisions/0016-source-entry-node-and-compatibility.md) 确认 PP-06/07 核心，旧 P1/P2 及验收须重审。下一轮 G1 从 PP-09 开始；不把调研结果直接当实施授权。

## 0018 冻结后约束

P1～P6 为历史台账。PP-07 已确认检测只记录结果，P2 不再待用户决定；P3 呈现归 G2。G2 待独立批准，G3 后方可重审实施计划；不启动任何代码任务。

