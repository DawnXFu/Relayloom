# 文档地图

从 [生命周期](governance/LIFECYCLE.md)、[当前状态](governance/STATUS.md) 和 [门禁台账](governance/GATES.md) 开始。

G1～G4 已关闭，G5 正式验收与 G6 发布各需用户单独授权。 [G4 闭合记录 0027](decisions/0027-g4-freeze-closure.md)

| 阶段 | 权威入口 |
|---|---|
| 01 需求 | [requirements](requirements/README.md) |
| 02 产品设计 | [product-design](product-design/README.md) |
| 03 技术设计 | [technical-design](technical-design/README.md) |
| 04 工程开发 | [implementation](implementation/README.md) |
| 05 测试验收 | [validation](validation/README.md) |
| 06 发布维护 | [release](release/README.md) |
| 跨阶段 | [章程](governance/CHARTER.md)、[工作流程](governance/WORKFLOW.md)、[决策 0013](decisions/0013-lifecycle-governance.md)、[调研](research/README.md)、[Agent 术语](agents/domain.md)、[任务约定](agents/issue-tracker.md)、[标签](agents/triage-labels.md) |

PRD/MVP 定义目标需求。产品与技术设计按门禁批准，G4 代码和开发证据用于核对现行行为。历史决策 0001～0012 保留，0013 补充治理。

G4 开发基线为 `daf20be`。源码入口包括 [Go/Wails 桌面宿主](../cmd/relayloom/)、[Go 业务与基础设施](../internal/)、[React 前端](../frontend/)、[共享词典与托盘文案](../locales/) 和 [Windows 打包脚本](../scripts/package-windows.ps1)。

历史实现可从 [a3adc4c 基线](technical-design/current/implementation-baseline.md)、[Python 后端](../backend/src/relayloom/)、[Electron 桌面](../desktop/src/) 和 [HTTP OpenAPI](../contracts/openapi.yaml) 追溯。旧仓库只读，不承担迁移义务。

## 当前需求基线

[0040 决策](decisions/0040-config-first-ui-and-workspace-policies.md) 与 [0040 UI 与策略技术规格](technical-design/0040-UI-AND-POLICY-SPEC.md) 确立 4 组 8 入口配置优先界面架构与工作区级 `RuleSet` / `RoutingPolicy` / `DnsPolicy` 对象模型（Phase A 文档已编制，待用户审核后推进 `0040-B`～`0040-H` 实施）。

[配置后端正式规格（0039）](technical-design/CONFIGURATION-BACKEND-SPEC.md) 是配置私有来源/节点、完整导入、写锁与局部刷新的权威入口。实施与 AC-0039-01～07 已完成并记录于 [0039 验收证据](validation/0039-EVIDENCE.md)。

[G1 已批准 · PRD v2.2](requirements/PRD-v2.2.md) · [MVP v2.2](requirements/MVP-v2.2.md) · [整体审核](requirements/G1-FREEZE-REVIEW.md) · [冻结决定 0018](decisions/0018-g1-requirements-freeze.md)。G2 与 G3 已正式冻结，C-01～07 的真实场景验证和 24 项正式 M-AC 归 G5。 [产品设计](product-design/README.md) · [技术设计](technical-design/README.md) · [实测索引](technical-design/G3-02-validation-results.md)
