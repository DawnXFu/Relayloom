# 术语与架构依据

更新于 2026-11-24 · 关联[文档权威决定 0001](../decisions/0001-document-authority.md)

- **目标业务术语。** [PRD 的核心业务对象](../product/PRD.md#3-业务模型与所有权)定义术语与所有权。读完整上下文可从[文档地图](../README.md)进入。
- **现行实现。** 从 [a3adc4c 实现基线](../current/implementation-baseline.md)的架构、模块地图和关键流程开始。以代码核对实现，以 [OpenAPI](../../contracts/openapi.yaml)核对 HTTP 契约。桌面调用链为 `desktop/src/features` → 具名 preload → Electron main → 后端 web/routes → application。
- **历史和差距。** [架构入口](../architecture.md)可追溯旧设计、网页和 CLI 路径。术语或行为与 PRD 有差异时，记录现状、目标条款和受影响范围，按[工作流程](../governance/WORKFLOW.md)提交审核。
- **决策和执行。** 重要决定按 [0001](../decisions/0001-document-authority.md)编号归档。[GitHub Issue 约定](issue-tracker.md)用于实施追踪。
