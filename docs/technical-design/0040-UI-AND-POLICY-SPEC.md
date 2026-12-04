# Relayloom 0040 · UI 架构与工作区策略技术规格

日期：2026-12-03 · 适用决策：[0040](../decisions/0040-config-first-ui-and-workspace-policies.md) · 关联基线：[0038](../decisions/0038-mpl2-kernel-adapters-and-workbench-consolidation.md)、[0039](../decisions/0039-configuration-import-and-local-policy.md)、[配置后端规格](CONFIGURATION-BACKEND-SPEC.md)。

> [!IMPORTANT]
> 本文件是 Relayloom 0040 界面重建、Design System 分层、工作区策略领域模型及 SQLite `v3 → v4` 迁移的唯一权威技术规格。`build/prototype/0040-config-first/` 仅作为交互与视觉方向验证参考，不得直接作为生产代码合入。

---

## 1. UI 信息架构与导航模型

### 1.1 四组八入口左侧导航

左侧主导航固定保留（窄屏 `<= 960px` 自动折叠，禁止改为顶部主导航），分为 4 组 8 个一级入口：

| 导航分组（i18n Key） | `PageId` | 标题（中文 / 英文） | 主对象 | 模板（`ui/templates` 基底 → `features/*` 组合） |
|---|---|---|---|---|
| **工作台** (`nav.group.workbench`) | `configurations` | 配置 / Configurations | `Configuration` | `CollectionPage`（总览）→ `ObjectDetailPage`（`CompositionDetailPage` 组合） |
| **资源管理** (`nav.group.resources`) | `sources` | 来源与节点 / Sources & Nodes | `OwnedSource` / `OwnedNode` | `CollectionPage`（`ResourceDisclosurePage` 按所属配置分组组合） |
| | `groups` | 代理组 / Proxy Groups | `ProxyGroup` | `CollectionPage`（`ObjectCatalogPage` 按所属配置分组组合） |
| | `rulesets` | 规则集 / Rule Sets | `RuleSet`（工作区公共） | `CatalogPage` + `ObjectDetailPage`（`CatalogDetailPage` 组合） |
| **策略编排** (`nav.group.policies`) | `routing` | 分流策略 / Routing Policies | `RoutingPolicy`（工作区公共） | `CatalogPage` + `ObjectDetailPage`（`CatalogDetailPage` 组合） |
| | `dns` | DNS 策略 / DNS Policies | `DnsPolicy`（工作区公共） | `CatalogPage` + `ObjectDetailPage`（`CatalogDetailPage` 组合） |
| **系统** (`nav.group.system`) | `logs` | 日志 / Activity Logs | `ActivityLog` | `DenseListPage`（过滤条 + 双行紧凑列表） |
| | `settings` | 设置 / Settings | `WorkspaceSettings` | `SettingsPage`（居中单列设置区） |

> [!NOTE]
> `ui/templates` 仅包含 5 个领域无关的通用模板：`CollectionPage`、`CatalogPage`、`ObjectDetailPage`、`DenseListPage`、`SettingsPage`。上表中的 `CompositionDetailPage`、`ResourceDisclosurePage`、`ObjectCatalogPage`、`CatalogDetailPage` 均属于对应 `features/*` 域内基于这 5 个基础模板组合出的页面实现，不作为额外模板加入 `ui/templates`。

### 1.2 类型化导航状态与返回上下文

扩展现行 [`AppShell.tsx`](../../frontend/src/AppShell.tsx) 与 [`workbench.tsx`](../../frontend/src/shared/workbench.tsx)，采用强类型路由意图，不依赖浏览器历史字符串或散落事件：

```ts
export type PageId =
  | 'configurations'
  | 'sources'
  | 'groups'
  | 'rulesets'
  | 'routing'
  | 'dns'
  | 'logs'
  | 'settings';

export type NavigationReturnTarget = {
  page: PageId;
  objectId?: string;
  section?: string;
};

export type NavigationIntent = {
  page: PageId;
  objectId?: string;
  configScopeId?: string; // 用于 sources / groups 从配置跳入时预选所属配置筛选
  returnTo?: NavigationReturnTarget;
};
```

**导航与恢复约束**：

1. **一级导航清理**：点击左侧导航项切换一级页面时，清空不属于目标页的 `objectId` 与 `returnTo` 上下文。
2. **上下文返回**：
   - 从配置详情的 `ResourceLink`（如“查看策略” / “管理来源” / “管理代理组”）跳转时，必须写入 `returnTo: { page: 'configurations', objectId: configId }`；
   - 目标详情页的返回动作与面包屑共同读取 `returnTo`，显示“返回配置”或（从目录直接进入时）“返回策略目录” / “返回规则集目录”。
   - 从策略详情的 `PolicyUsageList` 点击某配置时，可携带 `returnTo: { page: 'routing' | 'dns', objectId: policyId }` 跳转到该配置详情。
3. **草稿守卫**：所有页面与对象切换必须经过全局 `WorkbenchProvider.guard()`，未保存草稿继续由 `useDraftGuard` 拦截（保存 / 放弃 / 停留）。
4. **重启/刷新恢复**：仅持久化序列化后的安全键值（`page`、`objectId`）；启动或刷新恢复时必须先向后端验证对象仍存在，对象已删除时自动回退至对应目录页并显示一次非阻断提示。
5. **滚动位置恢复**：仅在同一 `page` 与同一 `objectId` 下恢复滚动位置；切入新对象一律重置到顶部。

### 1.3 页面结构与 Config-First 布局规范

