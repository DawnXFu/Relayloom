# 项目阶段状态

## 当前正式状态（2026-11-29）

**G1～G4 已正式关闭，G5 待授权。** 用户审核通过并正式批准 G4 PASS。开发基线为 `g4/mvp` 的 `daf20be`。 [闭合记录 0027](../decisions/0027-g4-freeze-closure.md) · [门禁台账](GATES.md) · [开发计划](../implementation/PLAN.md) · [0026](../decisions/0026-single-detection-kernel-and-surface-simplification.md)

G4 回归复核通过。Go production tests 119 项（含子用例），Go vet 通过，前端单测 5 项及 TypeScript 类型检查通过。Windows x64 便携包和未签名 MSIX 候选已就绪。 [候选与交接](../implementation/I18.md)

## 下一步

待用户单独授权启动 G5 正式验收，覆盖 24 项 M-AC、C-01～07 的真实场景验证、干净 Windows 及真实客户端验收。G6 发布另行授权。 [G4 交接边界](../decisions/0027-g4-freeze-closure.md#遗留风险与交接)

## 历史阶段状态（2026-11-26）

更新于 2026-11-26 · [PRD v2.1](../requirements/PRD.md) · [MVP v2.1](../requirements/MVP.md) · [决策 0010](../decisions/0010-new-project-baseline.md) · [0011](../decisions/0011-rename-everything-to-relayloom.md)

| 阶段 | 状态 | 门禁与证据 |
|---|---|---|
| 项目基线 | 已完成 | 新仓库独立建立（`2026-11-26_Relayloom`），旧仓库归档只读；继承代码与 0001–0009 决策，见[0010](../decisions/0010-new-project-baseline.md)。旧名称与技术标识已全部替换为 Relayloom，见[0011](../decisions/0011-rename-everything-to-relayloom.md)。 |
| 数据层与启动安全 | 已完成 | 状态事务、实例锁、密钥盒与[启动预检](../technical-design/startup-preflight.md)齐备；`backend/tests/test_i01_preflight.py` 覆盖 6 类拒绝条件。 |
| 对象与引用 | 已完成派生层 | `backend/src/relayloom/core/references.py` 从状态派生对象与引用；被引用的来源与策略版本禁止删除（409 `SOURCE_IN_USE` / `CONFIG_IN_USE`）。 |
| 订阅刷新语义 | 规则已定，实现待核对 | 只按成功获取的最新列表更新节点；整份解析为零视为未获取、保留旧数据；不判定节点可用性；来源与配置不自动改动；变化提示但不断。见 [PRD](../requirements/PRD.md) §4.1 与 [0012](../decisions/0012-subscription-refresh-and-lifetime.md)。 |
| 工作台手动连通测试 | 未实现 | 需先定“测试是否改变任何状态”（TBD-14 / 门禁 C-07）。 |
| 刷新变化提示 | 未实现 | 需要提示，不阻断生成；呈现形式待定（TBD-13）。 |
| 桌面界面 | 原型已验收，实现待推进 | 布局 A 与 [Relayloom 基线](../../DESIGN.md)。 |
| 平台与性能 | 已签核 | Windows x64 首发，macOS/Linux 后续；候选与待验证项见[支持矩阵](../technical-design/support-matrix.md)。 |
| 测试与发布 | 后端回归可用 | `backend/tests` 全量通过（详见下文）；桌面 `typecheck`/`build`/`contract:check` 通过。发布需另行授权。 |

现有实现不因文档更新而自动改变；未执行验收的项目不标为通过。

## 历史回归基线（Python 后端与 Electron 桌面）

- 后端全量复跑 **380 passed，1 warning**（2026-11-28）。已修正文档迁移后的契约副本路径。 [复跑证据](../technical-design/G3-02-validation-results.md)
- 桌面：`npm --prefix desktop run typecheck`、`npm run build`、`npm run contract:check` 均通过（2026-11-26）。
- 契约：`backend/tests/test_contract.py` 校验 `contracts/openapi.yaml` 与实现一致。
- 遗留警告：Starlette 测试客户端引用 `anyio.abc.BlockingPortal` 弃用别名，属上游问题。

## 生命周期管理历史（2026-11-27）

本节保留当时的阶段管理记录，上表保留原功能进度与证据。当时处于 G1 复核 / G2 产品设计收尾，正式门禁结论见 [GATES](GATES.md)，阶段定义见 [LIFECYCLE](LIFECYCLE.md)。P1 代码实施暂停至适用门禁批准；不重复已确认需求和既有回归。

## G1 需求复核进展（2026-11-27）

已确认定位、资源/策略/配置三层方向、PP-01/02/03/04/08；见 [0014](../decisions/0014-resource-policy-config-separation.md) 与 [PRD v2.2 修订草案](../requirements/PRD-v2.2-draft.md)。本轮 PP-05 与 PP-07 检测核心边界已确认，见 [0015](../decisions/0015-failure-protection-and-research-pause.md)。上下游公开生态调研正文已汇合，见 [综合](../research/G1-SYNTHESIS.md)；真实授权样本、详细证据包归档和实际运行验收待补。PP-06/07 核心产品需求已确认，见 [0016](../decisions/0016-source-entry-node-and-compatibility.md)。下一轮直接从 PP-09 引用与复制边界开始，再讨论对象生命周期及配置/交付边界，整体重审 PRD 和 MVP。G1 未关闭；G2/G3 与 P1 实施不启动。旧功能状态表和测试记录仍为原基线证据，不视为新版验收。

## G1 完整候选已编制（2026-11-27）

PP-09～14 逐项确认完毕，见 [0017](../decisions/0017-lifecycle-policy-configuration-delivery.md)。[PRD v2.2](../requirements/PRD-v2.2.md) 和 [MVP v2.2](../requirements/MVP-v2.2.md) 已整合完整需求、首版范围、24 项候选验收及 7 项专项实施条件；DNS 方案 B 明确确认，其余首版细节按授权自主裁定。当前下一步为用户整体审核，不重复逐项 MVP 讨论。兼容实测与原始研究证据包待补，旧回归不等于新版验收。G1 未关闭，G2/G3/P1 不启动；v2.1 批准正文保留，未经批准不正式替代。

## G1 冻结前整体审核（2026-11-27）

已完成 [冻结前审核与批准材料](../requirements/G1-FREEZE-REVIEW.md)：未发现需要重议 PP-01～14 的重大方向冲突；候选补正及验收检查点待整体批准并合并正文。24 项 AC 未执行、C-01～07 未关闭，研究原件与实测仍待补。G1 未关闭，未进入 G2/G3/P1，保留既有未提交文档成果。

## G3 技术方向批准与初版候选规格（2026-11-28，本轮验证前的记录）
[0024](../decisions/0024-g3-architecture-approval.md) 记录用户正式批准六项技术方向。G3-01～07 候选材料已编制，T02/T03 部分实测通过，详见 [技术设计](../technical-design/README.md)、[整体审核](../technical-design/G3-07-freeze-review.md)。C-01～07 未关闭，G3 总门禁仍开放；24 AC 未执行。不启动 G4。现场 HEAD 0987e87，既有未提交成果保留。
