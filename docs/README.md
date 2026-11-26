# 文档地图

更新于 2026-11-26 · 本项目自 [旧仓库](../AGENTS.md) 另立，基线见 [决策 0010](decisions/0010-new-project-baseline.md)

| 入口 | 类型与状态 | 适用范围与权威 |
|---|---|---|
| [PRD](product/PRD.md) | v2.1 产品需求基线 | 长期业务模型、编号需求与待确认事项。 |
| [MVP](product/MVP.md) | v2.1 首版范围（2026-11-26 冻结） | 首版需求、验收矩阵及未关闭门禁。 |
| [产品章程](governance/CHARTER.md) | 汇集已确认原则 | 与 PRD 共同约束目标和产品边界。 |
| [工作流程](governance/WORKFLOW.md)、[状态](governance/STATUS.md) | 治理规则与当前阶段 | 审批、范围、追溯与验收。 |
| [计划书](implementation/PLAN.md) | 进行中，待评审 | 剩余工作项、依赖与验收归属。 |
| [编号决策](decisions/0010-new-project-baseline.md) | 决策归档 | 0010 项目基线、0011 命名、0012 刷新语义为本项目决策；0001–0009 继承，其中 0003 已部分被 0012 取代。 |
| [实现基线](current/implementation-baseline.md)、[架构入口](architecture.md) | 现行代码快照 | 模块地图、工作流、安全与数据路径。 |
| [启动预检审计](design/startup-preflight.md) | 已实现，有用例 | 拒绝不安全运行目录的条件与顺序。 |
| [设计基线](../DESIGN.md)、[原型](design/prototypes/v04-workbench-prototype.html) | Relayloom 视觉与交互基线 | 界面实现与走查依据。 |
| [支持矩阵](design/support-matrix.md) | 候选，未签核 | 平台顺序、候选目标与待验证项。 |
| [源代码](../backend/src/relayloom/)、[桌面](../desktop/src/)、[OpenAPI](../contracts/openapi.yaml) | 现行实现与 HTTP 契约 | 以被检查的提交认定当前行为。 |
| [后端用法](../backend/README.md)、[桌面用法](../desktop/README.md) | 运行说明 | 安装、测试与构建入口。 |
| [Issue 指南](agents/issue-tracker.md)、[分类标签](agents/triage-labels.md)、[术语](agents/domain.md) | 执行约定 | 任务领取、状态与验收证据格式。 |

旧仓库（`2026-10-10_Proxy-Converter-Stack`）仅作只读归档，供追溯当时的设计与证据，不属于本项目；本项目与它没有数据、格式或迁移关系。
