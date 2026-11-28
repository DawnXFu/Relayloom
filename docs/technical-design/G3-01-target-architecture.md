# G3-01 · 目标架构与既有实现差距（候选）
2026-11-28 · 依据 [0024](../decisions/0024-g3-architecture-approval.md)、PRD/MVP v2.2、G2-01～07。
## 架构
模块化单体，Wails v3 宿主与 Go 核心共同编译，React 19/TS/Ant Design 6/Vite/React Router/TanStack Query/dnd-kit。桌面与后端按代码职责分离，非强制独立进程；关闭窗口可留托盘，显式退出停止订阅服务。未来 Web/CLI 仅增加入口适配器，不纳入首版。依赖方向：入口 → application → domain；adapters/infrastructure 实现核心定义的接口，composition root 装配；domain 不依赖 Wails、SQL 或网络。独立本机 HTTP 监听仅提供订阅字节，禁止管理 API；外部内核仅用于独立检测及生成校验，不作为日常代理。
建议目标目录（不在 G3 创建源码）：
- cmd/relayloom：程序入口、Wails 装配；internal/domain/{source,resource,policy,configuration,artifact,detection}：业务实体、值类型、规则；internal/application/{source,resource,policy,configuration,generation,delivery,detection,workspace}：用例、事务/时钟/仓储/外部工具接口。
- internal/adapters/{input,mihomo,singbox,uri,probe}：解析与编译、探测执行；internal/infrastructure/{sqlite,secrets,httpclient,deliveryserver,jobs,platform}：持久化和外部资源；internal/transport/wails：具名 DTO 与事件；contracts/：候选绑定 DTO 与接口规范经批准后生成类型。
- frontend/src/{app,features,shared}，features 按 G2 页面域分组（sources、resources、policies、configs、diagnostics、settings），shared 管组件及桥接；TanStack Query 管后端状态，局部 React 状态管编辑草稿，显式保存；不维护第二份权威业务库。
- 接口注入：应用服务接收仓储、工作单元、HTTP 获取器、适配器注册表、任务调度、时钟、秘密存储接口；生产环境一次装配；测试注入 fake，禁止全局 service locator。
## 现状差距与复用策略
审计基线 `0987e87`。工程审计按现行源码、HTTP 契约和测试记录直接复用、语义移植、重建及废弃范围。修正契约副本路径后，旧后端回归 380 项全部通过，迁移后的副本 SHA-256 与正式契约一致。 [工程审计](evidence/g3-spikes/legacy-audit.md) · [复跑证据](G3-02-validation-results.md)
| 现有 | 差距及处置 |
|---|---|
| core/nodes.py,node_links.py,subscriptions.py；test_issue44/45、test_vless_transports、fixtures/providers | 复用脱敏 fixture 与语义断言；移植解析、严格字段校验；多入口、原始记录、身份与保真新建，禁止机械翻译 |
| core/references.py；test_i01_references、test_issue42_removal | 复用图遍历概念；旧 409 删除阻断改为确认后保留缺失，补所有权、复制、公共化及目标依赖 |
| core/policy.py,policy_seed.py,personal.py,regions.py；application/policy.py | 旧整体策略/修订/个人例外不是新版对象；重建独立组、规则集、分流分类、DNS、配置绑定；旧内置模板和许可单独核验，不自动导入 |
| adapters/mihomo.py,singbox.py,common.py；test_issue46_singbox,test_udp_no_direct,test_fixed_selection | 移植保真校验及 fixture；旧模板兜底/隐式回退/组模式不可照搬；三目标按新闭包编译并实际验证 |
| application/generation.py,versions.py；storage/releases.py | 旧手动生成、不可变版本和历史下载与新版冲突；改自动触发、单目标最近有效产物、稳定订阅；保留幂等、防半写思路 |
| storage/workspace.py,secrets_store.py；test_i01_preflight,test_security | 复用安全和失败测试，不直接复用文件状态或旧密钥格式；SQLite 新数据目录，无旧项目迁移 |
| web/routes,schemas,security,session,Electron main/preload,OpenAPI | 历史接口保留，未来替换为受限 Wails Binding/Events；无需本地管理 HTTP；订阅独立 HTTP |
| desktop/src/features、app、api、types | 通用无业务组件及视觉 token 逐项复用；业务页面以 G2 原型及新版 DTO 重建；旧版本页/手动发布不沿用 |
| G2 原型与 Playwright 模拟 | 复用布局、视觉与交互断言；模拟非真实 AC |
## 决策边界
SQLite 事务和恢复、两种内核运行语义及 Windows 宿主已有分项实测。准入使用受控内核边界，正式版本、完整运行语义与隔离按责任工作包交付。若必须调整已批准方向，回开 0024。 [实测](G3-02-validation-results.md) · [准入审核](G3-07-freeze-review.md)
