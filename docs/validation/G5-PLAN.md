# G5 测试验收计划与 24 项 M-AC 追踪矩阵

日期：2026-11-29 · 授权记录：[0028](../decisions/0028-g5-acceptance-authorization.md) · 候选基线：`g4/mvp` `daf20be`（G4 闭合提交 `d6e1c86`）

## 1. 固定候选基线（待验收对象）

| 产物 | 路径（本地忽略目录） | G4/G5 固定候选摘要（SHA-256） | 说明 |
|---|---|---|---|
| Windows x64 便携 EXE | `build/candidate/relayloom-windows-x64/relayloom.exe` | `087d58f4dccca975d1ed7af829a5907ddcce12b4b83c4a96864635ddf87c7971` | 2026-12-03 `0039` 配置后端与 UI 收敛候选（纯 `MPL-2.0`，`30,023,680 B`，schema v3，零随包内核） |
| 项目开源许可 | `build/candidate/relayloom-windows-x64/LICENSE` | `4e0ffbf6a427340a7337145fec6e0b1e209d5174b6dd01d05f843126df85b712` | `MPL-2.0` 官方许可原文 |
| 便携包说明 | `build/candidate/relayloom-windows-x64/README.txt` | `58bcd7ca302ef580450b8a888267eef3569386b6fae3ef89c960e87a00110dc4` | 随包使用与按需内核获取说明 |
| 第三方许可汇总 | `build/candidate/relayloom-windows-x64/THIRD_PARTY_LICENSES.md` | `9d193c6f7b6e98bd93b6d310085d31ceccba8676c1adb390455aec623b3fa7a5` | 对应 [I18 许可清单](../implementation/I18-licenses.md) 与 `v2fly` MIT 快照声明 |
| 未签名 MSIX 候选 | — | — | 本机无 `makeappx.exe`；正式签名与 MSIX 归 G6 |

### 1.1 2026-11-29 重打包记录（启动 UX 修复）

- **修复动机**：用户双击 `relayloom.exe` 时若启动失败仅出现控制台窗口一闪而过，难以看到错误原因。
- **代码改动**：
  - `scripts/package-windows.ps1` 打包构建加入 `-ldflags "-H windowsgui"`，二进制子系统由 `3`（控制台）改为 `2`（GUI），双击不再弹出控制台窗口。
  - `cmd/relayloom/main.go` 启动失败时改由 `MessageBoxW` 弹出错误对话框、写入日志并以状态码 `1` 退出，替代原先直接 `log.Fatal` 的静默闪退。
- **产物更新**：重新构建 `build/candidate/relayloom-windows-x64/relayloom.exe`，SHA-256 由 `3c25f877…` 更新为 `47ecb2f6a52acaf4e744f9d253492bce1bdefd1de2aafd4db8e2c530686a6e6f`，`SHA256SUMS.txt` 同步刷新；`README.txt` 与 `THIRD_PARTY_LICENSES.md` 未改动，摘要不变。本次基于 `g4/mvp` 当前 HEAD `c28c1ad` 工作树（未提交改动：`cmd/relayloom/main.go`、`scripts/package-windows.ps1`）。
- **运行性说明（完整性标签已修复）**：本机 `build/` 目录曾被早期沙箱打成 Low 完整性标签，导致在其中运行 exe 时工作区锁写入被拒（`workspace startup refused: acquire workspace lock: Access is denied.`）。2026-11-29 已用管理员权限对该目录执行 `takeown /r /d Y` 后 `icacls /setintegritylevel "(OI)(CI)Medium" /T /C`，10428 个文件全部改为 Medium（0 失败）；复测 `build/candidate/relayloom-windows-x64/relayloom.exe` 可正常启动（日志 `[WebView2] Environment created successfully`，进程持续运行），桌面副本同样正常。真机走查从 `build/candidate` 或桌面副本运行均可，桌面副本保留作便捷入口。该 Low 标签属本机沙箱环境产物，与产品无关。

