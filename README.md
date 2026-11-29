# Relayloom

## 产品目标

Relayloom 的产品目标是开源、跨平台、本地优先的代理配置管理工作台，未来可自托管。用户维护代理来源、规则和策略，系统根据引用自动生成并校验各目标产物，经稳定订阅接口对外交付。完整产品边界、需求和验收条件见 [PRD v2.2](docs/requirements/PRD-v2.2.md)与[产品章程](docs/governance/CHARTER.md)。

首版范围涵盖多入口导入与独立检测、公共和私有资源、分流及可选 DNS、配置绑定和三种格式自动维护最新有效产物。24 项正式验收和真实场景兼容验证归 G5。 [MVP v2.2](docs/requirements/MVP-v2.2.md) · [项目状态](docs/governance/STATUS.md)

后续任务与完成记录统一见[计划书](docs/implementation/PLAN.md)。

## 当前架构

G4 开发基线 `daf20be` 采用 Go/Wails 桌面宿主和 React/Vite 前端。Go 自动生成并维护 Mihomo YAML、sing-box JSON 和 URI/Base64 产物。单一可选的 sing-box 内核用于独立检测。Windows x64 候选与开发回归见 [I18](docs/implementation/I18.md)。

- [桌面宿主 `cmd/relayloom/`](cmd/relayloom/)
- [Go 业务与基础设施 `internal/`](internal/)
- [React 前端 `frontend/`](frontend/)
- [Windows 打包脚本 `scripts/package-windows.ps1`](scripts/package-windows.ps1)

## 历史实现与开发资料

[`a3adc4c` 实现基线](docs/technical-design/current/implementation-baseline.md)保留 Electron 主进程、React/Vite 渲染端、FastAPI 后端的架构、模块地图和关键流程。旧 HTTP 接口见 [OpenAPI](contracts/openapi.yaml)，各阶段的入口见[文档地图](docs/README.md)。

G0 与 Worktree 收敛已完成。

- [桌面启动、构建和便携包验证](desktop/README.md)
- [后端开发和 API 入口](backend/README.md)
- [安全与关键流程](docs/technical-design/current/implementation-baseline.md#关键流程与约束)
- [本机数据路径、备份边界和回归命令](docs/technical-design/current/implementation-baseline.md#数据与验证)
- [桌面说明](desktop/README.md)与[验证现状](desktop/README.md#验证现状)

## 文档与决策维护

从[文档地图](docs/README.md)查找产品需求、现行实现、历史资料和研究证据。阶段门禁、需求追溯和变更流程见[工作流程](docs/governance/WORKFLOW.md)。重要决策保存在[编号记录](docs/decisions/0001-document-authority.md)，GitHub Issues 承载已批准规格下的实施任务和验证证据。

## 项目生命周期

G1～G4 已正式关闭，G5 正式验收与 G6 发布各需用户单独授权。 [G1 冻结记录 0018](docs/decisions/0018-g1-requirements-freeze.md) · [G4 闭合记录 0027](docs/decisions/0027-g4-freeze-closure.md) · [门禁台账](docs/governance/GATES.md) · [六阶段生命周期](docs/governance/LIFECYCLE.md)
