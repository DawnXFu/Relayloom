# 桌面应用

当前工作台是 Electron + React + Vite，五个页签：配置管理、来源、统一策略、生成检查、配置版本。配置以有序来源和固定策略修订生成 Mihomo YAML、sing-box JSON、节点链接与二维码；默认选择全部三个目标。sing-box JSON 使用 loopback-only `127.0.0.1:2080` mixed inbound，只映射可忠实表达的策略语义，遇到不支持项时仅 sing-box 目标失败并显示诊断。默认 `geo-split` 的三个规则源没有 `singbox_url`，默认三目标生成因此会是 `partial`（Mihomo 与节点链接成功，sing-box 因活动规则集缺少 URL 失败）；补齐 URL 后仍会因默认 GeoIP 与三个默认解析器失败。没有设备实体、历史发布页或自动恢复指针。FastAPI 为受限主进程管理的内部业务进程。产品不依赖网页、Next/Vite 服务或旧 CLI/Sub-Store。

旧版 ACL4SSR 离线模板与内置广告名单已退役。开启过旧广告选项的策略加载时会显示提示，再次生成时会记录警告。需要在线名单时可以按实际用途配置规则来源。[决策 0009](../docs/decisions/0009-retire-bundled-rule-snapshots.md)

- [当前架构与开发入口](../README.md)
- 冻结的桌面桥接与生命周期接口（旧仓库归档）
- [验收报告](evidence/report.json)、[Issue #44 客户端导入记录](evidence/issue44-client-import-report.json)（[v2rayN 截图](evidence/issue44-v2rayN-import.png)）、[强杀恢复报告](evidence/owner-report.json)、[内核握手报告](evidence/kernel-handshake-report.json)、[DNS 失败与 IPv6 落点报告](evidence/dns-failure-ipv6.json)

## 开发

仓库根目录运行 `uv sync --project backend`、`npm --prefix desktop ci`，然后：

```powershell
npm --prefix desktop run typecheck
npm --prefix desktop run build
npm --prefix desktop start
npm --prefix desktop run contract:check
```

解释器默认从 backend/.venv 选取，开发时可用 PC_PYTHON 覆盖。程序加载本地 dist 资源，保存使用原生对话框。

## 模块与数据

| 路径 | 用途 |
|---|---|
| src/app、src/features | 本地路由、主题、启动状态和五页交互 |
| src/api/client.ts、src/types.ts | 类型化具名操作；HTTP 类型由契约生成 |
| electron/main.cjs、preload.cjs | 单实例、窗口/托盘、后端归属、受限 IPC、会话、下载与退出 |
| backend/launch.py | 后端启动、随机端口与身份报告、所有者管道 |
| scripts/selfcheck*.mjs | 真实 Electron 验收编排 |
| scripts/stamp-exe-version.mjs | 写入产品名/版本资源，替换 Electron 框架身份 |
| checks*.manifest.json | 各轮固定检查清单 |

正常产品目录为 `%LOCALAPPDATA%/ProxyConverterStack/{data,logs,profile}`。业务密钥、状态和产物属于同一整体；程序目录可替换，数据不随程序目录删除。首次启动创建空数据；若当前产品目录有 schema 1 状态，启动会在 workspace 锁内备份旧状态并原子迁移为 schema 2，保留历史版本目录和产物字节。不会读取或迁移旧 runtime。关闭窗口保持原窗口和草稿，托盘恢复；没有托盘时不能隐藏失联。

配置保存与重开走 `configs.*`；生成请求显式携带 `config_id`、`config_revision`、可选 `targets` 与 `retry_of`，传输重试保留请求体及 Idempotency-Key。只有选择节点链接或 sing-box 目标时，任务才开始抓取配置引用的订阅，两个目标使用该任务共享的快照；只生成 Mihomo 时不取数。抓取或解析失败时使用最新可用的加密快照，页面显示快照时间和脱敏原因，无可用快照时只失败依赖它的节点链接和 sing-box 目标。失败目标重试创建新任务并按目标需要重新抓取。`system.session` 在启动时校验 `api_version: "2"` 并返回目标能力表，不把 CSRF 交给渲染端；版本不匹配会拒绝进入就绪状态并提示整包更新。刷新和恢复窗口只观察，不自动重提。退出准入与生成准入共用后端闸门；Electron 所有者管道在主进程死亡时触发后端 EOF 退出，重启恢复中断任务和已发布目标。

下载由主进程具名操作完成；saved、cancelled、failed 分别呈现，取消不算成功，保存失败不修改已发布版本。单产物可在发布后立即下载，整包 ZIP 仅在版本 `complete` 后可用，默认名为 `version-<id>.zip`；二维码是受控 PNG data URL。版本页按配置名和修订列出不可变版本、目标状态及产物；回退通过下载旧版本并在客户端手动重新导入。

## 合成验收

```powershell
$env:PC_EXPERIMENT_PYTHON=(Resolve-Path backend/.venv/Scripts/python.exe).Path
npm --prefix desktop run selfcheck
npm --prefix desktop run selfcheck:issue40
npm --prefix desktop run selfcheck:issue46
npm --prefix desktop run selfcheck:issue43
npm --prefix desktop run selfcheck:version-mismatch
npm --prefix desktop run selfcheck:owner
```

所有 PC_EXPERIMENT 接缝只在带 --pc-experiment=1 的验收进程使用。正常模式忽略假保存位置、假保存结果、合成数据目录和生成阶段门；默认没有阶段延时。自检把整个产品根放在独立合成目录，不读取真实节点或产品数据。

| 轮次 | 固定检查数 | 核验 |
|---|---:|---|
| workbench:saved | 23 | 配置页、session 2、移除操作拒绝、真实 DownloadItem 产物/ZIP 保存 |
| workbench:cancel | 23 | 原生下载取消不报成功，不生成落盘结果 |
| workbench:fail | 23 | 原生下载写入失败可见，版本产物仍可读 |
| restart:saved | 25 | 退出重启后配置持久化与单后端 |
| startup-failure:real | 8 | 外部持锁时可见失败、日志、重试、不接管占用者 |
| startup-version-mismatch:real（单独运行） | 6 | 真实后端握手后，仅实验模式将 `/session.api_version` 改为 `"1"`；启动拒绝并回收后端，屏幕显示 `API_VERSION_MISMATCH`、整包更新提示，工作台数据不加载 |
| issue40:saved | 15 | 配置页保存/重开、逐目标生成、配置版本与 Electron DownloadItem 保存 YAML |
| issue46:saved | 12 | JSON 策略编辑器保存 sing-box 兼容策略、只选 sing-box 生成、核对状态与 Electron 下载 JSON |
| issue43:saved | 12 | 用 schema 1 工作区启动真实 Electron，打开迁移后的旧任务和版本，并通过 DownloadItem 保存旧 YAML |

五轮基线总计 102 项；`issue40:saved` 单独固定 15 项，`issue43:saved` 单独固定 12 项，版本不匹配单轮固定 6 项，证据见 [报告](evidence/api-version-mismatch.json)；截图按自检约定保留在隔离产品目录的 `data/selfcheck/startup-version-mismatch-real.png`。任一缺 id、额外 id、数量不符、断言失败或进程异常退出，该轮都失败。#42 清除了旧迁移用例；#43 的独立自检从真实 schema 1 状态启动，并在桌面历史页打开迁移任务/版本后保存旧产物。

selfcheck:owner 在七个生成阶段分别强杀 Electron 主进程，检查所属后端回收、重启显示 interrupted/诊断、已发布版本保留、不自动提交、手动重提成功与正常退出；另覆盖托盘构造失败后的真实关闭事件。单实例检查覆盖启动中、可见、隐藏、最小化，并从不同 cwd 启动第二个进程，要求原窗口恢复且后端不新增。

## 验证边界

「生成检查」的统一方案场景预演基于将要导出的 YAML，是否执行按渲染结构判定：三份规则源 `foreign-domain`、`cn-domain`、`cn-ip` 齐全且兜底 `MATCH,REJECT` 才套这组场景（当前 `geo-split-mihomo-v5`），改文档名不影响；旧版结构与仅节点交付不预演、照常导出。预演不连接真实代理或读取客户端增强配置。动态规则集命中与组成员可用性需另验。2026-11-20 确认：代理组有候选节点、但全部掉线时，命中该组的新连接须明确 `REJECT`；尝试坏节点后拨号失败、回退 `DIRECT` 或借用组外节点均不通过。空组的 `empty-fallback: REJECT` 不证明全掉线语义；此项仍是 [#30](https://github.com/DawnXFu/proxy-converter-stack/issues/30) 的发布门槛。#37 的最终客户端与交付验收不替代 #22 的独立机器验收。

2026-11-20 本机复验 [#30](https://github.com/DawnXFu/proxy-converter-stack/issues/30)：用 App 生成的组图、Mihomo Meta v1.19.33 与回环夹具；关闭外部 DNS 和规则源，用一条精确 IP 规则把探针送进 `STREAMING`。唯一候选已被控制接口标记为 `alive: false`，但 `STREAMING-AUTO` 仍显示该节点，TCP 与 UDP 均记录 `dial STREAMING … connect error`。对照把同一测试规则的目标换成 `REJECT`，两种协议均记录 `using REJECT`。两个场景的目标都未收到数据，说明「目标没收到」不能证明明确拒绝。本机 `alpha-69c1631` 同样复现。对照规则只用于区分观测结果，不是产品修复。此轮探针和两份原始记录留在本机忽略目录 `tmp/`（`probe-mihomo-all-down.py`、`mihomo-all-down-observation.json`、`mihomo-alpha-all-down-observation.json`），不属于便携包证据，也不能替代完整验收。

详细结果及未验证清单以报告为准。DOM 驱动是真实桥接/后端，但没有注入 OS 输入法或指针拖拽。保存三态测试使用接缝驱动真实 DownloadItem，没有点击 Windows 保存框；真实托盘菜单、强制退出对话框未自动点击。五轮套件的启动失败轮只覆盖持锁；启动超时另由 check-startup-timeout.py 覆盖，报告见 evidence/startup-timeout-report.json。错误解释器、外来握手分支未注入。断电发生在单次 OS 写入或清单/任务状态切换间隙也未注入。

源码运行、冻结包本机验证和无开发环境机器验收分别记录；便携包与最终 A01–A17 验收见 #22，不从前面的自动检查推导通过。

正常退出还要求后端实际退出码为 0；应用退出码不能掩盖后端异常。回归检查：使用开发解释器运行 `desktop/scripts/check-owner-exit.py`。所有者线程采用无缓冲 fd 读取，避免解释器关闭时与 BufferedReader 锁冲突。

自检模式关闭渲染定时器后台节流，以避免窗口遮挡/隐藏拖延测试时钟；原生窗口隐藏与后端真实阶段门仍照常执行。正常产品模式保留 Chromium 节流设置。

### 地区筛选与固定选择（#35）

使用 App 生成的配置与 Mihomo Meta v1.19.33，在独立目录用回环订阅和回环代理验证。AC2 检查地区白名单、按名排除与新节点动态纳入，AC4 检查掉线、删除、同名回归和带缓存重启。删除后主组立即显示 `AI-AUTO`，自动测速组可能短暂沿用旧节点。探针记录首次请求与收敛后的实际出口。重启场景先让订阅返回 HTTP 503，再验证候选与固定选择由客户端缓存恢复。

```powershell
backend/.venv/Scripts/python.exe desktop/scripts/kernel-handshake/check-region-selection.py
```

结果见 [地区筛选与固定选择报告](evidence/region-selection-report.json)。脚本保留生成的组和筛选字段，测试配置关闭 TUN 与 DNS，并用受控回环端点替换外部依赖。若一次订阅刷新经过筛选后没有任何候选，Mihomo 会把它视为一次更新失败，已有的 provider 候选会沿用上一次成功结果。删除场景以订阅成功刷新、节点确实从候选中移除为前提。

### 内核解析边界（#32 AC4）

App 侧 422 是导入路径的严格校验，不是内核的行为。用本机 mihomo v1.19.33 实测（只运行、不改内核）：非法 uuid 被替换成 `UUIDv5(uuid.Nil, 原文)` 静默发出；`flow` 短于 16 字符时内核跳过检查直接丢弃；未知 `network`（`splithttp`）照常加载并按纯 TCP 的 VLESS 发包；只有长度 ≥16 且不等于 `xtls-rprx-vision` 的 `flow` 才会加载失败（`unsupported xtls flow type`）。所以不承诺任意 URI 在内核侧完整保真，`-t` 或配置加载成功也不算握手证明。

五组合真握手的重跑入口与解析边界实证：

```bash
backend/.venv/Scripts/python.exe desktop/scripts/kernel-handshake/run.py
```

它用本产品生成的 `mihomo_yaml` 产物喂真实内核，受控回环服务端逐字段记录 SNI/ALPN、WS 的 path 与 Host、gRPC 的 serviceName、VLESS 头；退出码 0 表示五组合全部真握手且逐字对齐。报告见 [内核握手报告](evidence/kernel-handshake-report.json)，pytest 侧由 `backend/tests/test_kernel_handshake_report.py` 守住报告不漂移。

### DNS 失败与 IPv6 落点（#34）

`desktop/scripts/kernel-handshake/check-dns-failure-ipv6.py` 用应用自己生成的配置起 Mihomo Meta v1.19.33，把全部 DNS 池指到本机受控 UDP 上游，分别制造 NXDOMAIN／SERVFAIL／无应答超时和一个正常应答，经 SOCKS5 观察真实落点；同一轮还覆盖 fake-ip 查询期应答、IPv6 未知／link-local／ULA 判定，以及混合 A 记录只按单个解析地址判定。结果见 [DNS 失败与 IPv6 报告](evidence/dns-failure-ipv6.json)（runs+checks 共 10 项，全部通过），复跑：

```bash
backend/.venv/Scripts/python.exe desktop/scripts/kernel-handshake/check-dns-failure-ipv6.py
```

需要本机有 mihomo（`PC_MIHOMO` 或已知安装路径）。多 A／AAAA 的判定粒度、fake-ip 下域名与 IP 规则各看什么、客户端自带 DNS 和 TUN／系统代理接管的边界，汇总在 三态落点边界报告（旧仓库归档）。

## 便携包构建与本机验证（#22）

构建机先完成上述依赖安装，再运行 `npm --prefix desktop run package:dev`。
该命令使用后端冻结依赖及固定 PyInstaller 6.22.3，先检查类型并生成前端，再按允许列表组装 Electron、本地资源、onedir 后端、契约和依赖许可。临时区使用短路径避免 Windows MAX_PATH；最终 ZIP、SHA256 和路径索引保存到 `tmp/portable/`，最新结果见 `tmp/portable/latest.json`。包内 BUILD-MANIFEST.json 记录提交、脏状态、工具和依赖版本及源文件摘要；FILES-SHA256.json 记录实际分发文件。

开发包标记 dev，不是正式发行。省略构建器的 `--development` 时，必须是干净且已打标签的提交，否则在组装前拒绝；构建流程不会自动提交、创建标签或上传资产。当前产品版本统一为 0.2.0。

打包后的 `ProxyConverter.exe` 在组装阶段用 `scripts/stamp-exe-version.mjs` 重写版本资源：ProductName 为 Proxy Converter，FileVersion 为 0.2.0.0，ProductVersion 为 `0.2.0-dev+<提交短哈希>`，FileDescription/OriginalFilename 同步替换，不再保留 Electron 框架的 44.10.0 与 electron.exe 身份。ZIP 条目时间统一取源提交时间，不再沿用 Electron 载荷里的 1980-01-01，因此解压后的文件时间反映构建来源而不是框架包时间；同一提交内容重复构建得到相同条目时间。

本机验收入口（以下路径参数使用构建机的绝对路径）：

```powershell
python desktop/scripts/verify-portable.py <latest.json中的package路径> --node <node.exe> --fixture-python <后端测试解释器> --full
```

验收控制器使用构建机工具；被测 App 使用随包后端，PATH 只保留 Windows 系统目录。它在独立临时目录复制两份程序，验证中文/空格路径、明确拒绝写入程序目录的 ACL、正常模式不接受实验重定向、不同程序目录单实例、强杀后的归属回收、完整业务套件与七阶段异常恢复。替换目录后读取原合成数据并手动再生成，以验证既有加密凭据可用且旧密钥/产物摘要不变。它不清理或读取真实产品数据，旧 runtime 保护只使用隔离哨兵。

构建记录为 [便携构建报告](evidence/portable-build-report.json)。运行报告分别为 [本机便携验收](evidence/portable-local-report.json)、[冻结业务套件](evidence/packaged-report.json)、[冻结强杀恢复](evidence/packaged-owner-report.json)。源码报告保留为独立证据，不被冻结包报告覆盖。

来源命名空间与 #40 配置绑定生成由 `desktop/scripts/check-provider-namespace.py` 复现，报告为 [provider 命名空间报告](evidence/provider-namespace-report.json)：零设备时用后端配置/生成/版本 API 下载 Mihomo YAML，关闭后端后把订阅指到本机 HTTP 源；真内核首次加载及 controller 强制刷新各发一次请求，从内核 controller 与 `providers/` 缓存核对配置级地区/排除覆盖、来源名前缀、规则尾序及 REJECT 兜底。只替换隔离验收夹具中的外部规则 URL 与 DNS，不改生成的路由规则和 provider 筛选。需要本机有 mihomo（`PC_MIHOMO` 或已知安装路径），跑法：

```powershell
uv run --project backend python desktop/scripts/check-provider-namespace.py
```

| 父规格 | 本机证据及限制 |
|---|---|
| A01 | 仅本机受限 PATH；用户暂时没有无开发环境机器，独立机器标准用户验收待补 |
| A02–A04 | 包内 Electron/冻结后端、四页和业务五轮套件；没有独立 Node/Next/Vite 服务 |
| A05 | 真实 DownloadItem 的成功/取消/写入失败、内容/中文名/二维码；Windows 原生保存框点击仍待人工 |
| A06 | 窗口隐藏/恢复、草稿保留、托盘失败关闭分支；真实托盘菜单点击待人工 |
| A07 | 启动中/可见/隐藏/最小化、不同程序目录互斥；不是实际两代正式版本 |
| A08 | 生成/取消/退出闸门和实际后端 exit 0；后端竞争另由测试覆盖 |
| A09 | 七阶段主进程强杀恢复、外部持锁启动失败及独立启动超时回归；断电写入间隙未注入 |
| A10–A11 | 桥接允许列表、认证/CSP/权限等自检与后端测试；敌意 iframe 实攻等历史边界仍保留 |
| A12 | 外部数据目录、程序目录写入拒绝及旧目录哨兵；没有触碰真实运行数据 |
| A13 | 本机中文/空格和两个程序目录；新机器环境仍待补 |
| A14 | #21 清退提交及文档/依赖审计 |
| A15 | 允许列表、全部文件摘要、敏感哨兵未入包且旧哨兵原位不变 |
| A16 | 同 schema 的目录替换、旧密钥/产物摘要及再生成；真实版本/schema 迁移不在本次证据内 |
| A17 | 日志脱敏检查、统一版本、ZIP SHA256、工具/依赖/许可清单；无正式发布资产 |

手动使用：解压开发 ZIP 后双击 ProxyConverter.exe。退出旧 App 后再更换程序目录，数据继续留在 LocalAppData，备份需同时保留状态、密钥和产物。当前没有自动迁移旧网页数据，也没有承诺跨 schema 回退。

## #22 收敛与关闭条件

首版不改变业务 schema，父规格明确排除 schema 迁移工具；跨 schema 迁移不是本项关闭前提。同 schema 的目录替换证据不能写成两代正式版本验收。正式发布另行执行，不因完成验收而自动提交、打标签或上传 Release。

剩余验收统一记录到 #22，绑定所测 ZIP SHA256、Windows 版本、标准用户权限及结果；失败时记录复现步骤和脱敏日志，不读取或清空真实数据：

1. 在无 Node/Python/uv 的独立 Windows 11 x64 标准用户环境，用 [本机候选包索引](../dist/portable/latest.json) 指向的 ZIP，核对 SHA256 后解压到中文/空格路径。用合成数据完成五页工作流：添加来源 → 保存策略 → 创建配置 → 逐目标生成 → 下载旧版并手动重新导入；确认没有 Next/Vite 服务和外部开发依赖。不得用已有生产数据替代验收夹具。
2. 人工操作原生保存框：保存配置产物、版本 ZIP、二维码，核对中文名；取消后无成功提示，写入失败有错误且已发布配置保持可读。
3. 人工关闭窗口到托盘、恢复草稿、打开日志、生成期间请求退出被阻止、取消至终态后退出；重启并确认无进程或锁残留。
4. 在独立环境执行程序目录不可写、换目录保留合成状态/密钥/产物、两个程序目录重复启动单实例，以及异常恢复检查。已有本机报告可作对照，不能替代该环境的结果。
5. A09 启动超时回归使用 `python desktop/scripts/check-startup-timeout.py <便携包目录>`：超时后所属后端必须释放数据锁。此项是故障注入，使用独立合成目录；不代表原生 UI 人工验收。其他未注入分支继续按上面的验证边界记录。

以上有证据通过、A01–A17 无未解决的必要验收项后方可关闭 #22；再核对父规格 #14 的整体完成条件。断电单次写入间隙等未注入风险仍需如实保留，不能据阶段强杀测试宣称已覆盖。

2026-10-18 本机收尾：最终开发包的固定九项全部通过，冻结业务 276/276、七阶段恢复 15/15；后端独立回归 247 passed，类型/构建/契约检查通过。运行报告绑定最终文件清单及构建清单 SHA256；构建报告记录 ZIP SHA256。#22 保持开放，独立机器及原生菜单/保存框人工验收待补；本项未提交、未打标签、未上传 Release。

同日续验发现启动超时后后端仍可持有数据锁；等待就绪失败分支现先回收所属进程树，再显示失败并允许重试。旧冻结包回归为 INSTANCE_LOCK_HELD，新包为 LOCK_FREE，证据见 [启动超时报告](evidence/startup-timeout-report.json)。修复后重新构建并完整复验：九项、276/276 和 15/15 全通过。最终 ZIP SHA256 为 `8bacde0168eae358a88b23e5832ef286cca28aea5aeb08c5873a233df777fc5b`，以 tmp/portable/latest.json 为本机路径入口；此前 ad70036f 开头摘要的开发包作为历史保留。#22 已标为 ready-for-human，仍不具备关闭条件。

2026-11-16 干净树重建：#23–#28（Shadowrocket .conf 退役、静态模板、下载页刷新）落地为提交 `878db97` 后，在干净提交树（`source_dirty=false`）上重跑 `npm --prefix desktop run package:dev` 与本机 `verify-portable.py --full`。新开发包 386 个文件、`678c3d5efad8619e6c0bd71a090e60dbe5d5538e5ecb38552e92d6fda9989c12`，固定九项、冻结业务 276/276、七阶段强杀 15/15 全通过；四份报告已在顶部写入 `zip_sha256` 绑定该摘要。与上一包相比文件数 322→386（#23–#28 的模板资产与四页模块）、依赖许可清单 100→123（npm 生产闭包随 antd/@ant-design/icons/vite 版本刷新增长）。selfcheck 在只保留系统目录的 PATH 下运行，`git` 不可用，故逐 run 的 `source` 字段为空；版本绑定改由 `build_manifest_sha256` 指向包内 BUILD-MANIFEST.json（其 `source_commit=878db97…`、`source_dirty=false`）。仍未覆盖：无开发环境的独立机器、原生保存框/托盘的真人点击。本次同样未打标签、未 push、未上传 Release。

2026-11-16 打包身份修复复验：exe 版本资源写入 Proxy Converter / 0.2.0 / `0.2.0-dev+<短哈希>`（此前是改名的 electron.exe，属性报告 Electron 44.10.0），ZIP 条目时间统一取源提交时间（此前 1980-01-01）。重新打包后 `verify-portable.py --full` 复验：固定九项 9/9、业务 276/276、强杀恢复 15/15 全通过，发布 ZIP SHA256 为 `123c570af1a735ef9228e0b4d119a3d1c4403952df14de2a8c3c80249def6479`。

2026-11-16 统一策略页收敛复验：#29「移除精简/完整模板选择，统一分流方案」落地为提交 `2c6d7c9`，在干净树（`source_dirty=false`）上重跑 `npm --prefix desktop run package:dev` 与 `verify-portable.py --full`。新开发包 386 个文件、ZIP SHA256 `c14dda7e4afc8c65def52ee814c40912ec14ca58e66213299f8f23facb79a616`，固定九项 9/9、冻结业务 276/276、七阶段强杀 15/15 全通过；`policy-unified-apply` 在源自检与冻结包两处均通过——页面没有模板下拉，一键「套用统一方案」后仍是草稿、后端 revision 不动，`acl4ssr-lite`（9,153 条）与 `acl4ssr-full`（16,689 条）两份静态快照仍能通过 `bridge.policy.validate`（保存与生成由 `backend/tests/test_static_templates.py` 覆盖）。四份报告顶部写入 `zip_sha256`、`build_manifest_sha256`（`b41b7417…`）与 `build_source_commit`（`2c6d7c9a…`）绑定该包与提交。本次未打标签、未 push、未上传 Release。

2026-11-16 VLESS 常见形式无损导入复验：#32 落地为提交 `6c6dbe2`，在干净树（`source_dirty=false`）上重跑 `npm --prefix desktop run package:dev` 与 `verify-portable.py --full`。新开发包 386 个文件、ZIP SHA256 `57a69fdd71411af8b141a7475713a86a6a95a31ebb1af291a9af05bc92e94520`，固定九项 9/9、冻结业务 276/276、七阶段强杀 15/15 全通过，源自检 276/276。解析矩阵扩到 REALITY + Vision/TCP、REALITY + gRPC、TLS + TCP/WebSocket/gRPC，`type=raw` 归一为 TCP；`authority`、`ech` 等十项不可无损表达的参数由 warning 改为 422 字段级拒绝，错误信息不含 uuid。后端 `pytest -q backend/tests` 305 passed（新增 `backend/tests/test_vless_transports.py`：10 条链接→保存→生成 YAML→读回字段一致的 e2e、22 条字段级反例、旧记录兼容），类型检查与 `contract:check` 通过，契约仍为 24 paths / 31 operations（`NodeSummary.flow` 改可空，新增 `network`/`security`）。四份报告顶部写入 `zip_sha256`、`build_manifest_sha256`（`17236952…`）、`build_files_sha256`（`356f1a7c…`）与 `build_source_commit`（`6c6dbe2f…`）。本次未打标签、未 push、未上传 Release。

2026-11-18 三态路由与空组拒绝复验：#34 落地为提交 `d7a6739`，在干净树（`source_dirty=false`）上重跑 `npm --prefix desktop run package:dev` 与 `verify-portable.py --full`。新开发包 386 个文件、ZIP SHA256 `36fec36c0916481ed4f04fa0a547965f8ee6350b26e77edcca54b0140683cb76`，固定九项 9/9、冻结业务 308/308、七阶段强杀 15/15 全通过，源自检 308/308。业务分母从 304 增至 308 是因为新增 `policy-empty-group-reject`（workbench/restart 两份清单同步登记）并保留原有全部用例；包内产物已是 `empty-fallback: REJECT`、末条 `MATCH,REJECT`、`foreign-domain` 取正向 `proxy.txt`。四份报告顶部写入 `zip_sha256`、`build_manifest_sha256`（`2672244d…`）、`build_files_sha256`（`4d7c4a1d…`）与 `build_source_commit`（`d7a6739…`），BUILD-MANIFEST 的 `source_commit` 为 `d7a67394c7e7b95910a4dad6284c86424d49ece2`。本次未打标签、未 push、未上传 Release。

2026-11-18 DNS 失败与 IPv6 落点复验：#34 返工在提交 `889bf86` 收尾（真内核实测探针与证据 `8471a42`，边界报告、README 来源段与证据指针 `889bf86`），在干净树（`source_dirty=false`）上重跑 `npm --prefix desktop run package:dev` 与 `verify-portable.py --full`。新开发包 387 个文件、ZIP SHA256 `442ea22871084cd30d11e5e7d5bc4535b60732c98e83502f3aa4a5c8aeb3c101`，固定九项 9/9、冻结业务 312/312、七阶段强杀 15/15 全通过，源自检 312/312（workbench 75、restart 79、startup 8 三份清单齐全）。后端 `pytest -q backend/tests` 384 passed。包内 387 个文件与上一包 `5a370fed…` 路径集合相同，其中 383 个哈希一致，变动的是 `BUILD-MANIFEST.json`、`ProxyConverter.exe`（版本资源写到 `0.2.0-dev+889bf86`）与两份 PyInstaller 产物（`proxy-converter-backend.exe`、`_internal/base_library.zip`，含构建时间戳）。本轮只增加证据、探针脚本、边界报告与 README 来源说明，都不进包，所以 delta 是构建标识、`source_dirty` 由 true 归 false 与报告哈希。四份报告顶部写入 `zip_sha256`、`build_manifest_sha256`（`c01b7bc8…`）、`build_files_sha256`（`5be9a8c0…`）与 `build_source_commit`（`889bf86…`），BUILD-MANIFEST 的 `source_commit` 为 `889bf86920214239c2db5a55b0a8c0f1e3f3712b`。本次未打标签、未 push、未上传 Release。

2026-11-19 导出前场景预演收口与 #29 条目对照：#37 在提交 `6f04f23` 收尾（预演门改按渲染壳结构——三条 rule-provider 加收尾 `MATCH,REJECT`——判定，用户给文档改名不再静默丢预演），随后 `9327e75` 刷新运行报告；在干净树（`source_dirty=false`）上重跑 `npm --prefix desktop run package:dev` 与 `verify-portable.py --full`。新开发包 387 个文件、ZIP SHA256 `83ed97af11410bd4bad2fc403265553cac2f598e1549fd3e5770e78ebcbedf84`，固定九项 9/9、冻结业务 316/316、七阶段强杀 15/15 全通过，源自检 316/316（workbench 76/76/76、restart 80、startup 8 三份清单齐全）。后端 `pytest -q backend/tests` 410 passed。与上一包 `b65a3a01…`（`292e0cd`）同为 387 个文件，其中 1 个 vite 资源改名（`index-D74veaet.js` → `index-hoNm7-rY.js`），377 个同名且哈希一致，变动 10 个：`ProxyConverter.exe`（版本资源 `0.2.0-dev+9327e75`）、`proxy-converter-backend.exe`、`_internal/base_library.zip`、`checks.manifest.json`、`checks.restart.manifest.json`、`contracts/openapi.yaml`、`dist/index.html`、`electron/main.cjs` 与 `BUILD-MANIFEST.json`、`FILES-SHA256.json`。四份报告顶部写入 `zip_sha256`、`build_manifest_sha256`（`cd1a48ee…`）、`build_files_sha256`（`c28c77db…`）与 `build_source_commit`（`9327e75…`），BUILD-MANIFEST 的 `source_commit` 为 `9327e75586c356dd422e2589aa6de4b68e3154b2`。本次未打标签、未 push、未上传 Release。

注意：`verify-portable.py` 重写 `evidence/packaged-report.json`、`packaged-owner-report.json`、`portable-local-report.json` 时只写本次运行结果，不写 `zip_sha256` / `build_manifest_sha256` / `build_source_commit` 等溯源字段；提交证据前必须把溯源头补回并核对与已发布 ZIP 一致，否则报告无法自证。