- **可复现性与构建元数据**：候选 EXE 的 `go version -m` 显示 `-tags=production`、`-ldflags="-H windowsgui"`、go1.27.4 windows/amd64，入口 `relayloom/cmd/relayloom`。注意：本次重打包在已提交工作树上完成，二进制内嵌 VCS 版本为 `v0.0.0-20261129082456-c28c1ad2780f+dirty`（当时工作树含未提交改动）；同一源码状态连续两次 `go build` 产物 SHA-256 一致（`7c8a54ec…`），但与该候选 `47ecb2f6…` 不同，差异来自 Go 构建阶段嵌入的 VCS/dirty 元数据。若批次 A 要求逐字节可复现已签入提交的产物，需在干净检出（committed tree、无 dirty）上重新构建后再刷新候选摘要。

### 1.2 2026-11-29 第二次重打包记录（G5 走查缺陷修复 + 0029 授权扩展）

- **修复与扩展依据**：针对网页走查表（`z5stbmqgufeyt4rspbak2qmx2y`）暴露的 6 类问题及用户批准的 [0029 决策记录](../decisions/0029-g5-anytls-bundled-kernel-and-presets.md)：
  1. **窗口外观与统一图标**：`cmd/relayloom/main.go` 设定浅色标题栏与 `MinWidth: 800, MinHeight: 600`；通过 `scripts/gen_icon_syso.go` 生成并嵌入 `cmd/relayloom/rsrc_windows_amd64.syso`，统一任务栏/资源管理器/窗口标题栏与 `tray_windows.go` 蓝底三杠图标（PE `ExtractIconExW` 实测嵌入 1 组图标）。
  2. **布局滚动与表格整理**：修复 `frontend/src/style.css` 网格行高与 `.workspace` 高度约束（设置页可滚动且底部“退出 Relayloom”与留白完整呈现），移除空表/单行表多余纵横双滚动条。
  3. **`anytls` 全链路支持与拉取 UA**：支持 `anytls` URI/YAML/JSON 解析、校验、三目标编译与 sing-box 检测，并在真实 `sing-box v1.14.6` / `Mihomo v1.19.34` 完成编译配置校验；调整订阅默认 `User-Agent` 为 `clash.meta/1.19.34 Relayloom`，补充抓取/解析中文错误码。
  4. **随包可核验 `sing-box`**：`scripts/package-windows.ps1` 随包打包 `kernels/sing-box.exe`（`fc8ccbf26ea9d351ec3d7484e6420427513aca2b3d9520b5d68f23efa2f7d419`）与 `kernels/SING_BOX_LICENSE.txt`，`internal/desktop/runtime_settings_windows.go` 启动自动发现并固定摘要/版本放行。
  5. **名称展示、删除后状态与预置规则/模板**：修复 `GetGroupCandidates` 候选显示 UUID 问题并在主表补齐“状态”列与删除影响可读名称；新增 5 组 `Relayloom-Builtin` 预置规则包及分流/DNS 策略一键模板。
- **验证与新候选摘要**：`go vet ./...` 与 `go test -tags production ./...`（19 个包共 128 项）、`npm --prefix frontend test`（6 项）及 `npm --prefix frontend run build` 全部通过；候选 EXE 新 SHA-256 为 `b364c21bcfa004142aedc6ebdea22f72cbc6ab2caacd205e2e67da59da5f2411`（PE 子系统 `2`，冒烟启动正常）。

### 1.3 2026-11-30 第三次重打包记录（0032 设置、聚合日志与检测反馈）

- **依据**：[0032](../decisions/0032-settings-refinement-grouped-logs-and-smooth-probe.md)。保留 0030/0031 及全部未提交工作区改动，增量实施。
- **功能改动**：
  - 设置模型：唯一延迟测试地址 `DetectionURL`（默认 `https://www.gstatic.com/generate_204`），自动刷新支持 `RefreshMinutes=0` 关闭（运行时 `AutoRefreshDisabled`，兼容旧表 `CHECK (refresh_minutes>=15)`），关闭主窗口行为 `tray`/`quit`，新增 `OpenDataDir` 与 `GetLicenseSummary`。
  - 设置页：居中定宽单列四卡片（常规 / 订阅与测速 / 数据与备份 / 关于 Relayloom），行内副标题说明；移除多端点管理与弹窗；“日志 / 设置”归入左侧“系统”分组。
  - 活动日志：`ActivityLogEntry` 新增 `GroupKey`、`StartedAt`、`DurationMs`、`Subject`、`Items`；检测、配置生成、来源刷新/导入按操作聚合为一行，明细可展开并严格脱敏；前端改为紧凑折叠列表。
  - 检测反馈：纯 CSS 单环 `.probe-spinner` + 0ms 乐观态，移除单节点红色禁止符；单节点检测中闪电按钮柔和禁用，批量保留“停止检测 (x/y)”。
