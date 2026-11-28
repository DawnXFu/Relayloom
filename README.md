# Relayloom

## 产品目标

Relayloom 的产品目标是开源、跨平台、本地优先的代理配置管理工作台，未来可自托管。用户维护代理来源、规则和策略，系统根据引用自动生成并校验各目标产物，经稳定订阅接口对外交付。完整产品边界、需求和验收条件见 [PRD v2.2](docs/requirements/PRD-v2.2.md)与[产品章程](docs/governance/CHARTER.md)。

首版范围与验收见 [MVP v2.2](docs/requirements/MVP-v2.2.md)：多入口导入与独立检测、公共/私有资源、分流及可选 DNS、配置绑定、三种格式自动维护最新有效产物。具体兼容矩阵与实施门禁尚待关闭，阶段见[项目状态](docs/governance/STATUS.md)。

后续任务与完成记录统一见[计划书](docs/implementation/PLAN.md)。

## 当前架构

基线 [`a3adc4c`](docs/technical-design/current/implementation-baseline.md) 的产品入口是 Windows 11 x64 便携桌面应用。Electron 主进程经具名桥接连接 React/Vite 渲染端，并通过回环接口管理 FastAPI 后端。用户保存有序来源与固定策略修订，显式发起生成，逐目标检查并下载 Mihomo YAML、sing-box JSON、节点链接或二维码。已有版本可下载，由用户自行导入客户端。自动生成和独立订阅发布的要求见 PRD，对应实现差距留待后续评估。

[实现基线](docs/technical-design/current/implementation-baseline.md)保留完整架构、模块地图和关键流程，[文档地图中的源码入口](docs/README.md)与 [OpenAPI](contracts/openapi.yaml)用于核对现行行为和接口。产物的实际客户端导入与连通性按对应版本的证据判断。

## 使用与开发

- [桌面启动、构建和便携包验证](desktop/README.md)
- [后端开发和 API 入口](backend/README.md)
- [安全与关键流程](docs/technical-design/current/implementation-baseline.md#关键流程与约束)
- [本机数据路径、备份边界和回归命令](docs/technical-design/current/implementation-baseline.md#数据与验证)
- [桌面说明](desktop/README.md)与[验证现状](desktop/README.md#验证现状)

## 文档与决策维护

从[文档地图](docs/README.md)查找产品需求、现行实现、历史资料和研究证据。阶段门禁、需求追溯和变更流程见[工作流程](docs/governance/WORKFLOW.md)。重要决策保存在[编号记录](docs/decisions/0001-document-authority.md)，GitHub Issues 承载已批准规格下的实施任务和验证证据。

G0 与 Worktree 收敛已完成；G1 已正式批准，见 [0018](docs/decisions/0018-g1-requirements-freeze.md)。G2 待单独批准；后续实施须遵循阶段门禁。

## 项目生命周期

按 [六阶段生命周期](docs/governance/LIFECYCLE.md) 管理；当前正式门禁见 [GATES](docs/governance/GATES.md)。现有代码和测试为历史基线，不代表全部阶段已验收。