1. **配置总览（`configurations` 列表）**：
   - 顶栏仅保留标题、搜索框、新建/导入操作。
   - **禁止**底部目标交付汇总表、**禁止**“全部/订阅已启用/需要处理”分段筛选、**禁止**强设 Hero 主力卡。
   - 配置卡地位平等，摘要只包含：来源数、节点数、代理组数、分流策略名（及未绑定/缺失状态）、DNS 策略名（及原生默认/缺失状态）、各目标健康短状态（如 `✓ Mihomo`、`! sing-box · 警告`、`• Mihomo · 待生成`、`× URI · 失败`，完整诊断收入 Tooltip）。
   - 卡片操作统一语法：主按钮 **`管理`**，次按钮 **`刷新生成`** / **`生成`**，低频操作为带悬浮提示的图标按钮（**`复制`**、**`删除`**）。

2. **配置详情（`configurations` + `objectId`）**：
   - 彻底移除 0038 的 4/5-Tab 编辑页签。页内采用两个平级 `SectionGroup`：
     1. **`配置组成`（Composition）**：
        - 上方为二列桌面网格（窄屏单列）的 4 张地位平等只读摘要卡：**来源与节点**、**代理组**、**分流策略**、**DNS 策略**。
        - **等高硬约束**：桌面端当“来源与节点”和“代理组”两张摘要卡同时展开时，CSS Grid 行轨道必须保持**等高**（`align-items: stretch`），内容较少的一侧拉伸卡片容器底部留白，不得改变内部行对齐。
        - **独立跳转按钮**：分流策略卡与 DNS 策略卡的“查看策略”入口使用独立设计的 `ResourceLink` 组件，固定对齐于卡片**右下角**；摘要卡本身不提供就地编辑策略规则/解析器的表单。
        - **集中绑定卡**：在 `配置组成` 组底部放置单一 **`更改配置组成`** 编辑卡。每项设置（分流策略选择、分类出口绑定、DNS 策略选择、解析器出口绑定、代理范围调整）严格占**单行**：左侧为标签与当前状态，中间为选择器，右侧为保存/应用动作；桌面端（`>= 1024px`）不得换行。
     2. **`交付与诊断`（Delivery & Diagnostics）**：
        - 每个 `Target` 渲染一条横向 `DeliveryTargetCard`（格式、`StatusPill`、`AddressChip`（脱敏/复制/显示全文）、启用订阅开关、导出/重置/删除操作）。
        - 与该目标关联的 `DiagnosticRow` 紧随目标行展示，提供原因、影响范围、最后成功时间及带 `returnTo` 上下文的修复跳转按钮。

3. **资源管理与策略页**：
   - **来源与节点（`sources`）**：`ResourceDisclosurePage`，按所属配置分组/筛选（支持从配置详情 `configScopeId` 定位），来源折叠卡展开节点网格，节点卡保持 **协议 / 加密与传输 / 其他参数** 严格三分离；保留就地测速与停止检测（`C3-2`）及缺失引导（`C2-1`）。不伪造跨配置来源身份。
   - **代理组（`groups`）**：`ObjectCatalogPage`，按所属配置分组/筛选配置私有组，展示组模式、成员数、循环/缺失/空组诊断及所属配置入口。不伪造跨配置公共组。
   - **规则集（`rulesets`）**：`CatalogDetailPage`，工作区公共单层规则集目录（支持搜索、新建、批量删除、合并新建、`.rlpack.json` 导入/导出、引用影响预览）+ 全页编辑器。
   - **分流策略（`routing`）**：`CatalogDetailPage`：
     - 目录页：名称、模式（`follow` / `overlay` / `replace`）、引用配置数、有效匹配规则数、末尾兜底描述；支持搜索、新建、复制、删除（带 `PolicyUsage` 影响确认）。
     - 详情页：三大区块——`策略设置`、`规则生效顺序`、`引用配置`（`PolicyUsageList`）。
     - `规则生效顺序`：按真实执行顺序展示，清晰标注本地层与上游“订阅”（只读）层；本地叠加模式必须以明确数据标记与页面文案展示“本地规则优先于订阅规则”的执行顺序；唯一末尾兜底固定最后，不可删除、不可移出末尾、禁止第二个兜底。
   - **DNS 策略（`dns`）**：`CatalogDetailPage`：
     - 目录页：名称、模式（`follow` / `local`）、引用配置数、默认解析器、解析器数、域名匹配数；支持搜索、新建、复制、删除（带 `PolicyUsage` 影响确认）。
     - 详情页：五大区块——`策略设置`、`默认解析器`、`解析器`、`域名匹配`、`引用配置`。
     - `follow` 模式只读展示上游定义，切换为 `local` 必须经用户显式动作确认，禁止静默将上游定义拷贝为本地可写副本。

---

## 2. Design System 规范与前端分层架构

### 2.1 目录分层与依赖约束

在 `frontend/src/` 下建立严格单向依赖分层，下层不得反向引入上层或 Wails `bindings/`：