- **验证**：`go vet ./...`、`go test -tags production ./...`（19 个包共 150 项）、`npm --prefix frontend test`（25 项）、`npm --prefix frontend run build`、`pwsh -NoProfile -File scripts/package-windows.ps1` 全部通过；打包脚本内 Wails 绑定 diff 检查通过。
- **新候选摘要**：`build/candidate/relayloom-windows-x64/relayloom.exe` SHA-256 为 `30f88dc32d4b0051adb197a81c8149294c5f268abcf78c41cc89a4ed74640962`（2026-11-30，`-tags=production -ldflags "-H windowsgui"`）。`kernels/sing-box.exe` 仍为 `fc8ccbf26ea9d351ec3d7484e6420427513aca2b3d9520b5d68f23efa2f7d419`，零内核二进制入库约束未变。

### 1.4 2026-12-01 第四次重打包记录（0033 来源编辑整合、居中确认与自定义测速目标）

- **依据**：[0033](../decisions/0033-unified-source-editor-clash-logs-and-custom-probe-targets.md)。保留 0030～0032 及全部未提交工作区改动，增量实施。
- **功能改动**：
  - 来源编辑：顶栏只保留“检测全部 / 导入来源”，铅笔入口统一为“编辑来源”；后端新增 `readEditableSource` / `editableCollection` / `ListEditableDefinitions`，静态 `text` / `file` / `manual` 来源按可选 `sourceId` 支持批量导入、整体替换、排序、单条更新（URI 留空即仅改名）与删除；远程 `url` 订阅返回 `INVALID_INPUT`；所有写路径保留来源原有 `Manual` 标记。
  - 检测反馈：SVG 双关键帧 spinner、加载/结果过渡与固定结果宽度；卡片头鼠标点击不再滞留焦点，`:focus-visible` 改为柔和内阴影。
  - 危险操作：新增 `ConfirmCardModal`，来源、节点、代理组、规则资源、分流/DNS 策略与配置的删除/公共化迁移为居中确认卡片；Drawer 仅保留长列表浏览面板。
  - 日志页：浅色双行流式列表、紧凑顶栏（排序/复制/清空）与单行过滤条（分类、级别、通栏搜索、`Aa`、`.*`），非法正则降级为普通文本匹配。
  - 测速目标：新增 `DetectionTarget{ID,Name,URL}` 内置 Google / Cloudflare / Apple，`SettingsUpdate` 接受 `detectionTargets` / `activeDetectionTargetId`；旧 `TestURL` 无损迁移为 `custom-legacy`；`TestURL` 与 `DetectionURL` 始终同步。前端改为紧凑 `Select` + 管理弹窗（添加、移除、切换、恢复默认、直接保存）。
- **验证**：`go vet ./...`、`go test -tags production ./...`（19 个包共 154 项）、`npm --prefix frontend test`（27 项）、`npm --prefix frontend run build`、`pwsh -NoProfile -File scripts/package-windows.ps1` 全部通过；打包脚本内 Wails 绑定 diff 检查通过（零 diff）。打包前需退出正在运行的候选程序，否则候选目录文件被占用会导致重打包失败。
- **新候选摘要**：`build/candidate/relayloom-windows-x64/relayloom.exe` SHA-256 为 `62a892545266f903a90a7f93d328b25cf1343916989f169c7e8ba5d4caa0f516`（2026-12-01，`-tags=production -ldflags "-H windowsgui"`）。`kernels/sing-box.exe` 仍为 `fc8ccbf26ea9d351ec3d7484e6420427513aca2b3d9520b5d68f23efa2f7d419`，零内核二进制入库约束未变。

### 1.5 2026-12-01 0034 范围修订（生命周期简化、模板解耦、缺失引用标签）

