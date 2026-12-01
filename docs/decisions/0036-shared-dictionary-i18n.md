# 0036 · 共享词典驱动的全应用双语（zh-CN / en-US）

2026-12-01 · 用户批准并实施 [0034](0034-lifecycle-simplification-templates-geo-and-i18n.md) §5 的 Phase 3（Faction C）。本决定落实 `locales/` 单一词典、语言偏好与系统托盘同步、结构化错误/诊断/日志的可重译渲染、全前端本地化、术语润色与英文宽度审查。不新增 Go 或 npm 依赖。

## 1. 单一词典来源

- 新增 `locales/zh-CN.json` 与 `locales/en-US.json`，扁平键值、`{name}` 占位符。Go 端通过 `locales/embed.go` 的 `//go:embed` 内嵌两份文件，前端通过 `import ... with { type: 'json' }` 直接引用同一份文件，不存在第二份文案副本。
- 文案在 `locales/parts/*.json` 分片编写，由 `node locales/merge.mjs`（仅用 Node 内置模块）合并生成两份词典。脚本强制三件事：两种语言键集合一致、同一键的占位符集合一致、同一键不被两个分片重复定义。
- `locales.Translate(locale, key, params)` / `locales.T(key, params)` 负责 Go 侧渲染；前端 `frontend/src/shared/i18nCore.ts` 提供无依赖的 `t` / `tk` / `format` / `setLocale` / `resolveLanguage`，`i18n.tsx` 在其上提供 `I18nProvider` 与 `useI18n()`。`t` 的键类型是 `keyof typeof zhCN`，写错键名在 `tsc --noEmit` 阶段即报错；运行时拼接的键（诊断码、错误码）走 `tk(key, params, fallback)`。
- 纯辅助模块（`presentation.ts`、`editorJson.ts`、`geo.ts`、`rulePack.ts`）只依赖 `i18nCore`，不含 JSX、不依赖 React，Node 单测可直接加载并验证两种语言。

## 2. 语言偏好与系统托盘

- `runtimeSettings` 新增 `Language`（`auto` | `zh-CN` | `en-US`，缺省 `auto`），持久化在既有运行时设置 JSON 中，不修改 SQLite `schemaVersion = 1`；旧工作区无需迁移。
- `WorkspaceSettings` 输出 `Language` 与 `EffectiveLanguage`，`SettingsUpdate.Language` 为可选字段。`auto` 由 `locales.Resolve` 读取 Windows 显示语言（`GetUserDefaultLocaleName`，`zh*` → `zh-CN`，其余 → `en-US`）解析，因此托盘与页面渲染的是同一个语言。
- `UpdateSettings` 校验取值、写入偏好，并在成功后 `locales.SetActive(effective)` 且通过 `WorkspaceService.OnLanguageChanged` 通知宿主刷新托盘菜单文案（`打开 Relayloom` / `退出 Relayloom` ↔ `Open Relayloom` / `Quit Relayloom`）。启动时 `run()` 先解析一次，保证启动失败对话框也是当前语言。
- 前端根组件以工作区设置的 `effectiveLanguage` 为准，`ConfigProvider` 在 `antd/locale/zh_CN` 与 `antd/locale/en_US` 之间动态切换；语言变化通过根状态整体重渲染，不重载页面、不丢失草稿。设置页「常规」新增语言选择行（跟随系统 / 简体中文 / English），选择后立即预览，保存落库，放弃则回滚到已保存语言。
- 原生文件对话框筛选名（导入来源、导入规则、导入/导出规则包、备份、导出产物）全部改为按当前语言渲染；备份与导出仍保留 `Relayloom` 前缀文件名。

## 3. 结构化错误、诊断与日志

- `Problem` 与 `FieldIssue` 新增可选 `MessageKey`、`Params`；`Message` 始终按调用时的活动语言填充，作为旧客户端与复制文本的回退。新增 `problemKey` / `rekeyFieldIssue`，把散落在 `internal/desktop` 的中文字面量改成 `err.*` 键，带变量的消息改用 `{name}` / `{line}` 参数。
- 规则文件解析不再把底层 `err.Error()` 直接抛给用户：改为 `err.resource.rule.fileInvalid`（可带行号参数），原始错误只进日志。
- 前端 `problemText` / `fieldIssueText` 优先按 `messageKey` 查表，其次按 `err.code.<CODE>`，最后回退 `message`，因此切换语言后已展示的错误提示会重新渲染。
- 诊断保留 Go 侧 `diagnosticMessage` 的语义，但文案整体搬进 `diag.<CODE>.reason|impact|action` 与 `diag.<CODE>.label`；诊断列表按 `code` 查表渲染，切换语言立即生效，无需重新请求。
- `ActivityLogEntry` 新增 `TitleKey` / `DetailKey` / `Params`，明细新增 `LabelKey` / `ValueKey` / `Params`。日志产出点改用 `recordActivityKey` / `activityItem` 生成条目，`Title` / `Detail` 仍按记录时的语言写入；词典出现之前记录的旧日志没有键，界面按保存的文本回退显示。日志级别在筛选下拉、列表行与复制文本中共用同一套文案。

