# 计划书（草案，待评审）

更新于 2026-11-26 · 基线见[决策 0010](../decisions/0010-new-project-baseline.md)，阶段见[状态](../governance/STATUS.md)

本文件保留旧实施计划及历史证据；G1 v2.2 已冻结，但新版计划须经 G2/G3 批准后重审，以下旧任务不可直接领项。已完成项只作基线，不再重复勾选；未完成项按依赖排列，完成后在本文件补证据链接。需求见 [PRD v2.2](../requirements/PRD-v2.2.md)，首版范围见 [MVP v2.2](../requirements/MVP-v2.2.md)。

## 已完成

| 项 | 产出 | 证据 |
|---|---|---|
| 数据层与启动安全 | 状态事务、实例锁、密钥盒、[启动预检](../technical-design/startup-preflight.md) | `backend/tests/test_i01_preflight.py` |
| 对象与引用派生 | `core/references.py`：对象、引用、反向查找、悬空引用 | `backend/tests/test_i01_references.py` |
| 删除保护 | 被配置引用的来源、被配置或版本引用的策略修订拒绝删除（409） | 同上；契约 `contracts/openapi.yaml` |
| 旧产品内容剥离 | 迁移模块、副本清单、旧构建证据与旧自检脚本移除；状态只认一种格式 | [0010](../decisions/0010-new-project-baseline.md)、[0011](../decisions/0011-rename-everything-to-relayloom.md) |

## 待办

| # | 项 | 依赖 | 验收要点 |
|---|---|---|---|
| P1 | 订阅刷新语义落地核对 | 无 | 成功获取才更新节点；解析为零保留旧数据；不判定可用性；不自动改来源/配置 |
| P2 | 手动连通测试 | P1 | 先定“测试是否影响任何状态”，再做端点与界面 |
| P3 | 刷新变化提示 | P1 | 呈现形式待用户定；不阻断刷新 |
| P4 | 桌面界面按基线推进 | P1–P3 的接口确定 | 布局 A、窄窗与键盘走查 |
| P5 | ~~桌面端与旧 Issue 绑定的 selfcheck 剥离~~ 已完成 | — | 旧 `evidence/`、`checks.*.manifest.json`、kernel-handshake 与 selfcheck 脚本已删除 |
| P6 | 候选包与真实客户端验收 | P1–P5 | Windows x64 首发；逐项关联需求与验收 |

## 需要用户决定

1. 旧仓库是否打归档标签、是否保留 git 历史。
2. P2 的手动连通测试允许影响哪些状态（仅记录、还是写回节点可用性）。
3. P3 的变化提示形式（页内提示、任务记录、还是仅在版本页对比）。

## 生命周期约束（0013）

本计划是实施任务台账，不是生命周期总计划。阶段顺序与门禁见 [生命周期](../governance/LIFECYCLE.md) 和 [门禁](../governance/GATES.md)。当前先 G1 复核、G2 收尾、G3 技术设计审核；P1 代码实施暂缓，P6 归属验收与发布的交付工作。保留此前完成项及证据。

## G1 暂停实施补充（0015）

P1–P6 保留为原实施计划，不据此启动任务；节点检测核心边界已确认（导入与主动检测、结果仅供参考），旧 P1/P2 条款待新版需求与验收重审。[上下游调研综合](../research/G1-SYNTHESIS.md) 已完成；[0016](../decisions/0016-source-entry-node-and-compatibility.md) 确认 PP-06/07 核心，旧 P1/P2 及验收须重审。下一轮 G1 从 PP-09 开始；不把调研结果直接当实施授权。

## 0018 冻结后约束

P1～P6 为历史台账。PP-07 已确认检测只记录结果，P2 不再待用户决定；P3 呈现归 G2。G2 待独立批准，G3 后方可重审实施计划；不启动任何代码任务。

## G3 候选新实施计划（0024）
新版 [18 项工作包及全部 AC 追溯](../technical-design/G3-06-implementation-test-plan.md) 已编制；待 G3 总门禁关闭及 G4 授权后正式领项。旧 P1～P6 仅历史记录，未发布 GitHub Issue。当前无新版实施项已完成。

2026-11-28 准入审核建议 G3 PASS。C-01～07 完整验证仍开放，G4 与 G5 的责任工作包及验收条件已明确。用户批准后 I01 先建工程骨架和工具链锁。I12/I13/I16 处理真实对端前须按依赖基线完成内核放行。 [准入与专项分工](../technical-design/G3-07-freeze-review.md) · [依赖基线](../technical-design/dependency-baseline.md)
