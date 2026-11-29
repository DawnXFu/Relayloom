# 仓库 Agent 规范

1. 开始任务前读[文档地图](docs/README.md)、[产品章程](docs/governance/CHARTER.md)、[PRD v2.2](docs/requirements/PRD-v2.2.md)、[工作流程](docs/governance/WORKFLOW.md)和[阶段状态](docs/governance/STATUS.md)。
2. 先核对 [MVP v2.2](docs/requirements/MVP-v2.2.md) 的范围和未关闭门禁。涉及现行行为时，从[文档地图](docs/README.md)的 G4 源码入口核对代码、桌面绑定和用例证据。追溯旧行为时读[历史实现基线](docs/technical-design/current/implementation-baseline.md)和[旧 HTTP 契约](contracts/openapi.yaml)。涉及业务术语时读[术语与架构依据](docs/agents/domain.md)。
3. 后续任务以[计划书](docs/implementation/PLAN.md)为主，按依赖领项，完成一项即在计划书补证据。领任务前核对当前阶段、用户批准范围、需求 ID 与验收 ID。规格变更、范围冻结和代码实施各需明确授权；发现冲突或需要扩大范围时，保留现状，记录依据和影响并交用户审核。
4. 执行任务沿用 [Issue 约定](docs/agents/issue-tracker.md)和[分类标签](docs/agents/triage-labels.md)。新任务以已批准的需求、设计和验收为依据。
5. 重要决策从 [0010](docs/decisions/0010-new-project-baseline.md) 起编号归档；0001–0009 继承自旧仓库，语义不变。获准变更架构、关键流程或运行方式时，同步更新受影响的现行入口与证据。合入和推送按用户授权执行。
6. 旧仓库 `2026-10-10_Proxy-Converter-Stack` 只读归档。其中的迁移、升级与回滚内容不适用于本项目，不得据此修改代码或结论。

## 生命周期约束（0013）

先读 [生命周期](docs/governance/LIFECYCLE.md) 和 [门禁台账](docs/governance/GATES.md)。G1～G4 已关闭，G4 闭合见 [0027](docs/decisions/0027-g4-freeze-closure.md)。G5 已获授权进行中，见 [0028](docs/decisions/0028-g5-acceptance-authorization.md) 与 [G5 验收计划](docs/validation/G5-PLAN.md)。启动 G6 发布或合并/推送前，核对用户单独授权。

## G1 正式冻结（0018）

2026-11-27 用户整体批准 [PRD v2.2](docs/requirements/PRD-v2.2.md)、[MVP v2.2](docs/requirements/MVP-v2.2.md) 及 [整体审核补正](docs/requirements/G1-FREEZE-REVIEW.md)。[0018](docs/decisions/0018-g1-requirements-freeze.md) 记录批准及历史替代关系。PP-01～14 不重议；v2.1、增量草案和旧计划仅作历史依据。G2 和 G3 冻结见 [0022](docs/decisions/0022-g2-product-design-freeze.md) 与 [0025](docs/decisions/0025-g3-freeze-g4-authorization.md)。C-01～07 余项按 [G3-07](docs/technical-design/G3-07-freeze-review.md) 验证。未放行内核仅限受控合成实验。
