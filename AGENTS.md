# 仓库 Agent 规范

1. 开始任务前读[文档地图](docs/README.md)、[产品章程](docs/governance/CHARTER.md)、[PRD](docs/product/PRD.md)、[工作流程](docs/governance/WORKFLOW.md)和[阶段状态](docs/governance/STATUS.md)。
2. 先核对 [MVP](docs/product/MVP.md) 的范围和未关闭门禁。涉及现有行为时，沿[实现基线](docs/current/implementation-baseline.md)的模块地图核对代码、[HTTP 契约](contracts/openapi.yaml)和相应用例证据。涉及业务术语时读[术语与架构依据](docs/agents/domain.md)。
3. 后续任务以[计划书](docs/implementation/PLAN.md)为主，按依赖领项，完成一项即在计划书补证据。领任务前核对当前阶段、用户批准范围、需求 ID 与验收 ID。规格变更、范围冻结和代码实施各需明确授权；发现冲突或需要扩大范围时，保留现状，记录依据和影响并交用户审核。
4. 执行任务沿用 [Issue 约定](docs/agents/issue-tracker.md)和[分类标签](docs/agents/triage-labels.md)。新任务以已批准的需求、设计和验收为依据。
5. 重要决策从 [0010](docs/decisions/0010-new-project-baseline.md) 起编号归档；0001–0009 继承自旧仓库，语义不变。获准变更架构、关键流程或运行方式时，同步更新受影响的现行入口与证据。合入和推送按用户授权执行。
6. 旧仓库 `2026-10-10_Proxy-Converter-Stack` 只读归档。其中的迁移、升级与回滚内容不适用于本项目，不得据此修改代码或结论。
