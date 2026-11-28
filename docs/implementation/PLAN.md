# 工程开发计划

## G4 执行台账

2026-11-28 · 用户已批准关闭 G3 并启动 G4。I02～I18 按工作包依赖推进。I12/I13/I16 接入真实对端前须完成内核放行。 [0025](../decisions/0025-g3-freeze-g4-authorization.md) · [工作包与 AC](../technical-design/G3-06-implementation-test-plan.md) · [专项分工](../technical-design/G3-07-freeze-review.md) · [内核使用边界](../technical-design/dependency-baseline.md)

- [x] I01 · 工程骨架、CI、工具链锁、分层依赖测试及 G2 通用组件。WS-05/08，M-AC-15/24。 [开发证据](I01.md)
- [x] I02 · 本地工作区、数据库事务、密钥、ACL、备份恢复和启动保护。WS-01/02/04/08，M-AC-10/12/13/24。 [开发证据](I02.md)
- [x] I03 · 类型化桌面接口、事件及诊断、原生文件 handle、前端查询与草稿。WS-03～06、PUB-07，M-AC-12/13/24。 [开发证据](I03.md)
- [x] I04 · 输入识别、逐条解析、保真矩阵、请求身份与元信息、原始记录。SRC-01～06，M-AC-01/02/15/16。 [开发证据](I04.md)
- [ ] I05 · 多入口独立刷新、关联及稳定身份、缺失诊断、定时与变更通知。依赖 I04。SRC-04～09，M-AC-02/11/16/17。 [工作包](../technical-design/G3-06-implementation-test-plan.md)

## 历史实施记录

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

