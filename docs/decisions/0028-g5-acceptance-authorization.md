# 0028 · G5 测试验收启动授权

2026-11-29 · 项目产品负责人（用户）明确确认关闭 G4 并正式授权启动 **G5 测试验收**阶段。验收对象为 G4 固定候选基线 `daf20be`（闭合记录 `d6e1c86`，见 [0027](0027-g4-freeze-closure.md)）。 [门禁台账](../governance/GATES.md) · [验收入口](../validation/README.md)

## 验收范围与边界

- 逐项执行 [MVP v2.2](../requirements/MVP-v2.2.md) 的 **24 项 M-AC**、§7（0019 补充检查点）以及 [C-01～07](../technical-design/G3-07-freeze-review.md) 的 G5 真实场景余项。
- 固定候选包为 `g4/mvp` 基线 `daf20be` 构建的 Windows x64 便携包与未签名 MSIX 候选（零捆绑内核、默认内核放行列表为空）。 [候选与交接](../implementation/I18.md) · [许可清单](../implementation/I18-licenses.md)
- 接入真实对端与真实客户端前，外部检测内核（sing-box）及真实目标客户端（Mihomo / sing-box / 纯节点客户端）的固定版本须完成安全核验与用户放行裁决。 [安全与许可基线](../technical-design/dependency-baseline.md)
- G5 仅执行验收、证据归档与必要的缺陷定位；若发现阻塞性缺陷或规格冲突，须先记录并经用户确认后再修改代码或重开受影响门禁。**G6 发布、分支合入 `master` 与 `git push` 仍待各自单独授权。**