- **依据**：[0034](../decisions/0034-lifecycle-simplification-templates-geo-and-i18n.md)。属于 Phase 1 增量，Phase 2（GeoIP/GeoSite、Geo 数据 URL、`.rlpack.json`）与 Phase 3（全应用 i18n）未实施。
- **功能改动**：
  - 缺失引用：删除命名对象时以加密 `tombstone_label` 保存原名（JSON `{kind,name}`，按 `PayloadIdentity{ObjectID,Kind:"tombstone_label",Version:1}` 封装），覆盖规则节点/集合、策略、配置、代理组、来源、来源刷新移除的手工节点；桌面 `WorkspaceService.ListTombstoneLabels` 暴露 `{ID,Kind,Name}`。前端统一显示 `已缺失 · 原名「x」` 或按类型回退，不再出现原始 UUID；同名替换仅在存在同类型同名在用资源时显式提供按钮，绝不自动匹配或复活。
  - 规则集所有权：策略不再拥有私有规则集；保存/校验拒绝非空 `Owner`，移除 `PreviewPublicizeRuleSet`/`PublicizeRuleSet` 与相应 UI。读取历史策略私有集合按公共资源呈现，保存时清空 `owner_id`，删除策略不级联删除历史集合。配置私有代理组及公共化能力保持不变。
  - 批量操作：新增 `PreviewBatchDeleteRules` / `BatchDeleteRules`，单次事务删除、只推进一次序列、不级联共享子项与依赖；确认令牌一次性、绑定 `change_seq`、5 分钟过期。规则页支持多选、全选/取消、批量删除与合并新建规则集/父规则集。
  - 模板与预置：移除启动时自动写入五套预置包；路由/DNS 模板只创建策略骨架并仅附加已存在的同名规则集，不创建规则节点或规则集。DNS 模板提供通用 Cloudflare DoH 与国内分流骨架。
- **验证**：`go vet ./...`、`go test -tags production ./...`（19 个包共 160 项）、`npm --prefix frontend test`（29 项）、`npm --prefix frontend run build` 全部通过；Wails 绑定已按约定命令重新生成，`RuleSetDraft` 不再含 `owner`。
- **候选状态**：当时未打包；现已并入 1.6 第五次重打包候选。

### 1.6 2026-12-01 第五次重打包记录（0034 / 0035 / 0036 三阶段合流候选）

- **依据**：[0034](../decisions/0034-lifecycle-simplification-templates-geo-and-i18n.md)、[0035](../decisions/0035-geo-rules-and-rule-packs.md)、[0036](../decisions/0036-shared-dictionary-i18n.md)。
- **功能改动**：覆盖 Phase 1（缺失引用加密原名 + 显式替换、取消策略私有规则集、规则批量操作、模板与开机预置解耦）、Phase 2（GeoIP/GeoSite 与 `.mrs`/双目标远程规则、设置页 Geo 数据源配置、`.rlpack.json` 纯数据包与通用/中国大陆预置分离）以及 Phase 3（Faction C 共享 `zh-CN`/`en-US` 词典、结构化报错/诊断/日志与托盘同步）。
- **验证**：`node locales/merge.mjs`（15 分片 → 1838 键）、`go vet ./...`、`go test -tags production ./...`（20 个包 189 项）、`npm --prefix frontend test`（48 项）、`npm --prefix frontend run build`、`pwsh -NoProfile -File scripts/package-windows.ps1`（含 Wails 绑定零 diff 校验）全部通过。
- **新候选摘要**：`build/candidate/relayloom-windows-x64/relayloom.exe` SHA-256 为 `400ca6f64d98fb4b32081e91edddebcbe71fdd5ab1a8184fed46cb7dceabd5d5`（2026-12-01，`-tags=production -ldflags "-H windowsgui"`）；`kernels/sing-box.exe` 仍为 `fc8ccbf26ea9d351ec3d7484e6420427513aca2b3d9520b5d68f23efa2f7d419`。

### 1.7 2026-12-01 第六次重打包记录（0037）