```text
frontend/src/
  ui/
    foundation/         # 语义 Token (tokens.css) 与 Ant Design 主题映射 (theme.ts)，零业务依赖
    primitives/         # Button, IconButton, Field, Search, Switch, Status, Badge, Notice, Empty, Loading, Focus
    patterns/           # PageTitle, PageToolbar, SectionGroup, ObjectCard, ObjectRow, InsetRegion,
                        # Disclosure, ActionBar, ResourceLink, UsageList, AddressChip, ConfirmImpact, Metadata
    templates/          # 仅 5 个领域无关基础模板：CollectionPage, CatalogPage, ObjectDetailPage, DenseListPage, SettingsPage
  features/
    <domain>/
      presentation/     # 纯函数 ViewModel 转换与领域展示组件 (如 ConfigurationCard, CompositionSummaryCard,
                        # CompositionEditRow, DeliveryTargetCard, DiagnosticRow, RuleOrderList, ResolverList, MatchOrderList)
      *.ts / *.tsx      # TanStack Query、useDraftGuard 用例与页面组合 (CompositionDetailPage, ResourceDisclosurePage,
                        # ObjectCatalogPage, CatalogDetailPage 均基于上述 5 个 ui/templates 在各自 feature 中组合)
  shared/               # i18n, api, WorkbenchProvider, useDraftGuard (拆分后的运行时基础设施)
  bindings/             # Wails v3 生成 DTO 与服务代理，仅由 features/*/api 或 data adapter 读取
```

**复用与提升原则**：
- 优先组合、明确 slot、纯函数转换与共享语义 Token；禁止建立带大量 `kind` 分支的万能 `ObjectCard` 或将 `RoutingPolicy` / `DnsPolicy` 塞入同一个超级条件分支组件（二者共享 `CatalogPage` / `ObjectDetailPage` 外壳与草稿生命周期，具体编辑器分别封装）。
- UI 展示模型（`ConfigurationSummary`, `CompositionGroup`, `PolicyEntity`, `PolicyUsage`, `RoutingPolicyView`, `DnsPolicyView`, `PolicyDraft<T>`, `DeliveryTargetView`, `DiagnosticView`）定义在 `features/*/presentation` 或 `model.ts`，可复用 `ui/*` 组件禁止直接引用 Wails DTO 或 Query Key。

### 2.2 语义 Token 与视觉硬约束

`ui/foundation/tokens.css` 与 `ui/foundation/theme.ts` 共享同一语义来源，组件内**禁止硬编码十六进制色值**：

| 语义分组 | 必须定义的 Token |
|---|---|
| **表面层级 (`SurfaceLevel`)** | `surface.canvas`, `surface.sidebar`, `surface.region`, `surface.card`, `surface.inset`, `surface.selected` |
| **边框与文本** | `border.decorative`, `border.control`, `text.primary`, `text.secondary`, `text.muted` |
| **品牌与状态** | `brand.primary`, `brand.hover`, `brand.active`, `status.success`, `status.warning`, `status.error`, `focus.ring` |
| **尺度与动效** | 间距 `4 / 8 / 12 / 16 / 24 / 32` px；圆角 `4 / 6 / 8` px；控件高度 `28 / 32 / 36` px；过渡 `100–160ms` 并响应 `prefers-reduced-motion` |

**视觉红线（强制验收约束）**：
1. 禁止渐变背景；
2. 禁止 Hero 主卡；
3. 禁止常驻右侧检视栏；
4. 禁止全站使用同一种“左上大标题 + 白色方框”模板；
5. 禁止为装饰目的堆叠 `<Tag>` 胶囊，状态色仅用于健康状态与来源身份；
6. 禁止三层及以上“框中框”，阴影仅用于浮层（Popover / Modal / Drawer）；
7. 图标本轮采用尺寸与描边统一的临时语义注册表（`16px` / `20px` 清晰对齐），所有纯图标按钮必须具备 `aria-label` 与 Tooltip；自研图标资产另立专题；
8. 全量用户可见文案必须进入 [`locales/parts/`](../../locales/parts/) 并在 `node locales/merge.mjs --check` 通过双语键集合与占位符校验。

### 2.3 现行共享模块拆分边界

| 现行模块 | 0040 拆分去向 | 禁止事项 |
|---|---|---|
| [`shared/CardList.tsx`](../../frontend/src/shared/CardList.tsx) | 纯卡片表面/动作迁入 `ui/patterns/ObjectCard.tsx` 与 `ObjectRow.tsx`；`ProbeResultBadge`、`ProbeSpinner` 留在 `features/sources/` 检测展示域 | 禁止保留长期双轨导出；阶段 B/D 内完成全部调用点迁移 |
| [`shared/workbench.tsx`](../../frontend/src/shared/workbench.tsx) | 保留 `WorkbenchProvider` 与 `useDraftGuard`；通用表单/排序/空态迁入 `ui/primitives` 与 `ui/patterns`；资源选择器归业务 Pattern | 禁止将业务逻辑带入 `ui/` |
| [`style.css`](../../frontend/src/style.css) | 按 `tokens.css`、Shell、Pattern 样式与各 `feature` 样式拆分并统一类名前缀 | 拆分期间不得引入无规格依据的大规模视觉改写 |

---

## 3. 工作区策略领域模型与 SQLite v3 → v4 迁移规格

### 3.1 Go 领域对象定义（`internal/domain/resources/`）

基于现行 [`configuration.go`](../../internal/domain/resources/configuration.go)、[`local_policy.go`](../../internal/domain/resources/local_policy.go)、[`routing.go`](../../internal/domain/resources/routing.go)、[`dns.go`](../../internal/domain/resources/dns.go) 演进：

