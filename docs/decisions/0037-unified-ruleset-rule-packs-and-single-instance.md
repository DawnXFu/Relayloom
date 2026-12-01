# 0037 · 单层规则集收敛、纯规则包重构与桌面单实例

2026-12-01 · 用户经过需求对齐与评审后，正式批准本决定并授权实施（交由 Codex 执行代码重构与验证，完成后整理提交仓库）。本决定修订 [PRD v2.2](../requirements/PRD-v2.2.md) 与 [MVP v2.2](../requirements/MVP-v2.2.md) 中 `RS-01～06`、`M-04/M-05` 的双层规则模型表述，并取代 [0029](0029-g5-anytls-bundled-kernel-and-presets.md) §3 的 `preset` 来源类型与 [0035](0035-geo-rules-and-rule-packs.md) §4 的旧规则包结构；ProxyGroup 的公共/私有及嵌套语义不变。

## 1. 全局单层「规则集（RuleSet）」模型（全新设计，不做旧数据迁移）

- **合并双层概念**：取消 `RuleNode`（规则集节点）与 `RuleSet`（规则集）的拆分，全应用统一为单一资源概念 **「规则集（RuleSet）」**，并取消规则集之间的嵌套引用。
- **规则组合方式**：每个规则集独立承载单一规则来源；当一条分流规则需要命中多个规则集时，直接在分流策略分类的 `ruleSetIds` 中多选（OR 组合）；DNS 策略通过多条 `DNSMatch` 规则分别引用适用 DNS 的规则集。
- **4 种来源类型**：规则集只保留 `manual`（手工输入）、`file`（本地文件导入）、`remote`（远程 URL，兼容单 `remote` 与双目标 `remoteVariants`）、`geo`（`geosite` / `geoip`）。彻底移除遗留的 `preset` 只读来源、`PRESET_LICENSE_REQUIRED` 与 `BuiltinPresetPacks` / `IsAuditedPresetAtoms`。
- **全新实现不迁移旧数据**：当前处于预发布 Demo 阶段，不保留 `rule_node` 与复合 `rule_set` 的历史数据迁移逻辑；领域模型、SQLite 持久化、墓碑标签（`tombstone_label`）、影响预览/删除、目标编译、桌面服务接口与前端页面统一收敛到 `RuleSet`。
- **前端规则页收敛**：取消「规则集节点 / 规则集」双标签页，统一为单列表「规则集」管理界面（支持搜索、新建/编辑、复制、单删/批量删除、导出规则包、导入规则包）。

## 2. 纯规则包（`.rlpack.json`）职责与导入/导出交互

- **纯规则职责边界**：规则包只负责可移植的规则资产，不再携带 `routingTemplates` 与 `dnsTemplates`（分流与 DNS 模板继续由各自策略页面独立维护；后续面向“现成配置套用/第三方配置导入”的「配置模板」另立设计在配置页推进，不混入规则包）。
- **精简 `.rlpack.json` Schema**：
  - `RulePack`：`{ schemaVersion: 1, pack: RulePackMeta, ruleSets: RulePackSet[] }`。
  - `RulePackSet`：`{ key, name, atoms?, remote?, remoteVariants?, geo? }`，直接承载规则集内容，严禁代理节点、订阅地址、凭据及未知字段（保持 `DisallowUnknownFields`、2 MiB 上限与 500 对象上限）。
- **内置包 vs 外部包导入权限**：
  - **内置规则包**：导入弹窗列表行直接提供「导入」一键整包导入按钮；点开「查看详情」为**纯只读预览**（展示规则集清单与来源/条目摘要，**无复选框、禁止拆选**）。
  - **外部 `.rlpack.json`（文件/粘贴 JSON）**：保留逐项勾选规则集的选择导入能力。
  - 导入弹窗隐藏不存在的策略模板占位提示。
- **重复导入同名检测**：规则包导入后一律生成带新 UUID 的本地独立可编辑规则集（不与内置包绑定同步）。导入前检测工作区是否已存在同名规则集；若存在同名项，明确提示用户选择「跳过同名项」或「仍创建新副本」。

## 3. 按三类规则源划分的 3 个内置标准规则包

对齐规则集的三种核心规则源，内置提供以下 3 个标准规则包（启动时依然不自动写入工作区，仅由用户显式导入）：

1. **`builtin-remote` · 标准规则包 · 远程规则集版（推荐）**
   - 无需整库 `geosite.dat`，直接按 `remoteVariants` 为每个主流分类配置双端高性能二进制规则链接：
     - Mihomo 侧：`format: "mihomo_mrs"`，指向 `MetaCubeX/meta-rules-dat` 的 `meta` 分支（`geo/geosite/*.mrs` 与 `geo/geoip/cn.mrs`）；
     - sing-box 侧：`format: "singbox_binary"`，指向 `SagerNet/sing-geosite`（`rule-set/geosite-*.srs`）与 `SagerNet/sing-geoip`（`rule-set/geoip-cn.srs`）。
   - 含内联离线必通的「局域网与私有地址（LAN）」以及 17 个双端通用主流分类：广告与追踪拦截（`category-ads-all`）、AI 服务（`category-ai-!cn`）、即时通讯 Telegram（`telegram`）、社交平台 X/Twitter（`twitter`）、流媒体 YouTube（`youtube`）、Netflix（`netflix`）、Disney+（`disney`）、音乐 Spotify（`spotify`）、开发平台（`category-dev`）、Google（`google`）、Apple（`apple`）、Microsoft（`microsoft`）、游戏平台（`category-games`）、海外学术（`category-scholar-!cn`）、中国大陆域名（`cn`）、中国大陆 IP（`geoip:cn`）、境外域名（`geolocation-!cn`）。
