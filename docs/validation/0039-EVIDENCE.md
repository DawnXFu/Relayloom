# 0039 实施与验收证据

记录日期 2026-12-03。范围见[配置后端规格](../technical-design/CONFIGURATION-BACKEND-SPEC.md)与决策 [0039](../decisions/0039-configuration-import-and-local-policy.md)。

## AC-0039-01 · 完整配置导入、树定位与原子回滚

通过。桌面与适配器测试覆盖包含内联节点（`proxies`）、HTTP 节点提供者（`proxy-providers`）、代理组（`select` / `url-test`）、远程与内联规则提供者（`rule-providers`）、条件分流与末尾 `MATCH` 规则，以及 `dns`（`enable: true`、`nameserver`、`default-nameserver`、`proxy-server-nameserver`、`nameserver-policy`）的完整 Mihomo YAML 导入（URL 入口与本地文件句柄 `FileHandle` 入口均实测）。

- 关闭并重新以 `sqlite.OpenWorkspace` 打开工作区后完整配置私有快照与关系回读一致；`GetConfigurationTree` 支持空路径全量视图及按 `source`、`source -> node`、`group` 分层定位，非法及已抑制子路径返回 `OBJECT_OUT_OF_SCOPE`；`ListDiagnostics` 对配置私有对象不误报 `MISSING_REFERENCE`。
- 当必需提供者 HTTP 返回错误、YAML 解析出错、引用歧义或代理组存在循环时，`ImportConfiguration` 原子拒绝，SQLite `configuration` 与 `object_identity` 表零半成品残留；空节点列表的本地 YAML 提供者与 `ImportMihomo` 保持一致并支持后续刷新填充。
- 证据：[配置 0039 端到端测试](../../internal/desktop/configuration_0039_windows_test.go)（`Test0039AC01FullImportTreeAndAtomicRollback`、`TestLocalYamlEmptyProviderImportAndRestore`）· [Mihomo 解析测试](../../internal/adapters/sourceinput/mihomo_test.go)（`TestImportMihomoAssemblesFullGraph`、`TestImportMihomoRejectsUnrepresentableOrBrokenContents`）· [树定位与诊断测试](../../internal/desktop/configurations_windows_test.go)（`TestSnapshotDiagnosticsTreeScopingImpactAndConfirmToken`）

## AC-0039-02 · 独立创建、无去重、配置内人工导入与副本重接

通过。实测同 URL 连续两次 `ImportConfiguration` 生成相互独立的 `Configuration.ID` 及全套配置私有资源 ID（`Source`、`Node`、`DefinitionID`、`Group`、`RuleSet`、`Target` 均不复用）；同一次 YAML 或节点列表输入中内容完全相同的多条节点保留各自独立身份。

- `ImportNodeLinks`（纯文本及整体 Base64）与 `ImportRuleSet` 均先指定配置 ID 与期望修订号并挂载至目标配置，标记为人工管理（`Managed: false`）；与完整文档校验严格分离。
- `ConfigService.Copy` 对已导入的快照配置分配全新私有 ID 并在副本内部重接 `Origin`、`Sources`、`Nodes`、`DefinitionID`、`Bindings`、`Edges`、`Groups`（含 `Selected`）、`RuleSets`、`Routing`、`DNS`、`Targets` 与 `ConnectionPreferences`，删除副本不影响原配置。
- 证据：[配置 0039 端到端测试](../../internal/desktop/configuration_0039_windows_test.go)（`Test0039AC02IndependentImportAndCopyIsolation`）· [配置拷贝测试](../../internal/desktop/configurations_windows_test.go)（`TestConfigurationCopyAndTargetLifecycle`）· [Mihomo 解析测试](../../internal/adapters/sourceinput/mihomo_test.go)（`TestNodeLinkImportsAreSeparatedFromFullDocuments`）

## AC-0039-03 · 配置写锁隔离、工作区代次拦截与失败保底