```go
type PolicyOrigin struct {
    SourceConfigID string `json:"sourceConfigId,omitempty"` // 关联的订阅导入配置 ID（可选）
    OriginID       string `json:"originId,omitempty"`
    UpstreamKey    string `json:"upstreamKey,omitempty"`
    UpdatedAt      string `json:"updatedAt,omitempty"`
}

// RoutingPolicy 为工作区级独立分流策略，不直接持有配置私有 GroupID / NodeID。
type RoutingPolicy struct {
    ID                string        `json:"id"`
    Name              string        `json:"name"`
    Revision          string        `json:"revision"`
    Mode              string        `json:"mode"` // "follow" | "overlay" | "replace"
    LocalRules        []RoutingRule `json:"localRules"`        // 用户可编辑层；overlay 模式下不含 Final，replace 模式下末尾含唯一 Final
    SubscriptionRules []RoutingRule `json:"subscriptionRules"` // 上游订阅只读层（由订阅导入/刷新维护）
    Origin            *PolicyOrigin `json:"origin,omitempty"`
    UpdatedAt         string        `json:"updatedAt"`
}

// RoutingRule 保留稳定分类身份 ID 与引用公共 RuleSetIDs；
// 共享策略中 Outbound 仅存逻辑提示（可选），实际出口由 Configuration.CategoryBindings 决定。
type RoutingRule struct {
    ID           string   `json:"id"`           // 稳定分类身份 (CategoryID)
    Name         string   `json:"name"`
    RuleSetIDs   []string `json:"ruleSetIds"`   // 引用工作区公共 RuleSet.ID
    OutboundHint string   `json:"outboundHint,omitempty"` // 仅作导入/展示参考，不替代绑定校验
    Final        bool     `json:"isFinal"`
}

// DnsPolicy 为工作区级独立 DNS 策略，不直接持有配置私有出口绑定。
type DnsPolicy struct {
    ID              string        `json:"id"`
    Name            string        `json:"name"`
    Revision        string        `json:"revision"`
    Mode            string        `json:"mode"` // "follow" | "local"
    LocalDNS        DNSDefinition `json:"localDns"`
    SubscriptionDNS DNSDefinition `json:"subscriptionDns"`
    Origin          *PolicyOrigin `json:"origin,omitempty"`
    UpdatedAt       string        `json:"updatedAt"`
}

type DNSDefinition struct {
    Enabled           bool          `json:"enabled"`
    Resolvers         []DNSResolver `json:"resolvers"`
    Matches           []DNSMatch    `json:"matches"` // RuleSetID 引用工作区公共 RuleSet.ID
    DefaultResolverID string        `json:"defaultResolverId"`
}

// DNSResolver 在策略层仅定义逻辑出口需求（如需要绑定或内置默认），具体出口由配置绑定。
type DNSResolver struct {
    ID          string `json:"id"`
    Name        string `json:"name"`
    Protocol    string `json:"protocol"`
    Address     string `json:"address"`
    BootstrapID string `json:"bootstrapId,omitempty"`
    OutboundReq string `json:"outboundReq,omitempty"` // "required" | "builtin:DIRECT" 等逻辑需求说明
}
```

对应 `Configuration` 结构调整：

```go
type Configuration struct {
    ID                       string                 `json:"id"`
    Name                     string                 `json:"name"`
    Revision                 string                 `json:"revision"`
    Scope                    []Ref                  `json:"scope"`                    // 仅 source / node (配置私有)
    Groups                   []Group                `json:"groups"`                   // 配置私有代理组
    RoutingPolicyRef         string                 `json:"routingPolicyRef,omitempty"`
    CategoryBindings         map[string]Ref         `json:"categoryBindings"`         // CategoryID -> 配置有效范围 Ref (node/group/builtin)
    DnsPolicyRef             string                 `json:"dnsPolicyRef,omitempty"`
    ResolverOutboundBindings map[string]Ref         `json:"resolverOutboundBindings"` // ResolverID -> 配置有效范围 Ref
    ConnectionPreferences    []ConnectionPreference `json:"connectionPreferences"`
    Targets                  []Target               `json:"targets"`
    Snapshot                 *ConfigurationSnapshot `json:"-"`                        // 仅含 Origin, Sources, Bindings, Edges（不再内嵌策略定义）
}
```

### 3.2 `follow` / `overlay` / `replace` 与跨配置共享策略语义

针对技术风险点“共享策略与上游来源更新语义”，确立如下硬规则：

1. **规则层合并投影与模式切换（`RoutingPolicy.EffectiveRules()`）**：
   - `Mode == "follow"`：仅返回 `SubscriptionRules`（全部只读，末尾含唯一 `Final`）。若 `Origin == nil || len(SubscriptionRules) == 0`，校验失败并诊断 `POLICY_UPSTREAM_EMPTY`。
   - `Mode == "overlay"`：同样校验 `Origin != nil && len(SubscriptionRules) > 0`（缺失时诊断 `POLICY_UPSTREAM_EMPTY`）；生效顺序返回 **`LocalRules`（有条件，无 `Final`） + `SubscriptionRules`（有条件 + 末尾唯一 `Final`）**。页面与接口明确标注“本地优先于订阅”，不可插入第二个 `Final`，禁止把本地规则移至 `Final` 之后。
   - `Mode == "replace"`（新建纯本地策略的默认模式）：返回 `LocalRules`（末尾必须含唯一 `Final`）。`SubscriptionRules` 若存在则保留在对象内供随时切回 `follow` / `overlay`，不参与生效编译。
   - **`replace <-> overlay` 模式切换的 `Final` 处理**：
     - `replace -> overlay`：忽略/剥离 `LocalRules` 中的本地 `Final` 兜底行（可随本地层保留休眠或经确认移除），`EffectiveRules()` 仅保留 `SubscriptionRules` 末尾的唯一 `Final`；
     - `overlay -> replace`：若 `LocalRules` 尚无 `Final` 规则，不得隐式补 `DIRECT`，必须要求用户在本地层显式补齐唯一 `Final` 兜底规则（或显式复制当前订阅兜底规则作为起点）后方可保存有效策略。
   - **层间 ID 唯一性约束**：同一 `RoutingPolicy` 内 `LocalRules` 与 `SubscriptionRules` 的 `Rule.ID`（`CategoryID`）集合必须严格互不相交；同一 `DnsPolicy` 内 `LocalDNS.Resolvers` 与 `SubscriptionDNS.Resolvers` 的 `Resolver.ID` 集合必须严格互不相交。保存校验发现跨层重复 ID 一律拒绝并返回 `DUPLICATE_POLICY_ITEM_ID`。
