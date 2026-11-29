# 生命周期门禁台账

| 门禁 | 当前结论 | 待审核材料 |
|---|---|---|
| G1 | 已关闭（2026-11-27，用户整体批准）；仅冻结需求范围，未验兼容 | [PRD v2.2](../requirements/PRD-v2.2.md)、[MVP v2.2](../requirements/MVP-v2.2.md)、[审核](../requirements/G1-FREEZE-REVIEW.md)、[批准与替代关系 0018](../decisions/0018-g1-requirements-freeze.md)；冻结提交为首次包含 0018 的本地提交 |
| G2 | 已关闭（2026-11-28，用户整体批准）；G2-01～07 已冻结 | [0022](../decisions/0022-g2-product-design-freeze.md)、[产品设计](../product-design/README.md)、[G2-07 整体审核](../product-design/G2-07-freeze-review.md)、[独立原型验证](../product-design/G2-06.5-prototype-validation.md)；V03 替代已批准；R-01～04 留后续。冻结记录提交为首次包含 0022 的本地提交 |
| G3 | PASS，已关闭（2026-11-28，用户正式批准，审核基线 `4109ac1`）。C-01～07 完整验证仍开放 | [冻结记录 0025](../decisions/0025-g3-freeze-g4-authorization.md) · [准入与余项](../technical-design/G3-07-freeze-review.md) · [安全与许可](../technical-design/dependency-baseline.md) |
| G4 | PASS，已关闭（2026-11-29，用户正式批准，开发基线 `daf20be`）；闭合记录提交为首次包含 0027 的本地提交 | [闭合记录 0027](../decisions/0027-g4-freeze-closure.md) · [I01～I18 证据台账](../implementation/PLAN.md) · [开发回归、候选与交接](../implementation/I18.md) · [许可清单](../implementation/I18-licenses.md) · [0026](../decisions/0026-single-detection-kernel-and-surface-simplification.md) |
| G5 | 已授权，验收进行中（2026-11-29，候选基线 `daf20be`） | [启动授权 0028](../decisions/0028-g5-acceptance-authorization.md) · [G5 验收计划与矩阵](../validation/G5-PLAN.md) · 24 项 M-AC、干净 Windows、目标版本及真实客户端验收 |
| G6 | 未批准 | 候选包、验收结论、发布授权 |

关闭门禁须记录日期、审核人、对应提交、范围、证据链接、遗留风险和明确批准。当前 G1～G4 已关闭，G5 已获授权进行中，G6 待单独授权。

遗留风险包括未放行内核及尚缺的真实场景证据。开发阶段按受控使用边界推进，正式 24 项 M-AC 归 G5。若关键语义无法实现，重开受影响 G1 条款。 [整体审核](../technical-design/G3-07-freeze-review.md)
