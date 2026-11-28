# 既有工程审计 · 0987e87

范围为此仓库的 Python 后端、Electron 宿主、React 页面、测试与正式 OpenAPI。下表按现行调用链记录处置。复用测试指保留脱敏输入或断言，并接到相应 G4 入口。

| 源码范围 | 当前行为与证据 | 处置 |
|---|---|---|
| `backend/src/relayloom/__main__.py`、`desktop/backend/launch.py`、`desktop/electron/{main,preload}.cjs` | Uvicorn、所有者管道、实例握手、具名 IPC、原生保存及退出闸门。`test_desktop_lifecycle.py`、`test_security.py` 和 `selfcheck-{owner,startup}.ts` 覆盖部分退出及边界。 | 废弃宿主实现，移植具名桥接、关闭窗口/退出、宿主中断及防越权断言。Wails、独立订阅和实例锁由 I01～03/I15 重建。 |
| `web/{app,security,session,settings,schemas,downloads}.py`、`web/routes/` | 本地管理 HTTP 含会话与鉴权、Host/Origin 及请求体限制、具名产物下载。`test_contract.py` 核对 OpenAPI、错误结构与下载类型。 | 历史契约保留。I03 重建管理 Binding/DTO，I15 只开放订阅。移植请求限制、脱敏和下载文件名断言。 |
| `application/{sources,common}.py`、`core/{subscriptions,nodes,node_links}.py` | 识别 YAML/JSON `proxies`、原始 URI、Base64；旧来源保存单 URL 或内联节点；VLESS、VMess、SS、Trojan、Hysteria2 部分参数有严格检查。入口级原始记录、复合 request identity、统一连接定义及参数保真没有一起建模。`test_sources.py`、`test_issue44_subscriptions.py`、`test_issue45_node_links.py`、`test_vless_transports.py` 对应。 | 直接复用合成 fixtures 和表驱动边界；语义移植协议解析、失败分类、脱敏与幂等；I04/I05 重建模型和刷新事务。 |
| `core/references.py`、`application/configs.py` | 从原有状态派生引用，旧配置保存来源和策略修订；引用中来源或策略修订删除返回 409。`test_configs.py`、`test_i01_references.py`、`test_issue42_removal.py`。 | 移植反向依赖及诊断用例。I05/I06/I10 重新实现 ID、所有权、确认删除和悬空引用。 |
| `core/{policy,policy_seed,personal,regions,rehearsal}.py`、`application/{policy,personal}.py` | 单份计划带版本、个人规则及旧分组语义；静态流量预演和遮蔽检查有用，不能作为内核运行证明。`test_policy.py`、`test_personal_rules.py`、`test_placeholders.py`、`test_rehearsal.py`、`test_geo_template.py`、`test_ad_block.py`、`test_static_templates.py`。 | 移植匹配、校验和错误 fixture。I06～10 重建独立规则节点、规则集、组、分流、DNS、绑定及复制。旧统一模板、个人层和地区筛选作为历史；内置名单需单独审查来源和许可。 |
| `adapters/{assets,common,mihomo,models,singbox}.py`、`shared/{capabilities,errors}.py` | 独立目标描述、YAML/JSON 写出、节点 URI/二维码、目标级失败。旧结构包含 provider 占位、模板默认值、旧组及 DNS 语义。`test_fixed_selection.py`、`test_reject_fallback.py`、`test_udp_no_direct.py`、`test_issue46_singbox.py`、`test_filenames.py`。 | 移植字段拒绝、保真及稳定名称断言，I11～13 重建 IR 和各编译器；不复用旧模板内置回退、旧格式枚举或 QR 分发路径。 |
| `application/{generation,versions,exit_gate}.py`、`storage/releases.py` | 手动生成、每目标暂存/写入、独立诊断及旧不可变版本下载；版本/ZIP 对应旧产品。`test_generation.py`、`test_config_generation.py`、`test_issue41_generation.py`、`test_review_fixes.py`。 | 移植拒绝陈旧任务、重启中断、校验/半写保护及失败注入；I14/I15 重建自动 dirty 调度、最近有效产物、文件和稳定订阅。 |
| `storage/{workspace,secrets_store}.py` | 文件状态、实例锁、状态预检、加密盒、状态/产物完整性检查。`test_i01_preflight.py`、`test_security.py`。 | 移植拒绝未知/损坏格式及拒绝部分恢复断言；I02 使用新 SQLite 和本地密钥，无旧格式导入。 |
| `app/{AppShell,ThemeProvider,router,startup}.tsx`、`index.css`、`features/ui.tsx`、`features/policy/dnd.tsx`、托盘图 | 壳层、主题、通用提示、拖拽；现行启动上下文及路由绑定旧页面。 | 可直接复用独立样式、资源、拖拽和提示组件的适用部分，改用 G2 信息架构与可访问性基准；旧启动、路由及状态查询重建。 |
| `features/sources/SourcesPage.tsx`、`features/configs/ConfigManager.tsx`、`features/policy/*`、`features/{generation,releases}` | 来源、旧配置/策略/规则/组/DNS 编辑，手动生成和版本界面；`draftStore` 保存旧策略草稿，`dnsPreview` 用旧目标推导。 | 移植表格编辑、键盘、草稿和校验交互；I17 以 G2 原型和新 DTO 重建，废弃旧版本页、手动发布、旧模板与相应草稿结构。 |
| `api/client.ts`、`api/generated/openapi-types.ts`、`types.ts`、`main.tsx`、`selfcheck*.ts[x]`、`scripts/{build-portable.py,stamp-exe-version.mjs,tests/release-refresh.tsx}` | Electron IPC 客户端、手工派生类型、旧 selfcheck 入口及便携包构建。`package.json` 部分 selfcheck 仍指向已删除脚本。 | I01/I03/I17/I18 重建构建、生成绑定和 smoke；移植客户端故障、退出、刷新和产物反馈场景。无需运行正式打包即可审计。 |

## 可复现核对

- 2026-11-28，Windows x64，Python 3.14.7。首次完整回归为 `1 failed, 379 passed, 1 warning in 87.43s`。唯一失败 `test_contract.py::test_design_copy_is_byte_identical` 仍读旧 `docs/design/api-contract.yaml`。修正测试路径后复跑为 `380 passed, 1 warning in 103.90s`。`docs/technical-design/api-contract.yaml` 与 `contracts/openapi.yaml` 的 SHA-256 同为 `A9ED0D85D6C5D1C5120E56C978D7B7F4CD1A5FA464DC862D25C4039F244E7387`。 [复跑命令](../../G3-02-validation-results.md)
- 用 `git ls-files backend/src backend/tests desktop/src desktop/electron desktop/backend desktop/scripts` 获取范围，以正式 OpenAPI 的路径和现行调用链核对模块。上述处置以模块/关键用例为粒度，局部组件的实际搬运、第三方资产来源及依赖许可证在正式复用前分别确认。