2. **DNS 生效投影（`DnsPolicy.EffectiveDNS()`）**：
   - `Mode == "follow"`：返回只读的 `SubscriptionDNS`（若 `Origin == nil` 或无有效解析器，诊断 `POLICY_UPSTREAM_EMPTY`）。前端禁止就地修改解析器/匹配；只有用户显式触发切换为 `local`（选择保留空白或显式复制当前上游层作为本地草稿起点），才允许编辑 `LocalDNS`。
   - `Mode == "local"`：返回 `LocalDNS`，要求 `Enabled == true` 且 `DefaultResolverID` 有效；继续沿用 `ParseDNSResolverAddress` 与 `DNS_BOOTSTRAP_REQUIRED` / `DNS_BOOTSTRAP_CYCLE` 校验。
   - 若 `Configuration.DnsPolicyRef == ""`（未绑定 DNS 策略）：沿用 `DNS-01` / `DNS-06`，采用经验证的目标原生默认行为。
3. **跨配置复用与上游刷新传播**：
   - 多个 `Configuration` 可绑定同一 `RoutingPolicy.ID` 或 `DnsPolicy.ID`；`Configuration` 各自独立维护 `CategoryBindings` 与 `ResolverOutboundBindings`。
   - **配置刷新范围（`RefreshConfiguration(configID)`）**：仅当目标策略满足 `policy.Origin != nil && policy.Origin.SourceConfigID == configID` **且** 该配置当前仍引用该策略（`config.RoutingPolicyRef == routingPolicy.ID` 或 `config.DnsPolicyRef == dnsPolicy.ID`）时，刷新器才更新该策略的 `SubscriptionRules` / `SubscriptionDNS`（通过 `UpstreamBinding` 维持稳定 `CategoryID` / `ResolverID`）；未关联或已切换引用的其他策略不受影响。更新绝不覆写 `LocalRules` / `LocalDNS`，也不改变任何配置的出口绑定键值；提交后向所有引用该 `policyId` 的配置触发增量依赖校验与受影响目标再生成。
   - **`rule-providers` 调和规则**：刷新配置内声明的 `rule-providers` 时，通过 `ConfigurationSnapshot.Bindings`（`Kind == "rule_set"`）关联到工作区公共 `RuleSet`：仅当该 `RuleSet` 仍处于上游托管（`Managed == true`）、未被用户删除抑制（`Suppressed == false`）且未同时被其他配置/非本来源策略共享修改时，更新其远程定义；若已被用户接管（`Managed == false`）、抑制（`Suppressed == true`）或处于多配置共享使用状态，则跳过静默覆写并记录提示性诊断/活动日志，避免意外改写其他配置。
   - 若上游刷新新增了分类或解析器，未绑定的项在依赖它的配置上产生 `MISSING_CATEGORY_BINDING` / `MISSING_RESOLVER_BINDING` 诊断并阻断完整目标编译，**绝不静默绑定 `DIRECT` 或猜测代理组**；纯节点目标（`uri_base64`）继续独立生成。
4. **策略复制与配置复制边界**：
   - **复制策略（`CopyRoutingPolicy` / `CopyDnsPolicy`）**：分配新策略 ID，保留新策略与源策略的 `CategoryID`/`ResolverID` 映射关系表（供从某配置内触发“复制并切换”时自动保留原绑定），**共享公共 `RuleSet.ID` 引用而不克隆 `RuleSet`**；清除 `Origin` 并切换为本地独立策略（`replace` / `local`）。
   - **复制配置（`CopyConfiguration`）**：为 `Configuration`、私有 `OwnedSource`、`OwnedNode`、`ProxyGroup`、`MemberEdge`、`Target`、`ConnectionPreference` 分配全新 ID 并重接 `CategoryBindings` / `ResolverOutboundBindings` 中的私有出口；**保留 `RoutingPolicyRef` 与 `DnsPolicyRef` 共享引用**，不克隆工作区策略或公共规则集。

### 3.3 SQLite Schema v3 → v4 持久化与迁移规格

#### 3.3.1 Schema 变更（`internal/infrastructure/sqlite/`）

- `schemaVersion` 常量从 `3` 升级为 `4`；`applicationID` 保持 `0x524C4F4D`。
- 在现有 `workspace_meta`、`object_identity`、`configuration`、`configuration_reference` 基础上，新增 3 张密封载荷表（与 `configuration` 一样由工作区 AEAD 密钥加密 `PayloadIdentity` 封装）：
  1. `rule_set (id TEXT PRIMARY KEY REFERENCES object_identity(id), payload BLOB NOT NULL) STRICT`
  2. `routing_policy (id TEXT PRIMARY KEY REFERENCES object_identity(id), payload BLOB NOT NULL) STRICT`
  3. `dns_policy (id TEXT PRIMARY KEY REFERENCES object_identity(id), payload BLOB NOT NULL) STRICT`