通过。在阻塞 `httptest.NewServer` 模拟 `RefreshConfiguration` / `RefreshSource` 网络阶段期间：

- 同一配置从任意写入入口（`ApplyConfigurationChange`、`Update`、`PreviewImpact` + `ConfirmImpact`、`PreviewDelete` + `Delete`、`DeleteConfiguration`、`ImportNodeLinks`、`ImportRuleSet`、`CommitImportPack`、`SetSubscriptionEnabled`、`ResetSubscriptionCredential`、`RefreshConfiguration`、`RefreshSource`）均被拒绝并返回 `CONFIGURATION_UPDATING`，且未消耗既有的影响确认令牌；读接口（`GetConfigurationTree`、`List`）仍读取完整旧版本；工作区内另一配置可并发正常写入。
- 模拟上游返回 HTTP 500 时保留原修订与完整快照，原有确认令牌可继续提交。
- 刷新在途期间执行 `WorkspaceService.RestorePreview` + `RestoreConfirm` 递增工作区代次并取消刷新任务，晚到提交在 `finishConfigurationRefresh` 阶段按过期代次返回 `WORKSPACE_CHANGED`（或在传输阶段返回 `SOURCE_REQUEST_CANCELLED`），无法写入恢复后的工作区。
- 证据：[配置 0039 端到端测试](../../internal/desktop/configuration_0039_windows_test.go)（`Test0039AC03WriteLockEpochAndFailurePreservation`）

## AC-0039-04 · 节点身份匹配、抑制、粘滞失效与恢复管理

通过。领域单测与 `ConfigService` + SQLite 端到端测试覆盖以下全部路径：

- 同来源内优先按稳定 `UpstreamKey` 配对（连接参数变更时保留 `Node.ID` 并轮换 `DefinitionID`）；缺少 `UpstreamKey` 时仅在旧新候选双唯一时按加密指纹 `Fingerprint` 回退；出现歧义重复指纹时分配全新 `Node.ID` 并将原节点标为 `Missing`。
- 通过 `delete-resource` 删除的节点、代理组与规则集写入抑制记录，上游消失后再出现时仍保持跳过（已被人工接管的内联来源也不会从上游补充新增节点）；被手动接管的代理组在成员消失时保留成员边并记录 `InvalidatedAt`，编译目标排除该成员并输出 `MISSING_REFERENCE` 诊断，上游恢复同 `Node.ID` 后仍保持失效，仅在显式 `set-members` 附带 `Reselect` 后恢复编译纳入。
- `restore-management` 在上游缺失或存在歧义时返回 `UPSTREAM_OBJECT_NOT_FOUND` 且保持抑制，仅在上游唯一匹配时恢复（包括本地 YAML 文件导入配置中的 HTTP `proxy-provider` 恢复）。
- 证据：[配置 0039 端到端测试](../../internal/desktop/configuration_0039_windows_test.go)（`Test0039AC04IdentityMatchingSuppressionStickyInvalidationAndRestore`）· [刷新领域单测](../../internal/domain/resources/configuration_refresh_test.go)

## AC-0039-05 · 本地分流叠替、DNS 分层与缺口禁直连

通过。端到端测试通过 `ApplyConfigurationChange`、`RefreshConfiguration`、`generatePending` 与 `compileTarget` 验证 Mihomo YAML 与 sing-box JSON 实际编译产物：

- `routing-overlay` 叠加的人工条件规则在订阅刷新后仍排在订阅规则之前，全链仅保留末尾唯一 `MATCH` / `final` 兜底；`routing-replace` 全量采用人工策略及兜底并持续后台更新订阅原文（切回 `routing-follow` 可验证）；删除规则集留下的既有诊断引用不阻塞无关资源编辑。
- `dns-follow` 随上游更新解析器与匹配规则，`dns-local` 在上游变更后完整保留人工 DNS 配置。
- 人工规则或 DNS 解析器引用的必需出口失效时，编译阶段立即阻断并报告诊断，保留最近一次有效产物并标记 `stale`，禁止隐式换出口或改走 `DIRECT`。
- 证据：[配置 0039 端到端测试](../../internal/desktop/configuration_0039_windows_test.go)（`Test0039AC05LocalRoutingAndDNSIsolationAndNoDirectFallback`）· [刷新领域单测](../../internal/domain/resources/configuration_refresh_test.go)（`TestSubscriptionRefreshPreservesManualPolicyAndTargets`）

