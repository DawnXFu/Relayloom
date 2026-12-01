# 0031 · 活动日志、就地检测与零配置检测内核

2026-11-30 · 用户在 G5 走查后批准。本决定调整 [0030](0030-single-entry-source-and-ui-redesign.md) 的界面细节，并补充 [0026](0026-single-detection-kernel-and-surface-simplification.md)、[0029](0029-g5-anytls-bundled-kernel-and-presets.md) 所述的检测与内核行为。 [PRD v2.2](../requirements/PRD-v2.2.md) · [MVP v2.2](../requirements/MVP-v2.2.md) · [G5 验收计划](../validation/G5-PLAN.md)

## 1. 活动日志替代顶栏任务/诊断入口

- 移除顶栏“任务”“诊断”按钮及数量徽标；左侧一级导航在“设置”之前增加“日志”，对应 `ActivityLogsPage`。
- 后端维护线程安全的最近 500 条活动环形缓冲，条目为 `ActivityLogEntry {id, time, level, category, title, detail, code?, subjectId?}`。`level` 为 `info`/`warning`/`error`，`category` 为 `source`/`detection`/`generation`/`system`。
- 记录范围：来源导入与刷新（成功、变化计数、无变化、失败及中文原因）、检测生命周期（开始、结束、取消、超时、失败及原因码）、配置生成（成功、失败、过时）、系统事件（本机订阅启动/端口冲突/重绑、备份与恢复）。
- 列表最新在前，支持分类、级别、关键词筛选；复制日志与清空日志。**清空只清当前视图缓冲，不删除业务对象、产物或持久化诊断。**
- 写入时强制脱敏：订阅 URL 及令牌替换为 `[链接已隐藏]`，Windows 盘符/UNC 本机路径替换为 `[本机路径]`，不记录节点密码、密钥或凭据。前端通过 `activity.logged` 事件失效 `['logs']` 查询。

## 2. 检测就地启动与批量性能

- 删除 `DetectionPanel` 及其 1500/5000ms 轮询；检测在来源/节点上下文即时启动：
  - 单节点：点击卡片或闪电按钮，以 `scope: "definition"` 启动，运行中显示加载态。
  - 单来源：点击检测启动 `scope: "source"`，自动展开卡片，卡头显示“检测中 2/8”并可取消。
  - 检测全部：`scope: "all"`，按钮变为“取消检测 (3/15)”。
- 检测任务新增 `Task.Scope` 并持久化；前端只按 `scope` + `subjectId` 匹配当前活动任务。检测已在运行时给出中文提示，不重复入队。
- 批量检测在一次 `Validator.WithApprovedBinary` 暂存/校验后依次运行各探针，每完成一条即持久化并推送进度，不再等整批结束或按 `%8` 节流。单条 `Probe(...)` 保持原语义供测试与单目标调用。
- 默认超时按 `max(30s, 总数×15s)` 计算并封顶 10 分钟；用户显式配置的短于 30s 的超时仍然生效。校验器的暂存窗口通过 `WithApprovedBinaryTimeout` 放宽，SHA-256、版本、私有临时目录与 Windows Job Object 隔离不变。
- 检测不修改用户定义、成员或产物（DET-04），不接管系统代理/DNS/TUN。

## 3. 延迟与失败状态呈现

- 仅当 `tcpState === "pass"` 且存在延迟时显示 `${ms} ms`，按 `<200` 绿、`200–500` 琥珀、`>500` 橙分档。
- 失败、超时与无法确认显示红色 `✕` 短标签（超时/失败/不可达/不支持/错误），**不再把未取得延迟的结果显示为 `0 ms`**；`not_tested` 显示“未检测”；运行中显示“检测中”。
- 悬浮详情展示 TCP/UDP 状态、延迟、出口 IP、Geo、端点、检测时间与原因码，保留 DET-02 与 M-AC-18 对“通过/失败/无法确认”的区分。

## 4. 检测内核零配置

- 设置页移除内核路径选择与核验卡片，移除 `PickKernelFile`、`VerifyKernel`、`KernelStatus`、`KernelUpdate` 及 `WorkspaceSettings.SingBox` / `SettingsUpdate.SingBox`。
- 运行时始终自动发现随包 `kernels/sing-box.exe`；旧工作区中的 `runtimeSettings` 内核字段仅保留 JSON 解码兼容，读取后忽略，避免破坏既有工作区。
- 保留并继续执行 SHA-256 固定值校验、版本检查、ACL 私有临时目录与 Windows Job Object 隔离。内核二进制不进入 Git 仓库，仅由打包脚本放入便携包。
- `KERNEL_NOT_CONFIGURED` / `KERNEL_UNAPPROVED` / `KERNEL_VALIDATION_FAILED` 文案改为“内置检测组件缺失或已损坏，请重新解压或安装 Relayloom”，不再引导用户手动配置。

## 5. 其他界面修正

- 静态来源卡片显示“导入于 <importedAt>”；无导入时间的手动来源显示“自建节点集合”；只有 URL 订阅显示最近成功时间或“从未刷新”。
- 来源卡片内联展开不再调用 `wb.locate(...)`，避免改变面包屑。
- 组、规则、策略等非正常状态卡片的状态徽标可点击，悬浮提示“点击查看诊断与影响”，点击打开 `诊断 · <名称>` 抽屉并阻止卡片自身点击；配置详情保留诊断分区。`TasksPanel` 从诊断页移除。

## 6. 影响与追溯

- 新增：`internal/desktop/activity_log_windows.go`、`frontend/src/features/logs/ActivityLogsPage.tsx`、`docs/decisions/0031-...`。
- 主要修改：`internal/desktop/tasks_windows.go`、`internal/adapters/probe/runner_windows.go`、`internal/application/detection/probe.go`、`internal/infrastructure/kernel/validator.go`、`internal/desktop/runtime_settings_windows.go`、`internal/desktop/workspace_windows.go`、`frontend/src/AppShell.tsx`、`frontend/src/features/sources/SourceImports.tsx`、`frontend/src/features/settings/WorkspaceSettings.tsx`、`frontend/src/shared/presentation.ts`、`frontend/src/shared/CardList.tsx`。
- 增量修订：[G2-04](../product-design/G2-04-information-architecture.md)、[G2-05](../product-design/G2-05-interaction-design.md)、[STATUS](../governance/STATUS.md)、[G5-PLAN](../validation/G5-PLAN.md) 与便携包 `README.txt` 模板。
- 测试：活动日志记录/筛选/清空/脱敏与 500 条环形；批量检测无内核与单条兼容；批次超时策略；内置内核发现；前端延迟分档与失败标签。
- 未关闭：G5 真实订阅、真实内核与干净 Windows 走查仍按 [G5-PLAN](../validation/G5-PLAN.md) 执行；G6 发布需另行授权。