- `configuration_reference (config_id, ref_id)` 索引配置对私有来源/节点以及工作区级 `routing_policy`、`dns_policy` 的引用关系。**注意**：`saveConfigurationReferences` 必须移除现行 `if config.Snapshot != nil { return nil }` 的早退逻辑，确保导入完整配置（`Snapshot != nil`）同样写入 `routingPolicyRef` 与 `dnsPolicyRef`（以及私有/绑定引用）到 `configuration_reference`，并结合 `configuration` 与 `configuration_reference` 精确计算 `PolicyUsage`（`bindingState`: `ok` | `missing_binding` | `missing_policy` | `incompatible`）。
- **删除与外键墓碑约束**：由于 `configuration_reference.ref_id` 具有 `REFERENCES object_identity(id)` 外键约束，删除工作区级 `RoutingPolicy`、`DnsPolicy` 或 `RuleSet` 时必须沿用 `object_identity.tombstone = 1` 模式：从 `routing_policy` / `dns_policy` / `rule_set` 载荷表删除密封记录，同时保留 `object_identity` 行并置 `tombstone = 1`（按既有机制可选保留脱敏 `name_redacted`）。这样可以保证在保留下游配置缺失引用以生成诊断时，SQLite 外键约束依然严格成立。

#### 3.3.2 版本拒绝与 v3 → v4 原子迁移规则

1. **版本边界（`ErrUnsupportedWorkspace`）**：
   - `checkVersion` 读取只读数据库连接检查 `PRAGMA application_id` 与 `PRAGMA user_version`：
   - 若 `application_id != 0x524C4F4D` 或 `user_version < 3` 或 `user_version > 4`，必须立即返回 `ErrUnsupportedWorkspace`，**严禁写入或更改数据库字节**（保持 `TestUnsupportedWorkspacePreservesDatabase` 契约）。
2. **v3 → v4 原子转换步骤**（在 `openLockedWorkspace` 持有 `workspace.lock` 且解密 AEAD 密钥成功后执行）：
   - **步骤 1（预迁移一致备份）**：通过 SQLite Backup API 或受锁复制创建一致的 `workspace.v3.bak-<timestamp>.sqlite`（包含 WAL 检查点），确保随时可无损回退。
   - **步骤 2（单事务抽取与回填）**：直接使用 `inTransaction(ctx, db, ...)`（`Workspace` 尚未构造完成，不得调用 `changeTransaction`）：
     - 无条件初始化 `rule_set`、`routing_policy`、`dns_policy`、`configuration`、`configuration_reference` 表（`CREATE TABLE IF NOT EXISTS ... STRICT`）；
     - 显式执行 `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='configuration')`：若表不存在或配置表为空（空 v3 工作区），跳过配置抽取，直接递增 `change_seq` 并将 `PRAGMA user_version = 4`；
     - 若存在配置记录，逐条遍历并解密 v3 `sealedConfiguration`：
       - **RuleSet 唯一性校验与抽取**：将配置内嵌的 `RuleSets[]` 写入 `object_identity(kind='rule_set')` 与 `rule_set` 表；插入前校验 `RuleSet.ID` 在所有 v3 配置及已插入工作区 `object_identity` 中是否唯一，若发生跨配置 ID 碰撞则分配新 UUID 并同步改写该配置相关规则/匹配中的 `RuleSetID`，绝不静默合并不同对象；
       - **分流策略抽取（区分手工配置与订阅导入配置）**：
         - 若 `config.Snapshot == nil`（手工创建的 v3 配置）且存在 `config.Routing.Rules`：生成 `RoutingPolicy`（`Mode = "replace"`，将 `config.Routing.Rules` 写入 `LocalRules`、`Origin = nil`），将每条规则的 `Outbound` 写入 `Configuration.CategoryBindings[rule.ID]`；
         - 若 `config.Snapshot != nil`（导入配置）且存在 `config.Routing.Rules` 或 `Snapshot.Policy.SubscriptionRouting` / `Snapshot.Policy.LocalRouting`：生成 `RoutingPolicy`（保留原 `RoutingMode` 及 `LocalRules` / `SubscriptionRules`，带 `PolicyOrigin{SourceConfigID: config.ID, OriginID: Snapshot.Origin.ID}`），**同时从 `LocalRouting.Rules` 与 `SubscriptionRouting.Rules`（以及回退 `config.Routing.Rules`）双层提取 `Outbound` 写入 `Configuration.CategoryBindings[rule.ID]`**；
         - 以上两种情况均将策略写入 `object_identity(kind='routing_policy')` 与 `routing_policy` 表并回填 `Configuration.RoutingPolicyRef`；
       - **DNS 策略抽取（区分手工配置与订阅导入配置）**：
         - 若 `config.Snapshot == nil` 且 `config.DNS.Enabled || len(config.DNS.Resolvers) > 0`：生成 `DnsPolicy`（`Mode = "local"`，写入 `LocalDNS`），将解析器 `Outbound` 写入 `Configuration.ResolverOutboundBindings[resolver.ID]`；
         - 若 `config.Snapshot != nil` 且 `config.DNS.Enabled || Snapshot.Policy.SubscriptionDNS.Enabled || Snapshot.Policy.LocalDNS.Enabled || len(Snapshot.Policy.SubscriptionDNS.Resolvers) > 0 || len(Snapshot.Policy.LocalDNS.Resolvers) > 0`：生成 `DnsPolicy`（保留原 `DNSMode` 及双层定义），**同时从 `LocalDNS.Resolvers` 与 `SubscriptionDNS.Resolvers`（以及回退 `config.DNS.Resolvers`）双层提取 `Outbound` 写入 `Configuration.ResolverOutboundBindings[resolver.ID]`**；
         - 写入 `object_identity(kind='dns_policy')` 与 `dns_policy` 表并回填 `Configuration.DnsPolicyRef`；未启用且无定义的配置置 `DnsPolicyRef = ""`；
       - 清理 `ConfigurationSnapshot` 中已外置的策略/规则集冗余字段，重密封保存 `configuration`，并按新 `saveConfigurationReferences` 规则重建 `configuration_reference`；
     - 更新 `PRAGMA user_version = 4` 并递增 `change_seq`。
   - **步骤 3（回读校验与失败回滚）**：事务提交前验证 `PRAGMA foreign_key_check`、完整性及所有配置/策略/规则集可重新解封；任意错误导致 `inTransaction` 自动 `Rollback`，清理未完成临时状态并返回错误，v3 原库与备份均保持完好。

