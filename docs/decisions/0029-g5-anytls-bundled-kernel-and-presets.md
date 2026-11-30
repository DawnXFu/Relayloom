# 0029 · G5 真机走查范围核准：anytls、随包可核验检测内核与内置预置规则

2026-11-29 · 用户在 G5 批次 C 真机走查中确认批准以下三项产品与分发边界调整（作为 [0026](0026-single-detection-kernel-and-surface-simplification.md) 的增量授权），并授权修复走查发现的桌面 UX 缺陷：

1. **协议范围扩展 `anytls`**：
   - 将 `anytls` 纳入来源解析（`anytls://` URI、Clash/Mihomo YAML、sing-box JSON）、连接参数校验、三类目标产物编译（Mihomo YAML、sing-box JSON、URI/Base64）以及 sing-box 主动检测路径。
   - 保持对未知字段不静默丢弃的语义保真约束；`anytls` 节点在 G5 已放行的 `sing-box v1.14.6` 与 `Mihomo v1.19.34` 上均完成实核校验。
2. **随包内置可核验的 `sing-box v1.14.6` 检测内核（受控 GPLv3 分发）**：
   - 便携候选包在 `kernels/sing-box.exe` 随包携带经 G5 批次 B 安全签核的官方 `sing-box v1.14.6`（SHA-256 `fc8ccbf26ea9d351ec3d7484e6420427513aca2b3d9520b5d68f23efa2f7d419`），并附带 `kernels/SING_BOX_LICENSE.txt` 及官方对应源码归档链接（`https://github.com/SagerNet/sing-box/releases/tag/v1.14.6`），满足 GPL-3.0-or-later 通知与对应源码提供要求。
   - 宿主启动与设置读取自动发现随包内核并以固定 SHA-256 与版本放行（用户仍可在设置页手动替换自定义 `.exe` 覆盖）；Git 仓库继续保持零内核二进制入库。
3. **内置已审查预置规则与一键模板**：
   - 新增 5 组完全由项目依据 RFC 网段与公开常用域名自维护的预置规则包（`局域网与私有地址（LAN）`、`常用国内直连域名（基础）`、`常用 AI 服务域名`、`常用海外与开发平台`、`常见广告与追踪（基础）`），零第三方规则库许可风险，标记为 `Relayloom-Builtin` 后允许保存与跨策略复用；未经过审查的任意规则仍由 `PRESET_LICENSE_REQUIRED` 拦截。
   - 在规则资源页提供“导入预置规则”，并在分流策略与 DNS 策略页提供“使用预置模板”一键生成独立策略骨架（后续按配置独立绑定出口，无模板继承）。

对应 M-AC-01/04/05/06/15/18/19/23/24，以及 [G5 验收计划](../validation/G5-PLAN.md)、[许可清单](../implementation/I18-licenses.md)。
