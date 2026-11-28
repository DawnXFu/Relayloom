# G3-05 · 目标接口契约 v0.1（候选，非正式 bindings）
2026-11-28 · 基于 0024、PRD/MVP v2.2、G2-01～06、G3-03/04。服务方法名称及 DTO 为 G4 候选，待 T01 绑定生成及 C-01～07 验证。现行 contracts/openapi.yaml 与正式源码不变。
## 1. 契约原则
只注册具名 Wails services；Go 方法接受具体 struct，返回具体结果及可编码错误。业务失败用统一 Result<T> 结构 {ok,data?,error?}；error={code,message,fieldIssues[],diagnosticIds[],retryable,currentRevision?}，不暴露栈/秘密。非预期 bridge failure 由前端显示一般错误并重新读取，不重复提交不确定操作。任何参数均由 Go 校验；不开放原生路径读写、通用 HTTP/命令、SQL 或任意反射接口。远程内容禁止使用原生桥；外链只用宿主受限导航确认。
跨边界 ID 为 UUID string，revision/epoch/seq 用十进制 string（避免 JS 整数精度），日期 UTC ISO8601，枚举固定字符串，optional 明确 null 与缺失，列表 {items,nextCursor?,snapshotSeq}；page size 候选默认 50、最大 200，按 stable key+ID；查询参数有界。所有持久编辑传 expectedRevision，事务冲突返回 REVISION_CONFLICT；创建/复制/导入等非幂等请求带 requestId，按工作区+方法+请求摘要去重，重复不同摘要拒绝。更新只允许定义字段，不能写派生状态。破坏性操作两步 Impact→Confirm，确认令牌绑定当前 revision 与影响摘要，过期或变化重新预览。
## 2. 类型化 DTO（公共结构）
ObjectRef={kind,id}；EntitySummary={id,name,revision,owner?,availability,diagnosticCounts}；对象详情返回定义、脱敏快照及实际状态，不含明文密码/token/完整订阅 URL。
SourceDraft={name}; EntryDraft={kind:url|file|base64|uri,requestProfile?,refreshInterval?,inputHandle?}; 入口类型与字段按 C-01，secret mutation 用 keep|replace|clear，不能把 redacted 值回写。输入文件经原生 picker 选取并返回一次性 handle，文本输入限制大小；不接收任意路径。RawRecordView={id,index,parseState,redactedText,diagnosticIds,linkedDefinitionIds}; ConnectionView={id,protocol,present,capabilities,redactedParams,lastDetection}; GroupDraft={name,ownerConfigId?,mode,members:[ObjectRef],selectedMember?,testOptions?}。
RuleNodeDraft={name,sourceKind,matchKind,atoms?,remote?,license?}; RuleSetDraft={name,owner?,members:[ObjectRef]}; RoutingDraft={name,classifications:[{id?,name,ruleSetRefs[],isFinal}]}；DnsDraft={name,resolvers[],matches[],defaultResolverId?,outboundRequirements[]}；具体解析器字段及匹配类型待 C-02/04。
ConfigDraft={name,scope:[ObjectRef],routingPolicyId?,dnsPolicyId?,routingBindings[],dnsBindings[],connectionPreferences[]}; Binding={requirementId,outbound:ObjectRef}; TargetDraft={format:mihomo|singbox|uri_base64,options}; TargetView={id,format,definitionState,generationState,artifactState,accessState,desiredEpoch,appliedEpoch?,lastSuccess?,diagnosticIds,artifactDigest?}; ArtifactState=missing|current|stale；AccessState=disabled|enabled|unavailable；三个状态不互相覆盖。返回 URL 时仅用户明确请求且启用受限视图；前端不得记录含 token URL。
TaskView={id,kind,subjectId,state,progress?,startedAt?,finishedAt?,reason?,diagnosticIds}; 状态 queued|running|succeeded|failed|cancelled|interrupted，取消不改变有效数据；检测 TCP/UDP 各为 not_tested|pass|fail|indeterminate。Diagnostic={id,code,severity,subject,targetId?,fieldPath?,reason,impact,action?,time}。
## 3. Service 方法清单（输入→结果，所有修改返回 revision/changeSeq）
| 服务 | 方法 / 语义 | AC |
|---|---|---|
| Workspace | GetStatus, GetCapabilities, GetSettings, UpdateSettings, RequestQuit, Backup, RestorePreview, RestoreConfirm；备份/恢复仅安全原生选择与整体校验 | 12/13/24 |
| Source | List/Get/Create/Update/PreviewDelete/Delete；ListEntries/GetEntry/AddEntry/UpdateEntry/RemoveEntry；PickImportFile、PreviewImport、CommitImport；RefreshEntry/RefreshSource；ListRawRecords/GetRawRecord；ListNodes/GetNode/GetDefinition；Create/Update/DeleteManualDefinition；入口失败保护 | 01/02/11/16/18 |
| Resources | List/Get/Create/Update/PreviewDelete/DeleteGroup；同组方法适用 RuleNode/RuleSet；Copy/PreviewPublicize/Publicize；PreviewReferences；分类型 DTO，不开放通用任意实体写入 | 03/04/06/12/20/22 |
| Policies | List/Get/Create/Update/Copy/PreviewDelete/DeleteRouting；对应 DNS 方法；保存完整有序分类/解析器定义，新增 ID 由后端分配，唯一兜底不被移除 | 05/06/21/23 |
| Config | List/Get/Create/Update/Copy/PreviewDelete/Delete；GetEffectiveScope、GetBindingCandidates、PreviewImpact；AddTarget/UpdateTarget/PreviewRemoveTarget/RemoveTarget；GetTarget；非法/无效引用按 G2 检查 | 06/07/08/11/20/21/22/23 |
| Delivery | GetArtifactStatus、ExportArtifact(targetId,expectedDigest?)（原生另存为，确认导出真实凭据）；GetSubscriptionUrl（明确动作）；SetSubscriptionEnabled、ResetSubscriptionCredential；不提供手动发布 API | 07/09/10/13 |
| Tasks | List/Get/Cancel、StartDetection(scope,endpointIds,requestId)、RetryEligibleTask；检测定义/节点/来源/全部，刷新由 Source 触发；生成修复自动触发，失败重试仅调度现有最新定义 | 02/08/09/18/19 |
| Diagnostics | List/Get/GetImpact；过滤 object/target/severity，返回脱敏信息与稳定诊断 ID | 09/11/15/24 |
每个保存方法事务内校验种类、所属、有效引用、循环、版本；空草稿可保存，但禁止新增无效引用。读取 DTO 与编辑 DTO 不混用。全局错误码至少 INVALID_INPUT、INVALID_REFERENCE、OWNERSHIP_VIOLATION、CYCLE_DETECTED、REVISION_CONFLICT、CONFIRMATION_REQUIRED、STALE_CONFIRMATION、LIMIT_EXCEEDED、NOT_FOUND、UNSUPPORTED_CAPABILITY、ARTIFACT_MISSING、DELIVERY_UNAVAILABLE、WORKSPACE_LOCKED、UNKNOWN_SCHEMA、INTERNAL_ERROR；业务诊断另有 SOURCE_FETCH_FAILED、SOURCE_INVALID_RESPONSE、IDENTITY_CONFLICT、TARGET_INCOMPATIBLE、BINDING_MISSING、DNS_BOOTSTRAP_CYCLE、GENERATION_STALE、DETECTION_INDETERMINATE。
## 4. 事件与独立订阅契约
事件统一 {type,seq,subjectKind,subjectId?,revision?,taskId?,targetId?}；type=definition.changed|source.refresh.changed|target.generation.changed|delivery.changed|task.changed|diagnostics.changed|workspace.changed。只推失效通知不推秘密或完整定义；前端 TanStack Query 按 subject invalidate，丢失、重连或 seq 断层时重新查询，后端事件不是持久业务状态来源。
HTTP GET/HEAD /s/{opaque-token}；127.0.0.1 已保存端口；仅输出对应最近有效完整字节，正确 media-type、Content-Length、Cache-Control:no-store；无 token/停用/撤销/未知均统一 404；无有效产物候选 404；方法不支持 405。无管理接口、CORS、重定向或目录浏览；Host 校验、请求资源限制和实际客户端缓存行为待 C-05。文件与订阅同 artifact digest；下载已经开始无法撤回，撤销之后的新请求拒绝。
## 5. 通过标准与未决
G4 按已批准契约生成 Go DTO/TS 类型，CI 检查生成物一致、枚举覆盖、错误映射、允许方法及宿主访问限制。T01 在真实 WebView2 已验证 `9007199254740993` 字符串、绑定错误拒绝、事件及文件对话框的选择回传。统一 Result envelope、任务取消、文件 handle 一次性语义和远程内容访问负面用例仍待验。HTTP 独立样例验证了精确 Host、GET/HEAD、405 和稳定地址，但真实客户端缓存待验。[实测](G3-02-validation-results.md)