## AC-0039-06 · 更换来源与真实 Mihomo 选点

通过。测试经桌面配置命令从 HTTP 导入完整 Mihomo 配置和必需节点提供者，然后在同一配置中导入一个新的 HTTP 节点来源并显式替换原代理组的成员。测试比较了换源前后的组 ID、完整分流规则及启用后的本机订阅地址，三项一致；换源后通过同一地址取得新产物，Mihomo 与 URI 目标正常生成，sing-box 因 Mihomo 专用远程规则缺少兼容产物（单目标不兼容隔离）。

真实 Mihomo Meta v1.19.34 Windows amd64 加载了从本机订阅取回的产物。测试仅覆盖该进程的回环代理监听与控制端口。控制接口读到恰好两个新来源成员，分别选择后，两次独立 HTTP 请求经过两个独立的 AES-128-GCM Shadowsocks 回环节点并收到 `new-airport-a` 和 `new-airport-b`。使用合成机场样本和真实 Mihomo 进程，未访问公网或修改系统网络设置。

运行二进制的 SHA-256 为 `5a0231811a80b27477ebdee15684b41946d01afbd2114534e9a4b256125ca147`。2026-12-03 在全部后端修复完成后复跑（沙箱外允许回环监听），60/60 桌面测试全部通过，`Test0039MihomoLiveSelectorAfterSourceReplacement` 耗时 0.59 秒。[测试源码](../../internal/desktop/configuration_mihomo_live_windows_test.go)

```powershell
$env:RELAYLOOM_MIHOMO_TEST_EXE = (Resolve-Path -LiteralPath build/g5-kernels/mihomo-v1.19.34/mihomo-windows-amd64-compatible.exe).Path
go test -mod=readonly -tags production -c -o build/relayloom-0039-desktop.test.exe ./internal/desktop
& build/relayloom-0039-desktop.test.exe '-test.v' '-test.count=1'
```

## AC-0039-07 · 现有 demo 备份、转换与实际工作区启用

通过。

1. **原库一致性备份**：2026-12-03 00:14 在实际用户 demo 工作区（`%LOCALAPPDATA%\Relayloom-v2`）持独占 `workspace.lock` 句柄复制 `workspace.sqlite` 和 `workspace.sqlite-wal` 至 `build/evidence/demo-0039-original-20261203-001406-468`（仅限当前 Windows 用户与 `SYSTEM` 私有访问权限）。主文件 659,456 字节，原库与备份 SHA-256 均为 `9d2724dbfc894c220ed0290271cd882f3e1bcee2fc1e613f94315afd3d78aaed`；WAL 为 0 字节（SHA-256 `e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`）。原备份始终保留供回退。
2. **副本转换与校验**：使用最终版 `relayloom-demo-convert.exe convert` 从上述已校验备份转换至独立候选目录 `build/evidence/demo-0039-candidate-20261203-095054`（schema 1 → schema 3），生成配置草稿 `c9a9e754-abc4-46a2-b403-b4e10c8cab56`，候选库 SHA-256 为 `f06619a3a6790099629ab1332db63ed9a28baafef829a9f8c00eb2b3ae4f80c2`。转换工具在候选路径关闭并重新通过 `sqlite.OpenWorkspace` 打开，验证 `integrity_check`、`foreign_key_check`、密钥解封、设置与配置私有快照回读一致。机器报告保存于 `build/evidence/demo-0039-conversion-report.json`。

