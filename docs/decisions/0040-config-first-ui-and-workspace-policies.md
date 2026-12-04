# 0040 · 配置优先桌面界面架构与工作区级策略对象恢复

2026-12-03 · 本决定确立 Relayloom 0040 的界面信息架构与策略对象所有权模型，正式规格正文为 [0040 UI 与策略规格](../technical-design/0040-UI-AND-POLICY-SPEC.md)。本决定局部替代 [0038 §3](0038-mpl2-kernel-adapters-and-workbench-consolidation.md#3-配置内自包含与四页工作台收敛) 与 [0039](0039-configuration-import-and-local-policy.md) 中的内嵌策略/规则集所有权条款，同步更新 [PRD v2.2](../requirements/PRD-v2.2.md) 与 [MVP v2.2](../requirements/MVP-v2.2.md) 的对应描述（不重议 `PP-01～14`）。

> [!NOTE]
> 本文档及配套规格属于 **0040 Phase A（决策与追溯）** 治理交付物，未改变现行源码、SQLite schema 或 G5 候选包，也不替代后续阶段实施授权、G5 真机验收或 G6 发布授权。

---

## 1. 背景与治理冲突裁决

[0038](0038-mpl2-kernel-adapters-and-workbench-consolidation.md) 曾将左侧导航收敛为 4 个入口，并把 `ProxyGroup`、`RuleSet`、`Routing`、`DNS` 全部内嵌进 `Configuration`；[0039](0039-configuration-import-and-local-policy.md) 在此基础上补充了完整 Mihomo YAML 导入、配置私有来源/节点（`OwnedSource` / `OwnedNode`）、局部写锁、上游身份匹配与本地分流/DNS 叠替（`LocalPolicy`）。

在 0040 桌面界面重设计中，工作台确立了「配置优先（Config-First）」与「一级对象目录」结构：用户需要从左侧导航直接进入**分流策略**、**DNS 策略**与**规则集**的一级目录和独立编辑详情，执行跨配置引用、策略复制、删除影响预览与「返回配置」上下文跳转。这与 0038/0039 的“配置内嵌 `Routing`/`DNS`/`RuleSet`、禁止跨配置引用”产生直接冲突——**不能在纯前端通过按名聚合或拿配置 ID 伪造策略身份**。

经裁决，0040 采用如下正式方案：**恢复 `RoutingPolicy`、`DnsPolicy` 与公共 `RuleSet` 为工作区级、具有稳定身份的可复用对象**；同时保留 0039 的配置私有来源/节点/代理组模型与 0038 的 `MPL-2.0` 多内核检测适配器架构。

---

## 2. 被替代与保留的条款对照

### 2.1 对 0038 的替代与保留

| 0038 条款 | 0040 处置 | 说明 |
|---|---|---|
| **§1 MPL-2.0 与零内核单文件分发** | **原样保留** | 根目录 `LICENSE`、单文件 `relayloom.exe` 与零内核依赖构建/交付规则不变。 |
| **§2 `kernel.Manager` + `probe.Adapter`** | **原样保留** | `sing-box`、`Mihomo`、`Xray-core` 按需安装/导入校验、隔离进程与 `Supports(Connection)` 前置检查不变。 |
| **§3 四页导航（配置/来源/日志/设置）** | **被替代** | 扩展为 **4 组 8 入口** 左侧导航（工作台、资源管理、策略编排、系统）。 |
| **§3 配置详情多 Tab 工作台** | **被替代** | 取消 4/5-Tab 编辑页，改为 **配置组成（摘要 + 集中绑定卡）** 与 **交付与诊断** 两个平级一级组。 |
| **§3 取消跨配置公共策略与公共规则集** | **被替代** | 恢复工作区级 `RoutingPolicy`、`DnsPolicy` 与公共 `RuleSet`；`ProxyGroup` 仍维持配置私有。 |
| **§3 4 个 Wails 服务收敛** | **局部扩展** | 保留 `WorkspaceService`、`TasksService`、`SourceService`、`ConfigService` 职责，并按需要新增 `PolicyService`（或扩展 `ConfigService`）承载独立策略与规则集命令；不恢复 0038 已废除的多级墓碑表与旧 `DiagnosticsService`。 |
| **§4 走查缺陷修复（C2-1/C2-2/C3-2/C4-1）** | **原样保留** | 相关修复与约束在 0040 新组件体系中继续保持。 |

### 2.2 对 0039 的修订与保留

| 0039 条款 | 0040 处置 | 说明 |
|---|---|---|
| **完整导入与配置私有来源/节点/代理组** | **原样保留** | `InputOrigin`、`OwnedSource`、`OwnedNode`、`ProxyGroup`、`MemberEdge`、`Targets`、`ConnectionPreferences` 仍归属单一 `Configuration`，不做跨配置去重或跨配置共享来源/组。 |
| **写锁、身份匹配与删除抑制** | **原样保留** | `CONFIGURATION_UPDATING` 写锁、上游 ID + 唯一指纹回退、`Suppressed` 删除抑制、粘滞失效与显式 `Reselect` 恢复不变。 |
| **配置内嵌 `Routing` / `DNS` / `RuleSet` 所有权** | **被修订** | `RoutingPolicy`、`DnsPolicy` 与 `RuleSet` 升格为工作区级独立对象；`Configuration` 只保存策略引用（`routingPolicyRef` / `dnsPolicyRef`）、分类出口绑定（`categoryBindings`）与解析器出口绑定（`resolverOutboundBindings`）。 |
| **`follow` / `overlay` / `replace` 分流与 DNS 语义** | **保留并适配** | 保留“本地规则在订阅之前、唯一末尾兜底、DNS 跟随/本地覆盖”核心语义，并在 [0040 规格](../technical-design/0040-UI-AND-POLICY-SPEC.md) 中明确其在跨配置共享策略下的读写与刷新传播规则。 |
| **复制配置（`Copy`）重接规则** | **局部修订** | 复制配置时重接私有对象（来源、节点、代理组、目标、连接偏好）并把 `categoryBindings` / `resolverOutboundBindings` 映射到新私有出口，**但保留共享 `routingPolicyRef` 与 `dnsPolicyRef`（不克隆公共策略与公共规则集）**。 |
| **demo v1 → v3 一次性转换（AC-0039-07）** | **历史保留** | 已完成的 v1 → v3 转换记录与证据不变；0040 引入的 v3 → v4 迁移面向现行 schema v3 工作区。 |

---

## 3. 对象所有权与范围边界矩阵

| 对象 | 所有权层级 | 生命周期与引用边界 | 一级导航呈现方式 |
|---|---|---|---|
| `Configuration` | 工作区独立根 | 组合与交付单位；持有私有资源、策略引用、出口绑定、目标与产物 | **工作台 → 配置**（总览网格 + 详情组合/交付页） |
| `InputOrigin` / `OwnedSource` / `OwnedNode` | **配置私有** | 随所属配置创建、刷新、复制与级联删除；不允许跨配置共享同一来源/节点身份 | **资源管理 → 来源与节点**（按所属配置分组/筛选视图，不伪造跨配置来源身份） |
| `ProxyGroup` / `MemberEdge` | **配置私有** | 随所属配置创建、复制与删除；仅引用同配置内节点/来源/子组及内置出口 | **资源管理 → 代理组**（按所属配置分组/筛选视图，不伪造跨配置公共组） |
| `RuleSet` | **工作区公共** | 独立稳定身份；`manual` / `file` / `remote` / `geo` 单层规则；跨 `RoutingPolicy` 与 `DnsPolicy` 复用；复制策略共享引用不克隆 | **资源管理 → 规则集**（目录 + 全页编辑器） |
| `RoutingPolicy` | **工作区公共** | 独立稳定身份；维护规则层（`follow` / `overlay` / `replace`）、规则顺序、规则集引用与唯一末尾兜底；不硬编码配置私有出口 | **策略编排 → 分流策略**（目录 + 策略工作区 + 引用配置） |
| `DnsPolicy` | **工作区公共** | 独立稳定身份；维护模式（`follow` / `local`）、解析器、引导依赖、默认解析器与域名匹配；不硬编码配置私有出口 | **策略编排 → DNS 策略**（目录 + 策略工作区 + 引用配置） |
| `categoryBindings` / `resolverOutboundBindings` | **配置私有** | 存于 `Configuration`，按稳定 `Rule.ID` / `Resolver.ID` 绑定所属配置有效范围内的节点/私有组/`DIRECT`/`REJECT` | **配置详情 → 配置组成 → 更改配置组成卡**（单行绑定） |
| `Target` / `Artifact` / `DeliveryState` | **配置私有** | 属于单一配置；纯节点 `uri_base64` 目标不依赖分流/DNS 策略 | **配置详情 → 交付与诊断** |
| `ActivityLog` / `WorkspaceSettings` / `Kernel` | **工作区系统** | 系统级运行态记录、偏好设置与按需内核管理 | **系统 → 日志 / 设置** |

---

## 4. 持久化与迁移边界

1. **Schema 版本边界**：
   - 0040 将 SQLite `schemaVersion` 从 `3` 升级至 `4`（`applicationID` 保持 `0x524C4F4D`）。
   - 打开 `version < 3`（如旧 v1/v2）、`version > 4` 或 `applicationID` 不匹配的数据库时，仍严格返回 `ErrUnsupportedWorkspace` 并保持原文件字节级不动。
2. **v3 → v4 原子转换边界**：
   - 首次打开 `schemaVersion == 3` 的现有工作区时，先在持有 `workspace.lock` 下创建一致的预迁移备份，再在单事务内将每个配置内嵌的 `RuleSets`、`Routing`（含 `LocalPolicy` 的订阅/本地层）与 `DNS`（若已启用或存在订阅/本地定义）抽取为工作区级 `RuleSet`、`RoutingPolicy` 与 `DnsPolicy`，回填配置的引用与 `categoryBindings` / `resolverOutboundBindings`，最后提升 `PRAGMA user_version = 4` 并执行解密回读校验。
   - 转换任一步失败时整体回滚，原 v3 库与预迁移备份保持原样。
3. **无前端伪造约束**：
   - 在阶段 E（策略领域与持久化）落地前，禁止在正式源码中通过配置名称聚合或临时 ID 拼装模拟跨配置共享策略。
