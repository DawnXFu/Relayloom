# 05 测试与验收

2026-11-29 · G5 已获用户正式授权启动，验收对象为 G4 固定候选基线 `daf20be`（闭合提交 `d6e1c86`）。 [启动授权 0028](../decisions/0028-g5-acceptance-authorization.md) · [G5 验收计划与 24 项 M-AC 矩阵](G5-PLAN.md) · [MVP v2.2 验收标准](../requirements/MVP-v2.2.md) · [C-01～07 专项分工](../technical-design/G3-07-freeze-review.md)

## 验收原则

- 逐项记录测试条件、候选提交与包摘要、固定目标/内核版本、脱敏输入、预期与实际结果、证据路径及结论。
- 静态校验、合成测试与真实客户端导入/运行分别标注，不得以开发回归或格式可读替代真实运行语义。
- 外部检测内核（sing-box）与真实目标客户端（Mihomo / sing-box / 纯节点客户端）在接入真实对端前，须先依据 [安全与许可基线](../technical-design/dependency-baseline.md) 完成版本核验与用户放行裁决。

> 历史记录：旧版 v2.1 后端 380 项回归记录归档于 [STATUS](../governance/STATUS.md)，不作为 G5 验收通过依据。
