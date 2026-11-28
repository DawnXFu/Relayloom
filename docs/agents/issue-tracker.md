# Issue tracker: GitHub

仓库：`DawnXFu/relayloom`。使用 `gh` CLI 管理 Issues。

## 操作约定

- 每个实施任务一个 Issue，列出获批需求与设计的链接、需求 ID、验收 ID、范围和阻塞依赖。需要父 Issue 时，用它组织规格下的实施任务。
- 创建：`gh issue create --repo DawnXFu/relayloom --title <title> --body-file <file>`。多行正文用文件提交。
- 读取：`gh issue view <number> --repo DawnXFu/relayloom --json number,title,body,labels,comments`。
- 列表：`gh issue list --repo DawnXFu/relayloom --state open --json number,title,body,labels`。
- 修改正文用 `gh issue edit --body-file`；标签用 `--add-label` / `--remove-label`。完成后记录证据再关闭。
- 子任务优先使用 GitHub sub-issues；不可用时父 Issue 列任务清单，子 Issue 标记 `Part of #<parent>`。
- 阻塞依赖优先使用 GitHub 原生关系；不可用时正文记录 `Blocked by: #<number>`。阻塞任务全部关闭后才可执行。
- “发布任务”表示创建 GitHub Issue；“读取任务”表示读取对应 Issue。
- PRs as a request surface: no.

## 规格与执行证据

[文档地图](../README.md)列出产品需求和已批准设计的权威入口。[工作流程](../governance/WORKFLOW.md)规定新增实施任务的门禁。GitHub 保存任务、执行状态和证据。既有重构规格与任务在[历史实施索引](../implementation/PLAN.md)追溯，原始文档保存在提交 `b27538c`。

接口审核任务关闭必须以用户明确批准为依据；自动检查通过不能替代批准。业务实现任务在此前保持阻塞。准备新 worktree 是执行环境前提，不占开发任务编号。

## 本地阶段

当前仓库无远程；未授权创建 GitHub Issue。先在 [实施计划](../implementation/PLAN.md) 记录任务与证据，待远程和发布任务获授权后再使用上述 GitHub 操作。
