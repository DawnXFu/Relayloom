# G3-02 · 技术验证证据索引
2026-11-28 · 基线 `0987e87`，Windows 11 x64 25H2，合成输入。复跑命令、版本和日志见 [证据说明](evidence/g3-spikes/README.md)。

| 实验 | 结果 | 实测与剩余范围 |
|---|---|---|
| T01 | 部分通过 | 生成 1 服务、3 方法、1 DTO、1 事件。实际 WebView2 通过大整数字符串、事件、错误、单实例及关闭后隐藏。原生文件对话框选取合成 `index.html` 并返回 `Selected`。首轮受限上下文下 controller 报 `8000ffff`，独立 profile 与桌面会话复跑成功。MSIX 包已构建并解包运行，托盘菜单操作、安装注册、干净系统及桥接负面测试待验。[构建说明](evidence/g3-spikes/t01-wails/README.md) · [运行日志](evidence/g3-spikes/t01-wails/smoke-fixed.txt) · [打包日志](evidence/g3-spikes/t01-wails/package-result.txt) |
| T02 | 基础用例通过 | 原样例验证每连接外键、事务、CAS、取消。新增用例终止活动写进程、恢复 WAL、校验完整性；单写 200 次 `FULL` 提交、4 个读者共 800 次读取，备份恢复含 4 MiB BLOB，未见撕裂。修补版工具链的单轮写入约 141 ms。整体加密备份、断电及产品规模性能另验。[日志](evidence/g3-spikes/t02-sqlite/result-durability.txt) |
| T03 | 部分通过 | 160 次并发读取为完整旧或新字节，拒绝旧 revision。固定端口冲突、关闭再监听、HTTP GET/HEAD、Host 隔离、管理路由拒绝、持久启停与轮换通过。重开由同一测试进程完成，合成记录落盘和任务取消分别验证，跨进程任务恢复、统一数据库及真实客户端缓存待验。[日志](evidence/g3-spikes/t03-publication/result-restart.txt) |
| T04 | 部分通过 | 实际内核在回环运行，TCP/UDP 经 Shadowsocks 到回显端，单个内核进程回收后端口关闭。独立 Job Object 验证合成工作进程与后代回收。DPAPI 用户范围保护和 AEAD 完整性通过。生产进程树集成、网络隔离强制、临时文件 ACL、宿主异常退出及授权 IP/Geo 端点待验。[内核日志](evidence/g3-spikes/kernel-loopback/tcp-udp-result.txt) · [平台实验](evidence/g3-spikes/platform-result.txt) |
| T05 | 部分通过 | 修正旧契约副本路径后，旧后端全量 380 通过。此前专项回归 78 项和旧 React 类型检查通过。样例 Go/Vite/esbuild 修补后扫描无报告项。内核扫描命中保留，已定义开发使用边界、实际启用条件及许可路径。正式内核仍待放行，产品工作负载待验。[工程审计](evidence/g3-spikes/legacy-audit.md) · [版本基线](dependency-baseline.md) |

## 专项验收

| 门禁 | 实际状态 | 实测及覆盖余项 |
|---|---|---|
| C-01 | 开放，部分通过 | 同一合成 Shadowsocks SIP002 URI/Base64 往返，解析后的字段驱动两种完整目标内核运行。Mihomo 使用其 YAML 解析器可读的 JSON 子集。待补 YAML 原生输出、纯节点目标真实客户端导入、其余协议与字段保真、请求身份/元信息和空/部分/全异常判据。[日志](evidence/g3-spikes/kernel-loopback/tcp-udp-result.txt) |
| C-02 | 开放，部分通过 | 两内核原生规则 provider 下载，更新后 TCP 命中切换，HTTP 503 保留有效规则且重启恢复。Mihomo 试验首次请求被兜底规则拒绝，显式下载出口解决。域名/IP、嵌套 OR、DNS 适用性及第三方规则许可待补。[日志](evidence/g3-spikes/kernel-loopback/remote-rules-result.txt) |
| C-03 | 开放，部分通过 | 四组独立合成图用例验证改名锚点、跨来源所有权、同源 NFC 同名、传递冲突的输入顺序独立性。真实协议参数规范化、跨源等价在配置范围的去重、已持久化稳定引用和显式合并拆分待验。[样例](evidence/g3-spikes/identity_fixture.py) |
| C-04 | 开放，部分通过 | 两内核实测 TCP/UDP 回显、未命中拒绝、代理停机无直连回退，以及两 DNS 解析器的域名匹配和默认路径。手选、测速、嵌套及多个 DNS 协议、默认运行配置、引导依赖/循环仍待验。[日志](evidence/g3-spikes/kernel-loopback/tcp-udp-result.txt) · [DNS 日志](evidence/g3-spikes/kernel-loopback/dns-result.txt) |
| C-05 | 开放，部分通过 | SQLite、固定地址、HTTP 访问语义、DPAPI/AEAD 分项通过；同用户合成快照、封装密钥和密文整体恢复，通过摘要拒绝损坏备份。真实客户端缓存、合法及不可信输入限制、ACL、恢复事务与取消待验。[平台日志](evidence/g3-spikes/platform-result.txt) |
| C-06 | 开放，安全及平台缺口 | Windows x64 宿主样例运行，启动一轮 939 ms，宿主工作集 45,064,192 字节。独立 MSIX 已构建、解包并成功运行，包内 EXE 与原件摘要相同。仍缺签名安装和干净 Windows、全进程资源、产品规模和刷新并发阈值、分发许可。[打包日志](evidence/g3-spikes/t01-wails/package-result.txt) |
| C-07 | 开放，部分通过 | 回环实测 TCP/UDP 和退出回收。扫描所列构建按依赖基线仅限受控合成环境。正式启用前须验证内核版本、隔离、取消链路及协议覆盖，G5 实测授权外网端点、IP/Geo 和失败归因。 |

2026-11-28 旧后端回归复跑。仓库根目录执行 `backend/.venv/Scripts/python.exe -m pytest backend/tests -q -p no:cacheprovider --basetemp <TEMP 下的新目录> --tb=short`，设置 `PYTHONDONTWRITEBYTECODE=1`。结果 `380 passed, 1 warning in 103.90s`，退出码 0。警告来自 Starlette 测试客户端的 AnyIO 弃用别名。契约逐字节一致断言仍启用。

余项的责任阶段及正式验收见 [准入审核](G3-07-freeze-review.md) · [实施与追溯](G3-06-implementation-test-plan.md)。
