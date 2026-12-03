# 03 技术设计

2026-12-03 · [配置后端正式规格（0039）](CONFIGURATION-BACKEND-SPEC.md) 定义完整导入、配置私有资源、原子刷新、人工规则与 DNS、demo 一次性转换；已完成实施与 AC-0039-01～07 验证，见 [0039 验收证据](../validation/0039-EVIDENCE.md)。
2026-11-28 · G3 已正式冻结，G4 已获授权。C-01～07 完整验证按批准的责任阶段继续。 [0025](../decisions/0025-g3-freeze-g4-authorization.md) · [证据索引](G3-02-validation-results.md) · [依赖基线](dependency-baseline.md) · [整体审核](G3-07-freeze-review.md)
| 项 | 权威候选正文及状态 |
|---|---|
| G3-01 | [目标架构与差距](G3-01-target-architecture.md) · [工程审计](evidence/g3-spikes/legacy-audit.md) |
| G3-02 | [验证计划](G3-02-validation-plan.md) · [实测证据](G3-02-validation-results.md) · [复跑入口](evidence/g3-spikes/README.md) |
| G3-03 | [数据模型](G3-03-data-model.md)；候选 |
| G3-04 | [核心业务机制](G3-04-business-mechanisms.md)；候选 |
| G3-05 | [接口契约](G3-05-interface-contract.md)；候选 |
| G3-06 | [实施与测试计划](G3-06-implementation-test-plan.md)；18 项工作包与全部 AC 追溯，未领项 |
| G3-07 | [整体审核](G3-07-freeze-review.md)，已批准 |
历史/现行实现参考：[架构入口](architecture.md)、[实现基线](current/implementation-baseline.md)、[API 设计资料](api-contract.yaml)、[现行 HTTP 契约](../../contracts/openapi.yaml)、[启动预检](startup-preflight.md)、[支持矩阵](support-matrix.md)。不将历史证据当新版验收。
工程开发及开发测试归 G4，正式产品验收归 G5，发布归 G6。对外支持声明以对应验证结果为准。
