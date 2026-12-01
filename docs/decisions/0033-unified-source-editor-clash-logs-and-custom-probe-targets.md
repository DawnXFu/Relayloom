# 0033 · 来源编辑整合、Clash 风格日志与可自定义测速目标

2026-12-01 · 用户在产品走查后批准五项精修方案。本决定细化 [0030](0030-single-entry-source-and-ui-redesign.md) 与 [0032](0032-settings-refinement-grouped-logs-and-smooth-probe.md) 的界面与接口行为，不改变 [PRD v2.2](../requirements/PRD-v2.2.md) / [MVP v2.2](../requirements/MVP-v2.2.md) 的已冻结范围。 [G5 验收计划](../validation/G5-PLAN.md)

## 1. 来源编辑整合（方案 1B）

- **统一入口**：代理来源顶栏只保留“检测全部”和“导入来源”，空态只保留“导入来源”；来源卡片移除单独的自建节点管理图标，铅笔图标统一为“编辑来源”。
- **后端**：`SourceService.readEditableSource(ctx, sourceID)` 解析可编辑来源。`sourceID == ""` 保持专用手动来源语义；显式 `sourceId` 支持任意非远程 `text` / `file` / `manual` 来源（唯一入口、`Profile == nil`、`Input.Format == "uri"`）。远程 `url` 订阅返回 `INVALID_INPUT`（“远程订阅来源的节点由订阅地址决定，不能在原地编辑。”），非 URI 列表返回 `INVALID_INPUT`，未知来源返回 `NOT_FOUND`。
- `BatchManualDraft`、`ManualReplaceDraft`、`ManualReorderDraft`、`ManualDefinitionDraft`、`SourceImpactRequest` 增加可选 `sourceId`；新增 `ListEditableDefinitions(ctx, SourceRequest)` 返回指定来源的节点页。无参 `ListManualDefinitions()` 保留，旧调用与单测零破坏；`sourceId` 为空时批量导入仍按需创建专用手动来源。
- **关键兼容**：`normalizeManualInput(records, manual)` 保留来源原有 `Manual` 标记。编辑普通 `text` / `file` 来源后仍为 `Manual: false`，不会从代理组“来源”候选中消失。
- **单条更新**：`UpdateManualDefinition` 在 `uri` 为空时仅重命名节点并保留原连接参数，填写 `uri` 时按原逻辑解析替换；同时修正了旧实现固定取 `Records[0]` 的问题，改为按 `link.Index` 定位记录。
- **前端**：静态/自建来源的“编辑来源”打开双栏分屏编辑器（顶部可改来源名称，左栏粘贴 URI/Base64 前后置新增，右栏拖拽排序、单条编辑与删除，保留高级 JSON）；URL 订阅打开名称与可选订阅地址的同窗编辑。迷你节点卡按 `sourceId` 提供单条编辑与删除。

## 2. 检测反馈与焦点

- `ProbeSpinner` 改为 16×16 inline SVG：浅灰底轨 + 主色圆头弧，外层 `probe-rotate`（1.4s 线性旋转）与内层 `probe-dash`（1.4s `cubic-bezier(0.4,0,0.2,1)` 伸缩）双关键帧。
- 加载态 `.probe-loading` 150ms 淡入缩放；结果位 `.latency.probe-result` 180ms `cubic-bezier(0.22,1,0.36,1)` 渐入并保持 `min-width: 56px`，减少卡片抖动；`prefers-reduced-motion` 继续全局降级。
- 卡片头 `onMouseDown` 阻止鼠标点击把焦点停在头部，`:focus-visible` 改为柔和内阴影环，仅在键盘导航时出现，消除弹窗关闭后的残留蓝框。

## 3. 危险确认居中卡片

- `workbench.tsx` 新增 `ConfirmCardModal` / `ConfirmCard`：`Modal centered width={460} destroyOnHidden`，警示图标（危险红 / 警告琥珀）、对象名高亮条、影响说明、结构化受影响对象摘要、右对齐“取消 / 确认”与 loading 防连点，Esc 关闭（保存中禁用）。
- 迁移来源删除、节点删除、代理组删除/公共化、规则资源删除/公共化、分流与 DNS 策略删除、配置删除；规则集“恢复默认”因含两种模式，使用同样式居中弹窗并保留“仅补齐缺失 / 全量重置”。侧边 `Drawer` 仅保留解析记录、私有规则集等长列表浏览面板。

