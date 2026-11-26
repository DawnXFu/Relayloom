# 决策 0010：另立新仓库作为产品基线

日期：2026-11-26 · 状态：已确认（用户指示新建项目，按产品名 Relayloom 命名）

## 背景

旧仓库 `2026-10-10_Proxy-Converter-Stack` 的需求、决策与验收描述的是前一代产品：订阅轮换、版本回滚、升级不降级，以及“从旧格式工作区迁移”的完整承诺。2026-11-26 的设计拷打确认本产品是全新产品，旧版没有需要迁移的用户数据，上述承诺不成立。

## 决定

1. 本项目在 `E:\Users\dawnxfu\01_Projects\20_Tools\2026-11-26_Relayloom` 独立建立，旧仓库保持只读归档，仅作追溯。
2. 继承的对象是**代码与仍然成立的文档**，不是旧仓库的需求、计划与验收：`backend/src`、`desktop`、`contracts`、产品与治理文档、决策 0001–0009。
3. 放弃旧格式迁移路径：删除 `storage/legacy_migration.py`、`storage/copy_manifest.py`、迁移与副本测试，以及 `Workspace` 的 `before_state_load`/`initial_state` 钩子。`state.json` 只接受 schema 2，遇到其它 schema 直接拒绝且不改动文件（`StateSchemaUnsupported`）。
4. I01 的剩余范围随之收窄为：启动预检（拒绝不安全目录）、对象/引用派生、删除保护。迁移中断恢复与全量迁移校验不再作为交付项。
5. 决策编号在本项目内重新起算，本文件即 0010；0001–0009 沿用旧仓库编号，语义不变。

## 影响

- `docs/implementation/`、`docs/research/`、`docs/review/` 与旧设计文档未复制；相关结论若仍需要，回到归档仓库查阅。
- 旧仓库的未提交改动（I01 引用模块、副本清单、契约 409 描述）以本仓库的当前状态为准，不再合并回去。
- 产品行为以 PRD 与决策 0001–0009 为准；与旧仓库冲突时以本项目文档为准。

## 未决

- 旧仓库是否打归档标签、是否保留其 git 历史：待用户确认。
- 桌面端是否能从旧 `Evidence`/`selfcheck` 脚本中剥离与旧 Issue 绑定的部分：见[计划书](../implementation/PLAN.md)。
