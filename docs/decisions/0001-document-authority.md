# 0001 · 建立文档权威和阶段门禁

日期 2026-11-24 · 治理方向经用户授权 · 本次产物待用户审核 · 关联 G0-04、G0-05 和 [PRD v1.0](../requirements/PRD.md)

## 背景及决定

G0 治理手册要求保存已经确认的产品定义和既有实现证据，同时先锁定从需求到实施的审批路径。原 README、AGENTS 和 domain 约定把决策分散在 commit、Release 和 Issue，并限制独立决策记录。旧实现的 Issue 状态与新产品需求采用同一入口会掩盖差距，也难以确认长期决策是否仍有效。

[文档地图](../README.md)定义各项权威来源。产品目标由章程和 PRD 共同约束，现行实现以代码、契约和对应版本证据为依据，历史 Issue 保存当时的实施记录。重要决定从本记录开始编号，保留日期、状态、依据、影响与替代关系。commit、软件 Release 和 Issue 链接相关记录并各自保留提交、交付和执行信息。

原「不新增独立 ADR」约定由本记录替代（`superseded`）。[实现基线中的原约定](../technical-design/current/implementation-baseline.md#文档与决策维护)随 a3adc4c 快照供追溯。

## 生效路径

[根 AGENTS](../../AGENTS.md)与[根 README](../../README.md)提供入口，[术语与架构依据](../agents/domain.md)和 [Issue 约定](../agents/issue-tracker.md)按新边界解释旧材料，[工作流程](../governance/WORKFLOW.md)规定需求变更、阶段审核和验收。原架构导航继续指向[实现基线](../technical-design/current/implementation-baseline.md)。

本地治理提交供用户审核。是否合入 main、如何处置 main 的三份未跟踪原件、何时进入 MVP 冻结分别由用户决定。