- 固定候选原打包于 `build/candidate/relayloom-0037-windows-x64/relayloom.exe`，SHA-256 `bf0d8c366d7afa349f0a9b8ba2c791265b59ac439f0a810b78f406bd606e1ede`；2026-12-01 清理旧版候选后已归一至标准候选路径 `build/candidate/relayloom-windows-x64/relayloom.exe`（字节完全一致）。随包内核 `sing-box v1.14.6` 的 SHA-256 为 `fc8ccbf26ea9d351ec3d7484e6420427513aca2b3d9520b5d68f23efa2f7d419`。
- 使用隔离源码副本运行 Windows 打包脚本，避免替换被进程占用的旧候选。Wails 绑定零 diff，`SHA256SUMS.txt` 所列 5 个文件全通过，并核对了离线域名快照的 MIT 许可原文。Go 生产测试通过 199 项，前端单测通过 47 项。 [0037 验证记录](../decisions/0037-unified-ruleset-rule-packs-and-single-instance.md#6-实施与验证2026-12-01)

### 1.8 2026-12-03 第七次重打包与 0039 验收记录（AC-0039-01～07）

- **依据**：[0039 决策](../decisions/0039-configuration-import-and-local-policy.md) 与 [配置后端规格](../technical-design/CONFIGURATION-BACKEND-SPEC.md)。
- **实施与修复摘要**：完成完整 Mihomo YAML + HTTP 提供者原子导入、配置私有快照与树定位、无指纹去重创建、配置内节点链接/规则集导入、配置级写锁与工作区代次拦截、上游身份匹配/抑制/粘滞失效与 `Reselect`、本地分流叠加/替换与 DNS 分层、前端配置工作台修复与 1,943 键双语词典同步，以及现有 demo 工作区从 schema 1 到 schema 3 的备份、转换与启用。
- **真实客户端切换节点（`AC-0039-06`）**：已由 `Test0039MihomoLiveSelectorAfterSourceReplacement` 使用 `Mihomo Meta v1.19.34 Windows amd64`（SHA-256 `5a0231811a80b27477ebdee15684b41946d01afbd2114534e9a4b256125ca147`）验证：更换来源后保持代理组 ID、分流规则与本机订阅地址一致（sing-box 目标因 Mihomo 专用远程规则保持隔离），并通过控制接口在运行期切换候选节点，实际穿过两个回环 Shadowsocks 节点收到 `new-airport-a` 与 `new-airport-b`。 [0039 完整证据](0039-EVIDENCE.md)
- **回归与重打包**：`go vet -tags production ./...`、15 个 Go 包 166 项测试、`internal/desktop` 60/60 项测试（含 `AC-0039-01`～`06`）、`node locales/merge.mjs --check`（1,943 键）、`npm --prefix frontend test`（52/52）、`npm --prefix frontend run build` 与 `pwsh -NoProfile -File scripts/package-windows.ps1`（Wails 绑定零 diff）全部通过；新候选 `relayloom.exe`（`30,023,680 B`）SHA-256 为 `087d58f4dccca975d1ed7af829a5907ddcce12b4b83c4a96864635ddf87c7971`。

## 2. G5 分批执行与分工

### 批次 A · 候选包与自动化/可复现基线核验（Agent 可独立完成）
- 核对固定候选包文件完整性、SHA-256、第三方许可覆盖、零内核二进制及 `go version -m` 构建元数据。
- 对固定候选对应的 Go/前端代码与二进制复跑安全扫描（`govulncheck` / `npm audit`）与全量回归，确认可复现性。
- 整理 M-AC-01～24 中“已有开发合成证据 vs 待补真实场景证据”的差距明细，避免重复劳动。

### 批次 A 补充 · 桌面走查反馈修复与候选重打包（2026-11-30）

按 2026-11-29 交接清单修复桌面走查反馈，未扩大 MVP 范围：

- 图标：资源组 ID 改为 `3`，窗口显示时按系统小/大图标尺寸发送 `WM_SETICON`，并与托盘共用 `trayIcon()`。
- 来源导入：抓取先解析正文，仅正文不可用且内容类型为 HTML 时返回 `NON_SUBSCRIPTION_PAGE`；默认 UA 为 `clash-verge/v2.2.3`；`anytls` 在 URI、Clash、sing-box 三格式支持 `idle-session-check-interval`、`idle-session-timeout`、`min-idle-session`、ALPN、TLS 开关与名称含裸 `%`；手工导入直接透传具体解析错误码；界面改为单按钮“导入”。
- 检测：默认端点 `default` 使用 `https://www.gstatic.com/generate_204`；来源检测打开即自动开始，自定义端点折叠为高级项。
- 代理组：仅含自建节点的来源不再输出 `source` 候选；资源选择器增加类别筛选与中文说明。
- 规则：新增 `BuiltinPresetPacks()` 与 `SeedDefaultPresetsIfNeeded`（桌面首启、标记文件幂等、不复活已删项）；编辑预置规则原地转为 `manual` 并保留 ID/引用；支持恢复默认与可视化/高级文本双模式编辑。
- 诊断：任务按主体仅取最新已结束任务，历史失败不再残留红点；补齐 70+ 诊断码的原因/影响/建议；前端把位置与目标映射为中文名称。
- 样式：移除表格 wrapper 的 `overflow-x`，消除规则表多余竖向滚动条并固定操作列宽。

验证证据：

- `go vet ./...` 无输出；`go test -tags production ./...`：19 个包 139 项通过。
- `npm --prefix frontend test`：7 项通过；`npm --prefix frontend run build` 成功。
- 真内核静态校验（含 `anytls` 空闲参数）：`sing-box v1.14.6 check` 与 `Mihomo v1.19.34 -t` 均 Exit 0。校验中发现 Mihomo 该三项参数要求整数秒，已修正编译输出。
- 重新打包 `build/candidate/relayloom-windows-x64`，`relayloom.exe` SHA-256 `d89ef1f7fa74d5b31c4c1195c7b36676d99d68d2c5bf1bae931a858ecec22336`；PE Subsystem=2，图标组 ID 3 的小/大图标均可加载；启动 5 秒保持运行且无启动失败弹窗。

### 批次 B · 外部内核与目标客户端版本安全放行（已签核放行，2026-11-29）
- 已对三大主流内核官方 Windows x64 最新正式版完成 `govulncheck -mode=binary` 扫描与可达性分析，并获用户正式签核在 G5 受控范围内放行，见 [G5 批次 B 内核安全核验报告](G5-KERNEL-SECURITY.md)：
  1. **检测及 sing-box 目标内核**：`sing-box v1.14.6`（SHA-256 `fc8ccbf26ea9d351ec3d7484e6420427513aca2b3d9520b5d68f23efa2f7d419`，24 项符号级命中）
  2. **Mihomo 目标内核**：`Mihomo v1.19.34`（SHA-256 `5a0231811a80b27477ebdee15684b41946d01afbd2114534e9a4b256125ca147`，47 项符号级命中）
  3. **纯节点参考内核**：`Xray-core v26.11.9`（SHA-256 `1ca7a2cf61ba2c5d20b21a80d405b57933939751081cb289f07bd8ddf7cc3185`，4 项符号级命中）
- 已可进入批次 C（真机桌面走查）与批次 D（真实订阅/检测/客户端流量验收）。

### 批次 C · 真实桌面运行与干净 Windows 验收（清单已就绪，待用户真机执行）
- 现行真机走查清单见 [G5 批次 C/D 真机桌面走查清单](G5-DESKTOP-CHECKLIST.md)（已同步对齐 `0037` 候选与 `0030`～`0037` 交互）。
- 历史可勾选表格 [G5 批次 C/D 走查表](G5-CD-Walkthrough-Checklist.xlsx) 停留在 2026-11-29 早期基线，不再作为现行步骤依据。
- 干净 Windows 11 x64（实体机或干净虚拟机）安装/启动候选包，核验 WebView2 运行时发现与渲染、系统托盘（关窗驻留、双击/菜单恢复、显式退出释放监听）、原生打开/保存对话框（含 `.exe` 选择与备份/恢复）。
- 记录整机与全进程资源占用（空闲内存、导入/刷新/生成峰值 CPU 与内存、重启恢复完整性）。

### 批次 D · 真实订阅、主动检测与真实客户端流量验收（用户提供授权样本/对端 + 协同执行）
- 使用用户授权的真实订阅/自建节点、检测端点与已放行内核，验证真实主动检测（TCP/UDP/延迟/IP/Geo、系统网络状态不变）、远程规则更新与离线缓存、两完整目标及纯节点目标的真实客户端导入、实际 TCP/UDP/DNS 出口与无意外直连、GUI 覆写记录。

### 0031 增量（2026-11-30）

- 桌面候选的检测入口改为对象就地触发：单节点/单来源/检测全部均在卡片上启动，显示进度并可取消；不再有全局任务面板或检测面板。验收时确认批量检测只暂存并校验内核一次、逐条刷新结果，取消后不残留运行中任务。
- 延迟展示只对 TCP 通过显示数值；失败/无法确认显示原因短标签，禁止出现 `0 ms`。M-AC-18/19 的真机证据需覆盖这一区分。
- 设置页不再提供内核路径；随包内核自动发现。M-AC-15 的干净 Windows 走查同时确认移除 `kernels/sing-box.exe` 或破坏哈希时提示“内置检测组件缺失或已损坏，请重新解压或安装 Relayloom”，且不退化版本/哈希/私有临时目录/Job Object 隔离。
- 新增活动日志入口，M-AC-09/13/24 的走查同时核对日志可读、可筛选、可复制，且不含订阅 URL、令牌、节点凭据或本机绝对路径；清空日志不影响工作区对象或诊断。

---

## 3. 24 项 M-AC 验收追踪矩阵（含 0019 补充检查点）

状态约定：`未执行` / `部分验证（仅合成/静态）` / `PASS` / `FAIL` / `豁免（需用户批准）`

| AC | 关联专项 | 当前 G5 状态 | 已有 G4 开发证据（不替代 G5） | G5 尚需补齐的正式验收证据 | 执行方 |
|---|---|---|---|---|---|
| M-AC-01 | C-01 | 部分验证（仅合成/静态） | [I04](../implementation/I04.md) · [I18](../implementation/I18.md) | 真实/授权多格式样本导入、非节点诊断、未知字段不静默丢弃、来源与唯一入口独立 CRUD、再次导入创建独立来源实测 | Agent + 用户提供样本 |
| M-AC-02 | C-01/03 | 部分验证（仅合成/静态） | [I05](../implementation/I05.md) · [I18](../implementation/I18.md) | 真实 URL 手动/定时刷新、换地址保身份、异常响应保护旧快照（含 0019 A 成功 B 失败混合保护）、来源级隔离 | Agent + 用户提供样本 |
| M-AC-03 | C-04 | 部分验证（仅合成/静态） | [I06](../implementation/I06.md) · [I12-I13](../implementation/I12-I13.md) | 固定/手选/测速组在真实 Mihomo 与 sing-box 中的实际选择语义与去重顺序验证 | 协同（批次 D） |
| M-AC-04 | C-02 | 部分验证（仅合成/静态） | [I07](../implementation/I07.md) · [I12-I13](../implementation/I12-I13.md) | 工作台关闭后真实客户端远程规则拉取、缓存与离线重启；许可核对 | 协同（批次 D） |
| M-AC-05 | C-02/04 | 部分验证（仅合成/静态） | [I08](../implementation/I08.md) · [I12-I13](../implementation/I12-I13.md) | 域名/后缀/关键词/双栈 CIDR 真实 TCP/UDP 出口实测，确认无意外直连与兜底行为 | 协同（批次 D） |
| M-AC-06 | — | 部分验证（仅合成/静态） | [I06](../implementation/I06.md) · [I08](../implementation/I08.md) · [I10](../implementation/I10.md) | 固定候选桌面 UI 实测策略复制共享规则集、配置私有组/目标独立维护与共享引用传播（含 0019 空对象保护） | 协同（批次 C） |
| M-AC-07 | — | 部分验证（仅合成/静态） | [I10](../implementation/I10.md) · [I15](../implementation/I15.md) | 固定候选实测单配置三目标独立增删、单目标不兼容隔离、文件与订阅字节一致 | Agent / 批次 C |
| M-AC-08 | — | 部分验证（仅合成/静态） | [I10](../implementation/I10.md) · [I14](../implementation/I14.md) | 固定候选实测草稿不传播、保存后自动仅重生成受影响目标（含 0019） | Agent / 批次 C |
| M-AC-09 | C-04 | 部分验证（仅合成/静态） | [I11](../implementation/I11.md) · [I14](../implementation/I14.md) | 固定候选实测失败隔离、旧有效产物保留与过时提示（最后成功时间）、修复自动恢复 | Agent / 批次 C |
| M-AC-10 | C-05/06 | 部分验证（仅合成/静态） | [I02](../implementation/I02.md) · [I18](../implementation/I18.md) | 固定候选连续编辑+并发订阅读取零破损、整机/全进程性能与资源占用测量 | Agent + 批次 C |
| M-AC-11 | C-03 | 部分验证（仅合成/静态） | [I05](../implementation/I05.md) · [I10](../implementation/I10.md) | 重启与实际刷新后节点缺失标红、用户定义与绑定保留、不自动换出口或直连 | 协同（批次 C/D） |
| M-AC-12 | C-05 | 部分验证（仅合成/静态） | [I02](../implementation/I02.md) · [I06](../implementation/I06.md) · [I17](../implementation/I17.md) | 固定候选取消/确认删除、所有权级联墓碑与完整重启恢复（含检测结果与访问状态） | Agent / 批次 C |
| M-AC-13 | C-05 | 部分验证（仅合成/静态） | [I03](../implementation/I03.md) · [I15](../implementation/I15.md) | 真实客户端订阅缓存、默认关闭/启停/重置/撤销、退出后端口不可达与日志脱敏 | 协同（批次 C/D） |
| M-AC-14 | C-06 | 部分验证（仅合成/静态） | [I18](../implementation/I18.md) | 端到端全链路实测（两机场多独立来源+自建→共享策略+DNS→两配置→三格式真实交付与异常恢复） | 协同（批次 D） |
| M-AC-15 | C-01/04/06 | 未执行 | [I18](../implementation/I18.md)（仅构建/解包） | 干净 Windows 11 x64 安装/启动、WebView2/托盘/原生对话框人工走查；固定客户端版本导入与 GUI 覆写记录 | 用户真机（批次 C/D） |
| M-AC-16 | C-01/03 | 部分验证（仅合成/静态） | [I04](../implementation/I04.md) · [I05](../implementation/I05.md) | 真实来源内同名/等价关联、跨来源隔离、单来源失败不损其他来源、代理组组合多来源 | 协同（批次 D） |
| M-AC-17 | C-01/04 | 部分验证（仅合成/静态） | [I05](../implementation/I05.md) · [I11](../implementation/I11.md) | 多连接定义自动稳定选择、手动指定不兼容时阻断不降级，在真实客户端验证 | 协同（批次 D） |
| M-AC-18 | C-07 | 未执行 | [I16](../implementation/I16.md)（仅回环替身） | 已放行 sing-box 真实外网代理检测：TCP/UDP 独立结果、延迟、IP/Geo、汇总与无法确认区分 | 协同（批次 B/D） |
| M-AC-19 | C-07 | 未执行 | [I16](../implementation/I16.md)（仅回环替身） | 真实内核检测取消/超时/并发 `KERNEL_BUSY`、检测不改变产物、测试前后系统代理/DNS/TUN 不变 | 协同（批次 B/D） |
| M-AC-20 | — | 部分验证（仅合成/静态） | [I06](../implementation/I06.md) · [I07](../implementation/I07.md) | 固定候选桌面 UI 实测私有组→公共复制/转换、删除保护、非法公共化与循环拒绝；规则集恒为公共且历史私有集合按公共读取 | Agent / 批次 C |
| M-AC-21 | — | 部分验证（仅合成/静态） | [I08](../implementation/I08.md) · [I10](../implementation/I10.md) | 固定候选实测分类改名/重排/拆分/合并、策略更换仅按身份匹配、未绑定不落兜底 | Agent / 批次 C |
| M-AC-22 | C-03 | 部分验证（仅合成/静态） | [I06](../implementation/I06.md) · [I10](../implementation/I10.md) · [I11](../implementation/I11.md) | 配置范围展开、私有组纳入、纯节点订阅完整去重且不受无关策略/检测结果过滤 | 协同（批次 C/D） |
| M-AC-23 | C-02/04 | 部分验证（仅合成/静态） | [I09](../implementation/I09.md) · [I12-I13](../implementation/I12-I13.md) | 真实客户端验证 DNS 策略实际请求出口、引导链、解绑恢复原生默认（无擅自指定 DNS/直连） | 协同（批次 D） |
| M-AC-24 | C-05/06 | 部分验证（仅合成/静态） | [I02](../implementation/I02.md) · [I18](../implementation/I18.md) | 固定候选实测未知状态格式拒启、完整工作区备份/恢复、输入上限与脱敏隔离 | Agent / 批次 C |

## 4. G5 退出条件

- 全部 24 项 M-AC 均有可追溯证据并达成 `PASS`（或经用户明确批准的有限豁免与支持矩阵修订）。
- C-01～07 的 G5 真实场景项均完成并关闭或记录剩余风险。
- 形成 G5 验收总结报告与闭合决策文档（独立编号），经用户审核批准后关闭 G5；G6 发布需另行授权。