### 3.4 Wails 桌面服务契约、事件传播与删除影响

#### 3.4.1 服务接口

在保持 `WorkspaceService`、`TasksService`、`SourceService`、`ConfigService` 清晰边界的基础上，新增 `PolicyService`（并在 `cmd/relayloom/main.go` 注册），集中承载工作区级 `RoutingPolicy`、`DnsPolicy` 与 `RuleSet` 用例：

| 服务 | 方法 | 核心输入 / 输出 | 并发与确认规则 |
|---|---|---|---|
| `PolicyService` | `ListRoutingPolicies` / `GetRoutingPolicy` | `RoutingPolicySummary[]` / `RoutingPolicy` | 读工作区快照 |
| | `CreateRoutingPolicy` / `UpdateRoutingPolicy` | `RoutingPolicyDraft` + `expectedRevision` | 乐观锁 `change_seq` / `REVISION_CONFLICT`；触发引用配置增量生成 |
| | `CopyRoutingPolicy` | `id`, `name` → 新 `RoutingPolicy` + `idMap` | 共享 `RuleSet` 引用不克隆；清除 `Origin` |
| | `GetRoutingPolicyDeleteImpact` / `DeleteRoutingPolicy` | `id`, `expectedRevision` → `PolicyDeleteImpact` (token) → 确认删除 | 一次性确认令牌（5 分钟 + `change_seq` 绑定） |
| | `ListDnsPolicies` / `GetDnsPolicy` / `CreateDnsPolicy` / `UpdateDnsPolicy` / `CopyDnsPolicy` | 同上对称定义 | 编辑 `follow` 模式须先显式切换为 `local` |
| | `GetDnsPolicyDeleteImpact` / `DeleteDnsPolicy` | 同上对称定义 | 确认令牌保护 |
| | `GetPolicyUsage` | `kind`, `id` → `PolicyUsage[]` | 返回 `configId`, `configName`, `bindingState`, `targetSummary` |
| | `ListRuleSets` / `GetRuleSet` / `CreateRuleSet` / `UpdateRuleSet` / `CopyRuleSet` / `GetRuleSetDeleteImpact` / `DeleteRuleSet` / `ImportRulePack` / `ExportRulePack` | 公共规则集 CRUD 与 `.rlpack.json` 导入导出 | 沿用 0037 单层规则集与批删确认规则；删除展示受影响策略与配置 |
| `ConfigService` | `ApplyConfigurationChange` | 扩展操作 `Kind`：`set-routing-policy` / `clear-routing-policy` / `set-category-bindings` / `set-dns-policy` / `clear-dns-policy` / `set-resolver-bindings` | 受配置级写锁 `CONFIGURATION_UPDATING` 保护；校验绑定目标必须在 `Scope` 内 |

#### 3.4.2 事件传播与缺失引用诊断

1. **统一事件**：策略或规则集保存/复制/删除发射 `definition.changed`（`SubjectKind`: `'routing_policy'` | `'dns_policy'` | `'rule_set'`），配置绑定或策略引用调整发射 `definition.changed`（`SubjectKind`: `'configuration'`），随后按实际依赖调度生成并发射 `target.generation.changed`、`diagnostics.changed`、`activity.logged`。
2. **TanStack Query 失效**：`AppShell.tsx` 订阅 `definition.changed` 时保持既有 `'sources'` 与 `'detection'` 失效项，同步失效 `['sources', 'detection', 'routingPolicies', 'dnsPolicies', 'ruleSets', 'configurations', 'artifact', 'diagnostics']`。
3. **删除影响与缺失引用**：
   - `DeleteRoutingPolicy` / `DeleteDnsPolicy` / `DeleteRuleSet` 确认后删除对应载荷表行并将 `object_identity.tombstone` 置为 `1`（保留 `object_identity` 行以满足外键约束），**不自动清空配置上的 `routingPolicyRef` / `dnsPolicyRef` 或策略规则内的 `RuleSetIDs`**。
   - 下游配置保留该缺失引用并立即产出 `Diagnostic`（`MISSING_ROUTING_POLICY` / `MISSING_DNS_POLICY` / `MISSING_RULESET_REFERENCE`），阻断依赖它的 `mihomo` / `singbox` 目标生成并保留最近有效产物（`GEN-08` / `GEN-09`）；`uri_base64` 目标不受影响。
   - 用户在配置详情的“更改配置组成”卡更换策略或解除绑定后，诊断自动清除并恢复目标编译。

