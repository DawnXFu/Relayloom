# 跨阶段调研

研究资料用于支持决策与验证，不直接构成产品承诺。当前候选兼容性资料见 [支持矩阵](../technical-design/support-matrix.md)；旧仓库保持只读，本次不复制历史调研。

## G1 并行调研（2026-11-27）

原暂停依据见 [0015](../decisions/0015-failure-protection-and-research-pause.md)。现两份公开生态报告正文已在主会话汇合，见 [G1-SYNTHESIS](G1-SYNTHESIS.md)；已确认需求见 [0016](../decisions/0016-source-entry-node-and-compatibility.md)。

| 任务 | 任务书 | 独立成果目录 | 状态 |
|---|---|---|---|
| G1-UPSTREAM | [上游订阅服务与输入兼容性](G1-UPSTREAM.md) | `docs/research/results/upstream/` | 公开报告已汇合；完整成果包归档、授权样本与实测待补 |
| G1-DOWNSTREAM | [下游客户端市场与内核兼容性](G1-DOWNSTREAM.md) | `docs/research/results/downstream/` | 公开报告已汇合；完整成果包归档及运行/GUI 验收待补 |

两项任务可独立并行，不需要彼此的成果作为前置。各自只写指定成果目录，报告、矩阵、脱敏样例、证据和 handoff.md 一并保存。公共文档、代码、门禁及正式需求只由主会话统一更新。无法实测的项目必须标记未验证。

主会话已据两份报告逐项确认 PP-06/07 核心产品需求。后续按 [调研综合](G1-SYNTHESIS.md) 补足证据；PP-01～14 均已确认；G1 已批准（[0018](../decisions/0018-g1-requirements-freeze.md)）。后续证据归 G3；G2/G3 及实施须另行授权。
