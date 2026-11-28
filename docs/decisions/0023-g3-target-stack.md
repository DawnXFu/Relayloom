# 0023 · G3-01 目标技术路线（暂定）

日期：2026-11-28。用户明确确认“暂时就用这套架构”，允许继续技术设计和验证。此为目标候选基线，非 G3 关闭、非迁移或开发授权。依据：0018、0022、PRD/MVP v2.2。

- 模块化单体；Go 业务核心独立于桌面容器，以接口隔离外部依赖，未来可增加 Web/CLI/self-host 入口，首版不实现。
- 桌面 Wails v3 + 系统 WebView，业务核心与桌面宿主共同编译；桌面与业务职责分离，不要求两个进程。前端 React 19、TypeScript、Ant Design 6、Vite、React Router、TanStack Query、dnd-kit。Wails Binding/Events 仅提供受限管理接口和事件。
- Go database/sql + SQLite（modernc.org/sqlite 候选）；net/http 获取订阅及独立本机交付监听；goroutine/channel/context 管理任务。外部 Mihomo/sing-box 独立检测进程，不接管系统网络。Go testing、Vitest、Playwright、GitHub Actions 为候选测试工具。
- 前端按 feature 分组；Go 按 domain/application/adapters/infrastructure 职责及业务能力划分，入口依赖核心，核心不依赖 Wails 或数据库实现；contracts 定义前后端业务接口。最终包结构及接口待 G3-03～06。
- 保存后的有效业务定义由后端权威维护；不信任渲染端参数；绑定仅注册必要方法；禁止远程内容访问原生桥，禁止任意文件/命令接口。本机订阅服务与管理能力隔离。

## 现状、替代关系及风险

现场 HEAD 0987e87，存在此前 G1/G2 文档变更。正式实现仍为 Electron + React + FastAPI/Python、文件状态及 HTTP 契约。旧实现及测试保留，需对照新版需求审查复用；不承诺直接翻译或丢弃。不修改正式代码、锁文件和契约，不进行正式产品构建。历史架构记录不改写，正式替代关系待 G3 审核。

PRD §1 的桌面与后端分离按职责/代码边界理解，集成进程仍保留业务独立性；关闭窗口保留托盘时可继续服务，退出后停止。本解释在 G3 总审时核对；如发现需求要求独立进程，提交决策而非隐式改需求。

## 证据和待验证

- Wails v3.0.0 发行版：https://github.com/wailsapp/wails/releases/tag/v3.0.0 （官方文档标称稳定；发布说明包含桥接安全限制；精确版本及补丁仍待实验）。
- 本地只读检查：Go 1.27.1 windows/amd64，Node v24.21.0；wails3、mihomo、sing-box 未在 PATH 中发现，不证明未安装。Go 需选满足官方安全修复的版本。
- 完整源码差距审计、依赖许可、安全、WebView2、安装包、性能、数据事务、真实内核运行均未通过验证。转入 G3-02；见 [专项计划](../technical-design/G3-02-validation-plan.md)。
