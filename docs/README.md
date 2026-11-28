# 文档地图

从 [生命周期](governance/LIFECYCLE.md)、[当前状态](governance/STATUS.md) 和 [门禁台账](governance/GATES.md) 开始。

| 阶段 | 权威入口 |
|---|---|
| 01 需求 | [requirements](requirements/README.md) |
| 02 产品设计 | [product-design](product-design/README.md) |
| 03 技术设计 | [technical-design](technical-design/README.md) |
| 04 工程开发 | [implementation](implementation/README.md) |
| 05 测试验收 | [validation](validation/README.md) |
| 06 发布维护 | [release](release/README.md) |
| 跨阶段 | [章程](governance/CHARTER.md)、[工作流程](governance/WORKFLOW.md)、[决策 0013](decisions/0013-lifecycle-governance.md)、[调研](research/README.md)、[Agent 术语](agents/domain.md)、[任务约定](agents/issue-tracker.md)、[标签](agents/triage-labels.md) |

PRD/MVP 是目标需求；产品/技术设计需经过门禁批准；代码与 [OpenAPI](../contracts/openapi.yaml) 是现行行为证据。历史决策 0001～0012 保留，0013 补充治理。源码入口：[后端](../backend/src/relayloom/)、[桌面](../desktop/src/)。旧仓库只读，不承担迁移义务。

## 当前需求基线

[G1 已批准 · PRD v2.2](requirements/PRD-v2.2.md) · [MVP v2.2](requirements/MVP-v2.2.md) · [整体审核](requirements/G1-FREEZE-REVIEW.md) · [冻结决定 0018](decisions/0018-g1-requirements-freeze.md)。G2 已整体冻结，见 [产品设计](product-design/README.md)。G3 已有独立实测，C-01～07 仍开放，正式 AC 归 G5。[技术设计](technical-design/README.md) · [实测索引](technical-design/G3-02-validation-results.md)
