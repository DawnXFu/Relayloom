# 0032 · 设置精简、日志按操作聚合与丝滑检测反馈

2026-11-30 · 用户在产品走查后批准。本决定细化 [0030](0030-single-entry-source-and-ui-redesign.md) 与 [0031](0031-activity-logs-inline-detection-and-zero-config-kernel.md) 的界面与运行行为，不改变 [PRD v2.2](../requirements/PRD-v2.2.md) / [MVP v2.2](../requirements/MVP-v2.2.md) 的已冻结范围。 [G5 验收计划](../validation/G5-PLAN.md)

## 1. 设置模型精简

- **自动刷新可关闭**：`WorkspaceSettings.RefreshMinutes` 与 `SettingsUpdate.RefreshMinutes` 约定 `0` 为关闭，`>=15` 为分钟数；`1..14` 或负数返回 `INVALID_INPUT`。旧工作区表结构保留 `CHECK (refresh_minutes>=15)`，关闭状态写入加密 `runtimeSettings.AutoRefreshDisabled`，SQLite 列继续保存合法值（原值非法时回落 `DefaultRefreshMinutes`）。`settingsView` 在关闭时对外返回 `0`，`refreshDueEntries` 直接跳过定时刷新。
- **唯一延迟测试地址**：`runtimeSettings.TestURL` 保存单一 HTTPS 目标（默认 `https://www.gstatic.com/generate_204`）。`WorkspaceSettings.DetectionURL` / `SettingsUpdate.DetectionURL` 取代多端点数组与默认端点选择。旧工作区的 `Endpoints` / `DefaultEndpointID` 仅用于反序列化兼容：若无 `TestURL` 且旧默认端点有合法 `TCPURL`，回退使用该地址；否则使用默认地址。校验复用新增的 `detection.ValidTCPURL`（HTTPS，或回环 HTTP；拒绝 userinfo、query、fragment）。
- 所有探测统一构造 `Endpoint{ID:"default", Name:"延迟测试 · <host>", TCPURL:<url>}`，任务仍按 `default` 端点持久化结果；`StartDetection` 的旧 `EndpointIDs` 仅接受空或 `"default"`。
- **关闭主窗口行为**：`runtimeSettings.CloseBehavior`（`tray` 默认 / `quit`）经 `WorkspaceSettings.CloseBehavior` 与 `SettingsUpdate.CloseBehavior` 暴露。`WorkspaceService.CloseToTray` 供 `cmd/relayloom/main.go` 的 `WindowClosing` hook 判断：托盘模式取消关闭并隐藏窗口，退出模式直接 `app.Quit()`。
- **数据目录与许可**：`WorkspaceService.OpenDataDir` 校验应用数据目录后以非阻塞方式调用 Explorer；`GetLicenseSummary` 读取可执行文件同目录 `THIRD_PARTY_LICENSES.md`（开发环境回退仓库 `docs/implementation/I18-licenses.md` 或内置摘要），读取上限 256 KiB。

## 2. 设置页与导航

- 设置页改为居中定宽单列（`max-width: 780px`），分为“常规 / 订阅与测速 / 数据与备份 / 关于 Relayloom”四张卡片。`SettingRow` 增加一行浅灰副标题 `setting-desc`，替代小号 `ⓘ` 悬浮说明。
- “订阅与测速”提供关闭、1/6/12/24 小时与自定义分钟；延迟测试地址提供 HTTPS 预设、单行地址输入与“恢复默认”，彻底移除多端点列表与 `EndpointsModal`。
- 左侧导航为“日志 / 设置”增加 `系统` 分组，与“策略库”清晰区隔。

## 3. 活动日志按操作聚合

- `ActivityLogEntry` 扩展 `GroupKey`、`StartedAt`、`DurationMs`、`Subject`、`Items []ActivityLogDetail`；新增 `upsertActivity`：同一 `GroupKey` 原地更新、保留开始时间、计算耗时、按 `Label` 合并明细并移动到最新位置。标题、摘要、对象名与每条明细均执行 `redactActivity` + `truncateActivity`；明细上限 100 条并附省略说明。
- **检测**：`GroupKey = detection:<taskID>`。开始时写入“正在检测 0/N”，结束时原地更新为单节点核心结果（如 `1371 ms（通过）` / `超时` / `不可达`）或多节点汇总（`通过 8 · 失败 1 · 无法确认 1`），`Items` 记录逐节点名称与结果。取消、中断、自动跳过同样更新同一分组。
- **配置生成**：`GroupKey = generation:<configID>:<ObservedSeq>`，同一修订下的 Mihomo YAML / sing-box JSON / 节点订阅合并为一行，明细按目标格式去重更新，摘要自动汇总“N 个目标已更新”或“X 个已更新 · Y 个未更新”，存在未更新项时级别为 `warning`。
- **来源导入/刷新**：每条来源一行，摘要为 `新增 X · 移除 Y · 更新 Z` / `无变化` / 失败原因，`Subject` 为来源名称。
- 前端日志页改为白底紧凑可折叠列表：状态点、时间、类别、标题与对象、结果摘要、耗时与展开箭头；展开区显示浅底明细，搜索覆盖标题、对象、摘要、代码与明细，“复制日志”输出含明细的脱敏纯文本。

## 4. 检测点击反馈

- `ProbeResultBadge` 的加载态改为纯 CSS 单环 `.probe-spinner`（14px，`transform` 动画，`will-change: transform`），移除 AntD `<Spin>`。
- 前端维护乐观态：点击节点闪电或来源/“检测全部”的同一帧写入 `pendingDefs` / `pendingScope`，节点立即进入旋转态，不等待 IPC 与 React Query 往返；任务出现后由任务列表接管，结果时间 `checkedAt` 不早于点击时间戳或任务结束/失败/取消时清除。
- 单节点检测中不再显示红色禁止符；闪电按钮为柔和禁用态，延迟位显示稳定 `key` 的旋转环。批量检测保留来源卡头“检测中 x/y”和“停止”按钮，顶栏“检测全部”在运行时变为“停止检测 (x/y)”。

## 5. 兼容与验证

- 保留旧工作区 SQLite 结构、活动日志脱敏、随包 `kernels/sing-box.exe` 的 SHA-256/版本放行、ACL 私有临时目录与 Job Object 隔离，零退化。
- 新增 Go 测试覆盖关闭/恢复自动刷新、单一 `DetectionURL` 校验与旧工作区回退、`CloseBehavior`、活动日志分组更新/对象名/明细脱敏；前端单测覆盖刷新文案、地址 host、耗时与时间格式。
- 验收命令：`go vet ./...`、`go test -tags production ./...`、`npm --prefix frontend test`、`npm --prefix frontend run build`、`pwsh -NoProfile -File scripts/package-windows.ps1`。
