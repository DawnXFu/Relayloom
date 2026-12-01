# 0035 · Geo 规则资源、Geo 数据源设置与规则包

2026-12-01 · 用户批准并实施 [0034](0034-lifecycle-simplification-templates-geo-and-i18n.md) 所列 Phase 2。本决定落实 GeoIP/GeoSite 规则资源、按目标区分的远程规则、Geo 数据地址设置与 `.rlpack.json` 规则包导入导出，并取代 0034 §5 的 Phase 2 路线与 §4 中“保留 `restorePresetRuleSets` 显式恢复”的界面行为。Phase 3 全应用 i18n 仍未授权。

## 1. 规则节点模型

- `RuleNode` 保留历史 `Remote *RemoteRule`，新增可选 `RemoteVariants *RemoteVariants`：`mihomo` 接受 `mihomo_yaml` / `mihomo_text` / `mihomo_mrs`，`singbox` 接受 `singbox_source` / `singbox_binary`，至少一侧非空。读取时按目标取用（`RemoteFor`），旧 `Remote` 继续对两个目标生效。
- `mihomo_mrs` 只允许 `matchKind` 为 `domain`（behavior `domain`）或 `ip`（behavior `ipcidr`）；与 `mixed` 组合返回 `UNSUPPORTED_CAPABILITY`。未知格式或缺少 URL 返回 `INVALID_INPUT`。
- 新增 `sourceKind = "geo"` 与 `Geo *GeoRule{Kind, Code, SingboxURL?}`：`Kind` 仅 `geosite` / `geoip`；`Code` 非空、长度 ≤128、仅允许 `[A-Za-z0-9._!-]`；可选 `SingboxURL` 必须是 http(s) 地址。Geo 节点不得同时携带内联条目、远程载荷或许可证字段。
- DNS 适用性保持保守：远程节点任一目标变体不是域名类即整体不参与 DNS；`geoip` 不属于 DNS 适用规则，`geosite` 可参与。Relayloom 自身不下载、不缓存、不内置 GeoIP/GeoSite 数据库。

## 2. Geo 数据源设置

- `WorkspaceSettings` / `SettingsUpdate` 新增 `geo GeoSettings`，持久化在既有运行时设置 JSON 中，不修改 SQLite `schemaVersion = 1`。
- 默认值：Mihomo 自动更新开启、间隔 24 小时（允许 1..720）；GeoIP / GeoSite / MMDB 指向 `MetaCubeX/meta-rules-dat` 最新发布地址；ASN 地址为空；sing-box 使用 `SagerNet/sing-geosite`、`sing-geoip` 的 `{name}.srs` 模板。
- 校验：地址必须为 http(s)、有主机、无用户信息/片段/空白/`#`、长度 ≤2048；sing-box 模板必须包含 `{name}`；空值合法，表示不向该目标下发该项。错误通过 `FieldIssue`（路径 `geo.*`，`OUT_OF_RANGE` 或 `INVALID_URL`）返回。
- `UpdateSettings` 应用 Geo 变更后沿用工作区变更信号与生成循环，自动重新生成配置与产物；`FullSnapshot` 携带 `Geo`，参与 `DependencyHash`。

## 3. 目标编译

- **Mihomo**：`rule-providers` 支持 `mrs` 格式；Geo 规则编译为 `GEOSITE,<code>,<tag>` 与 `GEOIP,<code>,<tag>,no-resolve`，UDP 兜底 REJECT 保护不变；`nameserver-policy` 支持 `geosite:<code>`，`geoip` 用于 DNS 时报 `TARGET_DNS_INCOMPATIBLE`。输出任一 Geo 规则时写入 `geodata-mode: true`、`geo-auto-update`、`geo-update-interval`，并按需写入 `geox-url`。
- **sing-box**：Geo 规则作为远程 `route.rule_set`（格式 `binary`）展开，地址取节点 `singboxUrl` 或按模板替换 `{name}`；沿用既有 `ResolveProviders` 的出口与引导环安全检查。地址为空或无法展开时报 `TARGET_RULE_INCOMPATIBLE`，DNS 中报 `TARGET_DNS_INCOMPATIBLE`，不会静默丢弃规则。
- 目标不支持的组合统一通过诊断码呈现，保持“生成失败有据可查、不静默降级”的既有约定。

## 4. 规则包（`.rlpack.json`）

- Schema v1：`schemaVersion`、`pack{id, region: global|cn|custom, name, description, author?, license?}`、`ruleNodes`、`ruleSets`，可选 `routingTemplates` 与 `dnsTemplates`。严格禁止代理节点、订阅地址与凭据；导入使用 `DisallowUnknownFields`，上限 2 MiB、500 个对象，并校验键唯一、成员引用、集合环、模板引用与 DNS 结构。
- 内置四个纯数据包，按区域分组：通用（局域网与私有地址、广告与追踪拦截 Geo、常见 AI 服务域名）与中国大陆（国内外分流基础包 Geo）。启动不写入任何内置包，`SeedDefaultPresetsIfNeeded` 保持停用，用户显式导入。
- `ResourcesService` 新增 `ListBuiltinPacks`、`PreviewImportPackFromFile`、`PreviewImportPackJSON`、`CommitImportPack`、`ExportRulePack`。导入按所选节点/规则集/模板提交，自动补齐规则集成员与被模板引用的集合，全部使用新 UUID 并记录定义事件；导出递归收集被引用资源，写入 `localKey` 并剥离工作区 ID 与修订号。
- 前端规则页以“导入规则包”取代“恢复默认规则集”：内置包按通用/中国大陆分组，支持文件与粘贴文本预览、逐项勾选、自动依赖提示；卡片与批量操作均提供导出入口。

## 5. 兼容与验证

- 旧节点仅含 `Remote` 时继续按原格式工作；Geo 与规则包均为增量能力，旧工作区无需迁移。未新增 Go 或 npm 依赖。
- 新增 Go 测试覆盖模型校验、DNS 适用性、Mihomo/sing-box Geo 编译、设置默认值/校验/清空/再生成、规则包校验/上限/预览/选择性导入/导出剥离；前端单测覆盖 Geo 设置与规则包选择辅助函数。
- 验收（2026-12-01）：`go vet ./...` 通过；`go test -tags production ./...` 179 项通过（19 个包）；`npm --prefix frontend test` 38 项通过；`npm --prefix frontend run build` 通过（含 TypeScript 类型检查）。Wails TS 绑定已重新生成。