## 4. 日志页 Clash Verge 风格

- 顶栏紧凑化：标题旁一行“按操作聚合 · 最近 500 条 · 已脱敏”，右侧为排序切换（最新/最旧）、复制、清空。
- 单行过滤条：来源分类 `Select`（116px）、级别 `Select`（104px）、通栏搜索框，内嵌 `Aa`（区分大小写）与 `.*`（正则）切换；前端本地实时过滤。非法正则降级为普通文本匹配并温和提示，不崩溃。
- 列表为浅色双行流式条目：第一行等宽时间戳、彩色大写级别（INFO `#216fae` / WARN `#b76e00` / ERROR `#c93b3b`）、淡底来源分类、耗时与展开箭头；第二行自然展示标题、对象与结果摘要。含逐项明细或 `code` 时展开缩进明细，复制保留完整脱敏内容。

## 5. 可自定义测速目标

- 新增 `DetectionTarget{ID, Name, URL}`，内置 `Google` / `Cloudflare` / `Apple` 三项（名称不带“204/成功页”后缀）。`runtimeSettings` 增加 `TestTargets` / `ActiveTestTargetID`；`WorkspaceSettings` 暴露 `DetectionTargets` / `ActiveDetectionTargetID`，`SettingsUpdate` 接受对应可选字段。
- **无损迁移**：未初始化的新/旧工作区按内置三项返回；旧 `TestURL`（或旧默认端点回退值）不在内置 URL 中时追加 `{ID:"custom-legacy", Name:"自定义"}` 并设为当前项。`TestURL` 与 `WorkspaceSettings.DetectionURL` 始终同步为当前目标 URL；只更新 `DetectionURL` 的旧调用映射到匹配目标，未知地址写入/替换 `custom-legacy`。
- **校验**：列表长度 1..32；名称去空格后非空且 ≤48 字符；URL 必须通过 `detection.ValidTCPURL`；ID 唯一非空（缺省由服务端生成 `target-<uuid>`）；当前目标必须存在，缺省取第一项。
- `detectionEndpoint()` 使用当前目标的 `Name` 与 `URL`（ID 仍为 `default`，结果表兼容）。前端设置页改为 54px 单行：目标 `Select`（闭合显示名称，下拉显示名称 + 完整网址）与“管理”按钮；管理弹窗支持选中、添加（名称 + HTTPS 网址）、移除（至少保留 1 项）、恢复默认，保存直接提交 `UpdateSettings` 并刷新缓存。来源卡片测速徽标优先显示当前目标名称。

## 6. 兼容与验证

- 旧工作区无需迁移 SQLite 结构；远程订阅仍由刷新流程管理节点；`Manual` 语义、`default` 端点 ID、日志脱敏、随包内核校验、ACL 与 Job Object 隔离保持不变。
- 新增 Go 测试覆盖静态 `text`/`file` 来源的批量导入、仅改名更新、排序、删除与 `Manual == false`，远程订阅拒绝原地编辑，以及测速目标默认值、旧 URL 迁移、添加/移除/切换、至少保留一项与非法 URL 校验；前端单测覆盖日志匹配（大小写/正则/非法正则降级）与测速目标名称/URL 校验。
- 验收（2026-12-01）：`go vet ./...` 通过；`go test -tags production ./...` 154 项通过；`npm --prefix frontend test` 27 项通过；`npm --prefix frontend run build` 通过；`pwsh -NoProfile -File scripts/package-windows.ps1` 通过，绑定一致性零 diff，便携候选 `relayloom.exe` SHA-256 `62a892545266f903a90a7f93d328b25cf1343916989f169c7e8ba5d4caa0f516`。
- 打包前需关闭正在运行的候选程序（本次因 `relayloom.exe` 占用旧候选目录，先停止进程再重试）。
