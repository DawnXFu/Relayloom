# G2-06 · 本地 Agent 接续交接（2026-11-28）
项目：Relayloom，E:\Users\dawnxfu\01_Projects\20_Tools\2026-11-26_Relayloom。
当前已完成 G1、G2-01～05、0021 视觉与布局方向批准；G2-06.3/04 设计文档及 44 场景静态视觉稿已编制；Edge 静态渲染 176/176 通过，6 张代表截图走查。详细证据见 [验证报告](G2-06-visual-validation.md)。不把静态检查当作完整交互验收。

## 必读入口（均为仓库内相对路径）
- ../../AGENTS.md、../README.md、../governance/STATUS.md、../governance/GATES.md
- ../requirements/PRD-v2.2.md、../requirements/MVP-v2.2.md、../decisions/0018~0021（按实际文件名）
- G2-04-information-architecture.md、G2-05-interaction-design.md、G2-06.3-page-layout.md、G2-06.4-design-system.md
- prototypes/g2-06-visual-review.html、G2-06-visual-validation.md、G2-06.5-prototype-brief.md（P0～P4 与场景验收）

## 接续顺序
1. 用户明确授权独立原型后，先核对 Git status、依赖/lockfile、已批准范围，保留大量现有未提交的文档修改及历史原型。不执行正式业务构建、不改业务代码、正式契约或现有 lockfile。不得擅自提交、合入或推送。
2. 在 docs/product-design/prototypes/g2-06-workbench/ 建立独立 React/TypeScript/Vite + Ant Design 6.x 原型，采用现有依赖版本可用性核查、主题 Token、Ant Design Icons、按需 dnd-kit；使用独立 mock 数据与可重置场景。仅批准后运行该隔离原型；不接真实后端、代理请求、订阅或凭据。不要直接把静态 HTML 的示意 JS 当作业务逻辑。
3. 实施任务书 P0～P4；重点解决静态稿局限：公共/私有保存边界、动态对象身份与返回焦点、范围与选择、固定/动态引用、规则分类身份和顺序、独立三目标及访问状态、刷新与检测互不阻断、实际影响与诊断。用 PRD/MVP/G2-04/05 约束行为，视觉稿约束外观，发生冲突时以已批准需求和交互为准并登记设计差异。
4. 复核 Playwright 安装与浏览器可执行路径，必要的独立原型依赖按用户授权安装；执行精确 1280×800、1100/900 断点及 800×700 等视口测试，所有场景截图、键盘/焦点、长文本/滚动、对比度、实际 mock 交互测试，记录命令、结果、截图、差异、风险。禁止把模拟测试冒称真实 AC 或兼容性证明。
5. 更新 G2-06.5/06.6 状态，提供用户可启动、可操作的原型与证据；交回 ChatGPT/用户整体审核 G2-07，未经批准不进入 G3。
## 完成定义
原型能在本地独立启动；核心场景可实际操作，不仅跳转静态页面；已批准产品行为及视觉规范覆盖可追溯；缺陷、未验证项和用户审核项有清单；不更改正式业务实现。
