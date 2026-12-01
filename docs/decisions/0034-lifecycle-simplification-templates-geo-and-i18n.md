# 0034 · 生命周期简化、模板解耦、Geo 与 i18n 路线

2026-12-01 · 用户在产品走查后批准五项精修方案及后续两阶段路线。本决定调整 [PRD v2.2](../requirements/PRD-v2.2.md) / [MVP v2.2](../requirements/MVP-v2.2.md) 中规则集所有权、模板与预置行为，细化 [0033](0033-unified-source-editor-clash-logs-and-custom-probe-targets.md) 的缺失引用呈现；代理组的配置私有与公共化语义保持不变。本决定记录的是 Phase 1 实施范围，Phase 2/3 仅为路线，未授权实施。

## 1. 缺失引用统一以名称呈现

- 删除对象时保留其原名称：新增加密 `tombstone_label` 表，按 `PayloadIdentity{ObjectID: id, Kind: "tombstone_label", Version: 1}` 封装 `{kind, name}`，不改变 `schemaVersion = 1` / `PRAGMA user_version = 1`。
- `deleteOwnership` 在删除有效载荷前读取名称并记录；覆盖规则节点/规则集、分流策略、DNS 策略、代理组、配置、来源，以及来源刷新或手动删除的代理节点（从来源快照的节点名读取）。名称读取失败不阻断删除。
- `Workspace.TombstoneLabels(ctx)` / `WorkspaceService.ListTombstoneLabels(ctx)` 返回 `{ID, Kind, Name}`，按 ID 排序；前端 `useMissingLabels()` 统一取用。
- 所有缺失引用的显示改用 `已缺失 · 原名「x」`，仅有种类时用 `已删除的规则集` 等自然名称，**任何界面不得回退为 36 位 UUID**。纯函数 `missingReferenceLabel` / `sameNameReplacement` 由前端单测覆盖。
- **快速替换必须显式**：仅在当前库中存在同名且同种类的有效资源时，提供 `替换为同名「x」` 按钮；点击后在原位置替换。不按名称自动匹配、不自动复活、不自动解绑。

## 2. 规则集所有权收敛为公共

- 取消“策略私有规则集”：所有 `RuleSet` 均为公共、可跨策略复用；仅保留配置私有 `ProxyGroup` 及其公共化能力。
- 领域校验 `ValidateSet` 对非空 `Owner` 返回 `INVALID_INPUT`；删除规则集公共化预览/执行接口与所属权界面；策略保存/复制不再创建或克隆私有规则集，复制策略直接共享原规则集引用。
- 旧数据迁移：读取时把历史 `owner_id` 非空的 `rule_set` 视为公共；更新集合时写入 `owner_id=NULL`；删除策略前先执行 `UPDATE object_identity SET owner_id=NULL WHERE kind='rule_set' AND owner_id IS NOT NULL`，避免级联删除历史私有集合。旧集合保留为公共资源，其自身生命周期仍按引用保护规则处理。

## 3. 规则页批量操作

- 后端新增 `PreviewBatchDeleteRules(ctx, []RuleImpactRequest)` 与 `BatchDeleteRules(ctx, GroupConfirmation)`：逐项校验存在性与修订号，去重依赖者；一次性令牌绑定当前 `change_seq`，5 分钟过期。
- 确认后在单个 SQLite 事务内完成：校验令牌与版本、记录被删对象名称、仅删除所选对象的有效载荷、仅对所选对象置墓碑、`change_seq` 只前进一次；共享子集与外部依赖者保留并显示为缺失引用。
- 前端规则页新增“批量操作”开关、卡片复选框、`全选当前列表` / `取消选择` / `已选 N 项` 工具栏；切换标签页清空选择；批量删除走影响预览确认；`合并新建规则集` / `合并新建父规则集` 以所选引用预填 `RuleSetEditor`。

## 4. 模板与预置解耦

- 移除启动时自动写入五组区域预设规则包的行为；工作区首次打开不再产生任何隐式规则资源，预置仅由用户在规则页显式恢复。
- 分流/DNS 模板弹窗不再调用 `ensurePresetRuleSets`，也不再创建 `RuleNode` / `RuleSet`。分流模板只把库中已存在的同名规则集附加到分类；DNS 模板提供通用 Cloudflare DoH 与“国内直连 + Cloudflare”骨架，仅可附加用户已选或已存在的规则集。
- 模板仍是一次性复制起点，不建立持续继承；`restorePresetRuleSets` 保留为显式操作。

## 5. 后续路线（未实施）

- **Phase 2**：GeoIP / GeoSite 规则资源支持，设置页 Geo 数据 URL 配置，`.rlpack.json` 规则包格式。本阶段不新增相关界面、接口或数据结构。
- **Phase 3**：全应用国际化，采用 Faction-C 共享字典方案。本阶段不引入 i18n 依赖或文案抽取。
- 两阶段启动前均需按 [LIFECYCLE](../governance/LIFECYCLE.md) 与 [GATES](../governance/GATES.md) 另行授权；本次仅登记路线，不构成实施批准。

## 6. 兼容与验证

- 旧工作区无需升级 SQLite 结构；历史私有规则集按公共读取，删除策略不再级联删除它们；代理组的配置私有、公共化与循环校验保持不变。
- 新增 Go 测试覆盖：删除后名称标签持久化、批量删除的预览/版本冲突/原子性/共享子集与依赖保留、历史私有规则集按公共读取且不随策略删除、启动不自动写入预设；前端单测覆盖无 UUID 的缺失标签与同名替换的显式匹配。
- 验收（2026-12-01）：`go vet ./...` 通过；`go test -tags production ./...` 160 项通过；`npm --prefix frontend test` 29 项通过；`npm --prefix frontend run build` 通过（含 TypeScript 类型检查）。
