# 0027 · G4 正式闭合

2026-11-29 · 项目产品负责人（用户）审核通过并正式批准 G4 PASS、关闭 G4 门禁。开发基线为 `g4/mvp` 的 `daf20be`，本决定首次进入 Git 的提交为 G4 正式闭合记录。 [门禁台账](../governance/GATES.md)

闭合范围为 I01～I18 全部工程开发工作包，以及 0026 批准的单一检测内核、接口收敛和所有权与引用依赖图变更。开发基线复核通过，Go production tests 119 项（含子用例），Go vet 通过，前端单测 5 项及 TypeScript 类型检查通过。Windows x64 便携包和未签名 MSIX 候选已就绪。 [实施计划](../implementation/PLAN.md) · [I18 开发回归与候选](../implementation/I18.md) · [I18 许可清单](../implementation/I18-licenses.md) · [0026](0026-single-detection-kernel-and-surface-simplification.md)

## 遗留风险与交接

- G5 正式验收覆盖 24 项 M-AC、C-01～07 的真实场景验证、干净 Windows 的安装与启动、WebView2、托盘和原生打开/保存对话框人工走查，以及真实客户端导入与流量验证。生产默认检测内核放行列表为空，接入真实对端前须完成安全放行。 [MVP 验收矩阵](../requirements/MVP-v2.2.md) · [C-01～07 余项](../technical-design/G3-07-freeze-review.md) · [安全放行基线](../technical-design/dependency-baseline.md)
- G6 负责包签名、最终分发许可和正式发布。 [发布维护](../release/README.md)

G5 与 G6 仍待用户各自单独授权，不因 G4 闭合自动启动。
