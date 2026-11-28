# Relayloom · G2-06.5 独立交互原型工程

本目录为 Relayloom 项目 **G2-06.5 阶段** 的独立 React + TypeScript + Vite + Ant Design 6.x 交互原型，仅用于产品交互、信息架构与“澄湖蓝”视觉体系的本地模拟验证。

> **重要边界声明**：本原型不接入真实后端、不修改正式业务代码或正式 OpenAPI 契约、不读写真实用户凭据或订阅、不发送真实网络代理检测请求；所有模拟结果均不代表真实格式兼容性、内核行为或正式 AC（C-01～07 / 24 AC 仍保持未执行）。

## 本地启动

```bash
cd docs/product-design/prototypes/g2-06-workbench
npm install
npm run dev
```

启动后访问 `http://127.0.0.1:4173`。顶部原型控制栏支持切换并重置以下 4 种预设场景（也可通过 URL 参数 `?preset=default|first_fail|empty|long_text` 直达）：
- `default`：标准综合场景（3 来源 + 自建 + 多入口，配置共享策略但绑定不同出口，sing-box 因 DNS 未绑定保留旧产物）
- `first_fail`：首次失败与无快照场景（入口 B 首次失败无快照 + sing-box 首次生成失败无有效产物）
- `empty`：空配置工作台场景
- `long_text`：中文长文本与窄窗压力测试场景

## 构建与 Playwright 自动化验证

```bash
cd docs/product-design/prototypes/g2-06-workbench
npm run build
# 在另一终端或同命令启动 vite preview 后运行：
node tests/e2e.mjs
```

验证产物与截图输出至 `evidence/playwright-report.json` 及 `evidence/*.png`。

## 页面与组件索引

| 模块 | 文件 | 职责 |
|---|---|---|
| 领域类型 | `src/types/domain.ts` | 配置、来源、入口、逻辑节点、连接定义、代理组、规则、分流、DNS、目标产物模型 |
| 预设数据集 | `src/data/presets.ts` | 4 套可重置模拟场景数据 |
| 派生与校验 | `src/utils/domainHelpers.ts` | 目标依赖独立重算、检测汇总、循环引用检查、范围与完整性校验 |
| 全局状态机 | `src/state/AppStateContext.tsx` | 导航历史栈、列表位置恢复、未保存离开三选项拦截、全量模拟状态变更 |
| 布局框架 | `src/components/AppShell.tsx` | 208px/56px 可折叠侧栏、44px 顶部栏、面包屑、场景重置栏 |
| 统一选择器 | `src/components/UnifiedPickers.tsx` | 范围选择器、出口绑定选择器（含范围外显式加入）、组成员/规则选择器 |
| 通用组件 | `src/components/CommonUI.tsx` / `ContextDrawer.tsx` | 状态编码、通知横幅、固定保存栏、右侧上下文抽屉（含 Escape 与焦点恢复） |
| 业务页面 | `src/pages/*.tsx` | 配置总览/详情、代理来源、代理组（dnd-kit + 键盘排序）、规则资源、分流策略、DNS 策略、设置 |