2. **`builtin-geo` · 标准规则包 · Geo 解析版**
   - 包含内联「局域网与私有地址（LAN）」与上述同款 17 个主流分类的 `geo` 规则集，Mihomo 侧编译为 `GEOSITE`/`GEOIP`（联动设置页 Geo 数据源），sing-box 侧按设置页模板展开 `.srs`。
3. **`builtin-offline` · 标准规则包 · 纯本地离线版**
   - 零外网请求、零 Geo 依赖，全部条目以 `manual` 内联方式保存，导入后明文可见可改。
   - 包含完整的「局域网与私有地址（LAN）」。专项常用分类取自 MIT 许可的 `v2fly/domain-list-community` 快照。广告拦截、中国大陆域名/IP、境外常用域名使用精简清单，完整分类可通过远程版或 Geo 版取得。
   - 在 `pack.license` 与 [许可清单](../implementation/I18-licenses.md) 中注明 MIT 上游来源与许可归属。
4. **策略页模板联动更新**：分流策略页的独立模板（如中国大陆标准分流模板）同步更新为按新内置规则集名称关联（例如“中国大陆直连”同时关联 `中国大陆域名` 与 `中国大陆 IP`，并覆盖广告、AI、流媒体、开发等常用分类）。

## 4. 桌面应用单实例与窗口唤醒

- 在桌面宿主入口（[main.go](../../cmd/relayloom/main.go)）启用单实例保证（基于 Wails v3 `SingleInstance` 或 Windows 命名互斥锁与唤醒机制，且**必须在获取 SQLite 工作区文件锁之前**生效）。
- 当已有 Relayloom 实例在运行时，再次启动新进程禁止弹出 `workspace startup refused: acquire workspace lock` 错误框或重复启动，改为唤醒已有实例窗口（含从系统托盘恢复显示并聚焦），新进程正常退出（返回码 `0`）。

## 5. 后续与提交要求

- 完成后清理多余临时代码/遗留绑定/废弃词典键，执行 `node locales/merge.mjs`、Wails TS 绑定生成与零 diff 检查、`go vet ./...`、`go test -tags production ./...`、前端单测与构建，并在工作区整洁状态下提交到本地 Git 仓库（不擅自推送远端）。

## 6. 实施与验证（2026-12-01）

- SQLite 继续使用 schema v1，在 `rule_set` payload 中保存单层模型。分流多选保持 OR，DNS 仅接受无 CIDR 的内联规则集、所有已配置载荷均为域名的远程规则集及 GeoSite。外部包限制 2 MiB、500 个规则集和每集 10,000 条，拒绝未知字段。同名检查与写入在工作区服务锁内执行，首次返回冲突时工作区零写入，确认后单事务提交。
- 远程版的 34 个 `.mrs` / `.srs` URL 均返回 HTTP 200。已按上游公开许可更正远程版元数据中的 MIT 标注。MetaCubeX 仓库与 SagerNet 转换工具属于 GPL-3.0 系列，便携包仅交付远程 URL。离线版使用 `v2fly/domain-list-community` 修订 `929dd312c5623cffd099c09e3a9b771a8641cbbe`，随包附原始 MIT 许可。 [许可清单](../implementation/I18-licenses.md)
- Windows 在打开 SQLite 前认领当前登录会话及用户的命名事件。Wails v3.0.0 的 Windows 单实例通知窗口有初始化间隔，命名事件可保留首窗显示前的唤醒请求。Go 测试覆盖真实子进程唤醒、待处理信号与 `Show → Restore → Focus` 调用顺序。独立数据目录和窗口类的原生 Windows 测试中，主窗口关闭后隐藏至托盘，第二进程以 `0` 退出，原 HWND 恢复显示并成为前台窗口。

| 内置包 | 规则集 | 内联条目 | 定义 JSON | 中文 JSON | 英文 JSON |
| --- | ---: | ---: | ---: | ---: | ---: |
| `builtin-remote` | 18 | 11 | 7,202 B | 7,084 B | 7,142 B |
| `builtin-geo` | 18 | 11 | 2,314 B | 2,173 B | 2,215 B |
| `builtin-offline` | 18 | 6,627 | 301,135 B | 301,072 B | 301,118 B |

三包均通过 `ValidateRulePack`，紧凑 JSON 字节数均小于 2 MiB。

| 命令 | 实测结果 |
| --- | --- |
| `node locales/merge.mjs` | 15 个分片，双语字典各 1,760 键 |
| `go vet ./...` | 通过 |
| `go test -tags production ./...` | 通过。另以 `-count=1 -json` 复跑，15 个测试包共 199 项通过，其中顶层 125 项、子用例 74 项 |
| `npm --prefix frontend test` | 47 项通过，失败、跳过均为 0 |
| `npm --prefix frontend run build` | TypeScript 检查和 Vite 构建通过，转换 3,269 个模块。构建输出包含 Ant Design 指令和 Vite 分块体积警告 |
| `pwsh -NoProfile -File scripts/package-windows.ps1` | 隔离源码副本内通过，Wails 绑定零 diff，Windows x64 便携包 5 个文件通过 SHA-256 校验。原候选目录首次打包遇到运行中 EXE 占用 |

Chrome 中英文各走查了规则单列表、内置详情只读、整包直接导入、外部逐项选择及同名跳过和副本。浏览器使用模拟 Wails 桥接，原生服务的校验与写入由真实 SQLite Go 测试覆盖。候选位置与摘要见 [G5 验收计划 §1.7](../validation/G5-PLAN.md#17-2026-12-01-第六次重打包记录0037)。