## 4. 前端本地化、术语与宽度

- `frontend/src` 下所有面向用户的字符串（页面、弹窗、抽屉、分栏编辑器、候选面板、诊断/日志标签、JSON 编辑提示、Geo 与规则包辅助文案、内置包展示）迁入词典；用户创建的资源名、订阅名、节点名与协议/规则类型保持原样。目前 `internal/`、`cmd/` 与 `frontend/src` 中除词典本身、语言自称（`简体中文` / `English`）和一处注释示例外，已无中文字面量。
- 内置规则包在展示层按 `pack.id` 查 `res.pack.<id>.name|description`，用户包回退到包文件自带文本；导入内置包时 `packItemName` 按 `pack.<id>.<key>.name` 以**导入时的语言**生成规则节点与规则集名称，避免英文界面导入后出现中文资源名。策略模板的分类名仍按现有 `preset.*` 键在渲染时求值。
- 术语按既有中文用词统一（规则节点、规则集、代理组、分流项、出口、订阅来源、产物）；修正 `RuleNodeEditor` 的 `toggleDual`：共用地址格式为 `singbox_*` 时填入 sing-box 一侧，而不是 Mihomo；规则节点的“内联规则”统一改称“本地条目”。
- 英文宽度审查：把会在英文下截断的固定宽度（日志筛选下拉 `116`/`104`、规则集/路由/组页面下拉 `160`、状态胶囊、页头操作区）改为最小宽度或允许换行，英文界面不裁切、不产生怪异折行。

## 5. 验证

- 新增 Go 测试：词典键与占位符一致性、`Normalize`/`Resolve`/`ValidLanguage`、`settingsView` 语言解析、`problemKey` 与活动日志键值。新增前端测试 `frontend/tests/i18n.test.mjs`：键与占位符一致性、空值检查、`format` 插值、切换语言后同一函数返回不同文案、`tk` 回退、语言标签解析、诊断码覆盖。
- 验收记录见 [STATUS](../governance/STATUS.md)。

## 6. 实施结果（2026-12-01）

- 词典分片 15 个，合并后 1838 键：`err.*` 423、`diag.*` 448、`activity.*` 53，其余为前端页面与共享术语。`node locales/merge.mjs` 通过，键集合与占位符集合完全一致。
- 后端 `internal/desktop` 共 398 处 `problemKey` 调用；`ParseRuleFile` 改为返回 `*resources.RuleFileError`（含行号与地址族标记），由 `rules_windows.go` 渲染为 `err.rule.invalidLine|invalidFamily`，不再把 `err.Error()` 直接展示给用户。`GeoFieldIssue` 改为携带键与参数，由桌面层渲染。
- 活动日志产出点（配置生成、来源刷新/导入、检测排队/中断/取消/跳过/结果）全部写入 `TitleKey`/`DetailKey`/`Params`/`LabelKey`/`ValueKey`，旧条目继续按保存文本回退；日志级别在筛选、行内与复制文本中共用 `log.level.*`。
- 诊断列表全部按 `diag.<CODE>.label|reason|impact|action` 渲染，`tk(...)` 回退到服务端文本，切换语言即时生效。
- 验证结果：`go vet ./...` 通过；`go test -tags production ./...` 189 项通过（20 个包）；`npm --prefix frontend test` 48 项通过；`npm --prefix frontend run build`（含 `tsc --noEmit`）通过；`pwsh -NoProfile -File scripts/package-windows.ps1`（含 Wails 绑定零 diff 检查）通过，Windows 便携候选 `relayloom.exe` SHA-256 为 `400ca6f64d98fb4b32081e91edddebcbe71fdd5ab1a8184fed46cb7dceabd5d5`（见 [G5 验收计划](../validation/G5-PLAN.md) 1.6）。
