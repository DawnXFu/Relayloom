# 计划书（草案，待评审）

更新于 2026-11-26 · 基线见[决策 0010](../decisions/0010-new-project-baseline.md)，阶段见[状态](../governance/STATUS.md)

本文件是本项目的唯一实施计划。已完成项只作基线，不再重复勾选；未完成项按依赖排列，完成后在本文件补证据链接。需求见 [PRD](../product/PRD.md)，首版范围见 [MVP](../product/MVP.md)。

## 已完成

| 项 | 产出 | 证据 |
|---|---|---|
| 数据层与启动安全 | 状态事务、实例锁、密钥盒、[启动预检](../design/startup-preflight.md) | `backend/tests/test_i01_preflight.py` |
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
