# 术语与架构依据

更新于 2026-11-26 · 关联[文档权威决定 0001](../decisions/0001-document-authority.md)

- **目标业务术语。** [PRD v2.2 的业务对象](../requirements/PRD-v2.2.md#3-业务对象与依赖非数据表或页面设计)定义术语与所有权。读完整上下文可从[文档地图](../README.md)进入。
- **现行实现。** 从 [a3adc4c 实现基线](../technical-design/current/implementation-baseline.md)的架构、模块地图和关键流程开始。以代码核对实现，以 [OpenAPI](../../contracts/openapi.yaml)核对 HTTP 契约。桌面调用链为 `desktop/src/features` → 具名 preload → Electron main → 后端 web/routes → application。
- **差距处理。** 术语或行为与 PRD 有差异时，记录现状、目标条款与受影响范围，按[工作流程](../governance/WORKFLOW.md)提交审核。
- **决策和执行。** 重要决定按 [0001](../decisions/0001-document-authority.md)编号归档。[GitHub Issue 约定](issue-tracker.md)用于实施追踪。
