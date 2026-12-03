# 0038 · MPL-2.0 协议确立、按需多内核检测适配器与四页工作台收敛

2026-12-01 · 用户在 G5 真机走查（[G5-DESKTOP-CHECKLIST.md](../validation/G5-DESKTOP-CHECKLIST.md)）后正式批准本决定，并授权由子代理按拆解后的 Spec 与 Issue 分阶段实施、由主 Agent 负责最终验收。本决定修订 [PRD v2.2](../requirements/PRD-v2.2.md) 与 [MVP v2.2](../requirements/MVP-v2.2.md) 的对应条款（不重议 `PP-01～14`），并取代 [0026](0026-single-detection-kernel-and-surface-simplification.md) 的单一检测内核约束、[0029](0029-g5-anytls-bundled-kernel-and-presets.md) 的随包内置内核交付方式及 [0034](0034-lifecycle-simplification-templates-geo-and-i18n.md) / [0037](0037-unified-ruleset-rule-packs-and-single-instance.md) 中的跨配置公共策略/公共规则集/墓碑引用模型。

## 1. 开源协议与单文件便携分发（MPL-2.0）

- **项目许可确立**：Relayloom 采用 **Mozilla Public License 2.0（`MPL-2.0`）**，在仓库根目录提供 `LICENSE` 原文。
- **零内核二进制分发**：便携候选包不再随包携带 `kernels/sing-box.exe` 或任何 GPLv3 内核二进制；分发包收敛为纯 `MPL-2.0` 单文件 `relayloom.exe`（附 `LICENSE`、`README.txt`、`THIRD_PARTY_LICENSES.md` 与 `SHA256SUMS.txt`）。
- **核心功能零内核依赖**：来源导入、配置编排、Mihomo YAML / sing-box JSON / URI-Base64 生成及本机订阅交付均不依赖任何外部内核即可运行。

## 2. 内核按需获取机制与多适配器接缝（`kernel.Manager` + `probe.Adapter`）

- **三家主流适配器**：首版支持用户自选 **`sing-box`**、**`Mihomo`**、**`Xray-core`** 作为主动连通性检测内核（同一时刻激活 1 个），仅用于独立主动检测（不改变产物或自动筛选节点）。
- **双通道安装与校验（`kernel.Manager`）**：
  1. **官方清单一键安装**：内置经审核的官方 Windows x64 版本清单（含版本号、官方 Release 下载地址、归档路径与固定 SHA-256），支持可选代理/镜像流式下载、限额校验、解压、SHA-256 与版本命令强校验后原子存入 `%LOCALAPPDATA%\Relayloom-v2\kernels\<adapter>\`，支持进度推送与取消。
  2. **本地导入放行**：通过原生文件框选取本机 `.exe`，计算实测 SHA-256 与版本号；命中内置清单直接激活，未命中清单则向界面返回实测摘要与版本，经用户显式确认信任后启用。
  3. **卸载与切换**：支持在设置页切换当前激活适配器、查看支持协议矩阵或移除已安装内核。
- **独立进程与隔离不变**：所有内核调用仍经过进程内互斥锁 `KernelGate`、ACL 私有临时目录与 Windows Job Object 进程树回收，绝不把二进制直接 `//go:embed` 进主程序，也不向前端暴露本机绝对路径。
- **协议兼容性与前置引导（修复 `C2-1`）**：
  - 未安装或内核校验失败时，前端测速入口**直接弹出安装/导入引导**，禁止先转圈再显示 `✕ 不可达`。
  - 各 `probe.Adapter` 前置检查 `Supports(Connection)`；如 `Xray-core` 遇到 `Hysteria2` / `TUIC` / `AnyTLS` 时明确返回 `PROBE_KERNEL_UNSUPPORTED_PROTOCOL` 并建议切换适配器，不误报节点不可达。

## 3. 配置内自包含与“四页工作台”收敛

- **取消跨配置公共策略与公共组/规则集库**：
  - 彻底移除独立的「代理组」「规则资源」「分流策略」「DNS 策略」四个顶级页面，左侧导航收敛为 **4 个核心入口**：**配置（Configurations）**、**来源（Sources）**、**日志（Logs）**、**设置（Settings）**。
  - **规则包定位不变**：内置 3 套标准纯规则包（远程 / Geo / 离线）与外部 `.rlpack.json` 仍作为可移植规则资产保留，用于向某份配置内导入或从配置内导出规则集。
- **配置聚合根（`Configuration`）**：
  - 每份配置独立维护：`Scope`（仅引用 `SourceID` / `NodeID`）、配置内 `Groups[]`（`fixed` / `select` / `urltest`）、配置内 `RuleSets[]`（单层 `manual` / `file` / `remote` / `geo`）、**分流与出口绑定合一的 `Routing`（有序规则 + 直接选择出口 + 末尾唯一兜底）**、**可选 `DNS`（开关关闭走目标原生默认，开启后同屏配解析器/规则/出口）** 以及 `Targets`（三格式交付）。
  - 跨配置复用通过 **「复制配置（深拷贝）」** 与 **「规则包 `.rlpack.json` 导入/导出」** 完成，不再维护跨配置的规则集/策略/公共组依赖图、多级墓碑表及跨 5 类对象的反向确认状态机。
- **预发布数据库全新收敛**：采用干净 schema（`schema_version = 2` 或全新结构，拒绝不认识的旧库以保障安全边界），删除失效的多表 DAO（`routing` / `dns` / `groups` / `rules` / `tombstone`）与冗余服务（`PoliciesService` / `ResourcesService` / `DiagnosticsService`），Desktop Wails 服务收敛为 **`ConfigService`、`SourceService`、`TasksService`、`WorkspaceService`** 4 个深模块。

## 4. 顺带修复的 G5 走查缺陷

1. **`C2-2`**：排查并根治 Wails v3 WebView2 下设置页 Ant Design `<Select>` 下拉无法展开问题（含 `getPopupContainer` / 滚动容器检查）。
2. **`C3-2`**：单个节点卡片检测中按钮直接切换为红色「停止检测」可取消；优化失败短标签可读性，不再只呈模糊的 `✕`。
3. **`C4-1`**：修复规则包列表 `.pack-row` 右侧按钮组收缩换行问题，保持单行对齐。
4. **`C2-1`**：未安装或损坏检测内核时直接弹出引导与原因提示，消除转圈误报 `✕ 不可达`。
