# 项目阶段状态

更新于 2026-11-26 · [PRD v1.0](../product/PRD.md) · [MVP v1.0](../product/MVP.md) · [决策 0010](../decisions/0010-new-project-baseline.md) · [0011](../decisions/0011-rename-everything-to-relayloom.md)

| 阶段 | 状态 | 门禁与证据 |
|---|---|---|
| 项目基线 | 已完成 | 新仓库独立建立（`2026-11-26_Relayloom`），旧仓库归档只读；继承代码与 0001–0009 决策，见[0010](../decisions/0010-new-project-baseline.md)。旧名称与技术标识已全部替换为 Relayloom，见[0011](../decisions/0011-rename-everything-to-relayloom.md)。 |
| 数据层与启动安全 | 已完成 | 状态事务、实例锁、密钥盒与[启动预检](../design/startup-preflight.md)齐备；`backend/tests/test_i01_preflight.py` 覆盖 6 类拒绝条件。 |
| 对象与引用 | 已完成派生层 | `backend/src/relayloom/core/references.py` 从状态派生对象与引用；被引用的来源与策略版本禁止删除（409 `SOURCE_IN_USE` / `CONFIG_IN_USE`）。 |
| 订阅刷新语义 | 规则已定，实现待核对 | 只按成功获取的最新列表更新节点；整份解析为零视为未获取、保留旧数据；不判定节点可用性；来源与配置不自动改动；变化提示但不断。见 [PRD](../product/PRD.md) §4.1 与 [0012](../decisions/0012-subscription-refresh-and-lifetime.md)。 |
| 工作台手动连通测试 | 未实现 | 需先定“测试是否改变任何状态”（TBD-14 / 门禁 C-07）。 |
| 刷新变化提示 | 未实现 | 需要提示，不阻断生成；呈现形式待定（TBD-13）。 |
| 桌面界面 | 原型已验收，实现待推进 | 布局 A 与 [Relayloom 基线](../../DESIGN.md)。 |
| 平台与性能 | 已签核 | Windows x64 首发，macOS/Linux 后续；候选与待验证项见[支持矩阵](../design/support-matrix.md)。 |
| 测试与发布 | 后端回归可用 | `backend/tests` 全量通过（详见下文）；桌面 `typecheck`/`build`/`contract:check` 通过。发布需另行授权。 |

现有实现不因文档更新而自动改变；未执行验收的项目不标为通过。

## 当前回归基线

- 后端：`cd backend && .venv/Scripts/python.exe -m pytest tests -q` → **380 passed**（2026-11-26）。
- 桌面：`npm --prefix desktop run typecheck`、`npm run build`、`npm run contract:check` 均通过（2026-11-26）。
- 契约：`backend/tests/test_contract.py` 校验 `contracts/openapi.yaml` 与实现一致。
- 遗留警告：Starlette 测试客户端引用 `anyio.abc.BlockingPortal` 弃用别名，属上游问题。

## 下一步

按[计划书](../implementation/PLAN.md)领取工作项；每项完成后在计划书勾选并附证据。