---

## 4. 需求追溯矩阵与验收清单

### 4.1 需求 ID → `AC-0040-01..08` → 实施阶段追溯

| 验收 ID | 验收标准（可测通过条件） | 关联需求 ID | 实施阶段 |
|---|---|---|---|
| **AC-0040-01** | Design System 语义 Token、Ant Design 主题映射、`ui/foundation`/`primitives`/`patterns`/`templates` 目录及组件用法页落地；零梯度、零组件内硬编码色值、焦点环一致、双语词典 `locales/merge.mjs --check` 通过。 | WS-05, G2 视觉约束 | `0040-B` |
| **AC-0040-02** | 4 组 8 入口左侧导航、`PageId`/`NavigationIntent`/`returnTo` 上下文跳转、配置总览平等卡片网格（无 Hero、无底部交付表、无分段筛选）及配置详情双组结构（`配置组成` + `交付与诊断`、等高摘要卡、单行不换行绑定卡、右下 `ResourceLink`）全部实现；`1440/1024/640/390` 无横向溢出。 | CFG-01/02/05/06, WS-05, C2-2 | `0040-C` |
| **AC-0040-03** | `sources`（按配置分组，三分离节点卡、就地测速/停止）、`groups`（按配置分组配置私有组）、`rulesets`（工作区公共单层目录与编辑器、`.rlpack.json` 导入导出）、`logs` 与 `settings` 按对应页面模板重建且无既有行为回归；每页具备空态/加载/错误/长文本验证。 | SRC-01～09, COL-01/02, RS-01～06, DET-01～04, WS-04/06 | `0040-D` |
| **AC-0040-04** | 工作区级 `RoutingPolicy`、`DnsPolicy`、`RuleSet` Go 领域模型、服务接口与 SQLite `v3 → v4` 原子迁移完成；预迁移备份、事务失败完整回滚、重启恢复及 `ErrUnsupportedWorkspace`（拒绝 `<3` 与 `>4` 并原样保留字节）测试全部通过。 | LIFE-01～06, WS-01/02, POL-01～10, DNS-01～06 | `0040-E` |
| **AC-0040-05** | `routing` 一级目录与策略详情页完成：搜索、新建、复制（共享公共规则集不克隆）、重命名/重排不改身份、删除影响预览（显示引用配置与目标影响）与缺失引用诊断、`overlay` 本地优先顺序明示、唯一末尾兜底不可删/移/重复、`returnTo` 返回原配置。 | POL-01～10, LIFE-02/04/06, CFG-02/05 | `0040-F` |
| **AC-0040-06** | `dns` 一级目录与策略详情页完成：搜索、新建、复制、删除影响预览、默认解析器/解析器/域名匹配编辑、`follow` 模式只读保护（显式切换 `local` 方可编辑）、引导循环检查、`returnTo` 返回原配置；多配置复用同一 DNS 策略并独立绑定出口。 | DNS-01～06, LIFE-02/04/06, CFG-02 | `0040-G` |
| **AC-0040-07** | 上游配置刷新更新共享策略订阅层并向所有引用配置传播依赖检查；缺失分类/解析器绑定或删除策略产生明确诊断并阻断受影响完整目标（不回退 `DIRECT`），同时 `uri_base64` 目标继续独立生成；复制配置保留共享策略引用并正确重接私有出口绑定。 | CFG-04/05/07/08, GEN-02/04/08/09, AC-0039-05/06 | `0040-E/F/G` |
| **AC-0040-08** | 全量自动化回归（`node locales/merge.mjs --check`、`npm --prefix frontend test`、`npm --prefix frontend run build`、`go vet ./...`、`go test -tags production ./...`、Wails 绑定零 diff）通过；授权后重打包及 G5 走查台账更新就绪。 | M-AC-01～24 | `0040-H` |

### 4.2 组件与页面验收检查清单

- **视觉与布局**：
  - [ ] 无渐变、无 Hero 配置卡、无常驻右侧检视栏、无全站统一大白框。
  - [ ] 5 级表面层级（`canvas` / `region` / `card` / `row` / `meta`）仅靠留白、明度与分隔线区分，阴影仅用于浮层。
  - [ ] 配置详情两个平级组；来源与代理组摘要卡在桌面端同时展开时等高；`更改配置组成` 单行不换行；`ResourceLink` 固定卡片右下角。
  - [ ] 节点卡协议、加密/传输、额外参数三分离；长中文、英文、IPv6、DoH URL、长节点名在 `1440/1024/640/390` 无横向溢出。
- **交互与导航**：
  - [ ] 左侧 4 组 8 入口正常折叠与键盘聚焦；从配置跳转资源/策略页带 `returnTo`，可准确返回原配置。
  - [ ] 未保存草稿经 `WorkbenchProvider.guard()` 拦截；已删除对象刷新恢复时安全退回目录并给出单次提示。
  - [ ] 分流唯一末尾兜底不可移动、删除或重复；DNS `follow` 模式不可直接编辑。
- **组件与数据一致性**：
  - [ ] `ui/*` 零 Wails 依赖、零硬编码色值；`CardList.tsx` 与 `workbench.tsx` 拆分无双轨遗留。
  - [ ] 无前端按名聚合伪造策略身份；改名/重排保持策略 ID 不变；删除确认显示配置名与目标影响并保留缺失引用诊断。