| 旧数据 | 数量 | 去向 |
| --- | ---: | --- |
| 来源、输入与关联 | 3 来源、3 输入、22 有效节点、22 连接定义 | 配置私有草稿，保留有效节点、来源输入快照和现有请求设置 |
| 代理组与成员 | 1 组、4 关系 | 配置私有草稿，保留成员关系与顺序 |
| 规则资源 | 18 | 配置私有草稿，逐项保留 |
| 独立分流策略 | 2 策略（`sds`、`全局代理 · 仅局域网直连`）、1 关联、4 墓碑 | 保留原始备份，待用户为旧策略指定出口绑定 |
| DNS 策略 | 0 | 原库无此类策略 |
| 工作区、交付及运行时设置 | 3 条 | 候选库，已核对重新打开后的值（`port=47891`、`refresh=1440`、`runtimeBytes=219`） |
| 探测记录 | 31 任务、24 结果 | 原始备份 |
| 历史墓碑标签 | 85 | 原始备份 |
| 已保存配置、目标、有效产物与订阅凭据 | 0 | 草稿没有自动生成或启用订阅 |

3. **实际工作区启用与回读核验**：执行 `relayloom-demo-convert.exe activate` 将已校验候选启用至 `%LOCALAPPDATA%\Relayloom-v2\workspace.sqlite`（118,784 字节）。启用后核对工作区主库 SHA-256 与候选一致（`f06619a3a6790099629ab1332db63ed9a28baafef829a9f8c00eb2b3ae4f80c2`），原始备份 SHA-256 保持 `9d2724dbfc894c220ed0290271cd882f3e1bcee2fc1e613f94315afd3d78aaed` 未变。只读检查确认 `application_id=1380732749`、`user_version=3`、`integrity_check=ok`；随后通过 `sqlite.OpenWorkspace` 实际打开 `%LOCALAPPDATA%\Relayloom-v2` 并回读验证 `config=c9a9e754-abc4-46a2-b403-b4e10c8cab56`、`sources=3`、`nodes=22`、`groups=1`、`rulesets=18`、`port=47891`、`refresh=1440`、`runtimeBytes=219`。
4. **失败保护与回退恢复验证**：`internal/infrastructure/sqlite` 自动化测试（11/11 通过）验证了转换构造、哈希不一致拒绝、非空 WAL 拒绝、失败时原库字节不变以及从原备份恢复后 `openLegacyDemo` 与原库 SHA-256 一致性校验。[转换源码](../../internal/infrastructure/sqlite/demo_conversion_windows.go) · [转换测试](../../internal/infrastructure/sqlite/demo_conversion_windows_test.go) · [启用源码](../../internal/infrastructure/sqlite/demo_activation_windows.go) · [启用与回退测试](../../internal/infrastructure/sqlite/demo_activation_windows_test.go)

## 全量自动化与打包回归（2026-12-03）

- `go vet -tags production ./...`：通过（0 警告）。
- `node locales/merge.mjs --check`：通过（15 个分片合并为 1,943 键，双语键与占位符完全一致）。
- `npm --prefix frontend test`：52/52 通过。
- `npm --prefix frontend run build`（`tsc --noEmit && vite build`）：通过。
- `go test -count=1 -tags production ./locales/... ./internal/domain/... ./internal/adapters/... ./internal/infrastructure/... ./cmd/...`：15 个包 166 项通过。
- `build/relayloom-0039-desktop.test.exe`（`./internal/desktop` 含 `AC-0039-01`～`06` 与真实 Mihomo 切换）：60/60 通过。
- `pwsh -NoProfile -File scripts/package-windows.ps1`：通过（Wails 绑定零 diff，生成 `build/candidate/relayloom-windows-x64/relayloom.exe`，`30,023,680 B`，SHA-256 `087d58f4dccca975d1ed7af829a5907ddcce12b4b83c4a96864635ddf87c7971`）。
