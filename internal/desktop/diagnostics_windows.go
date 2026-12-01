package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"

	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/kernel"
)

type DiagnosticQuery struct {
	SubjectID string `json:"subjectId,omitempty"`
	TargetID  string `json:"targetId,omitempty"`
	Severity  string `json:"severity,omitempty"`
}

type DiagnosticImpact struct {
	ConfigurationIDs []string `json:"configurationIds"`
	TargetIDs        []string `json:"targetIds"`
}

type DiagnosticsService struct {
	workspace *WorkspaceService
	configs   *ConfigService
}

func NewDiagnosticsService(host *WorkspaceService, configs *ConfigService) *DiagnosticsService {
	return &DiagnosticsService{workspace: host, configs: configs}
}

func (s *DiagnosticsService) List(ctx context.Context, query DiagnosticQuery) Result[[]Diagnostic] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	rows, err := s.read(ctx, query)
	if err != nil {
		return problem[[]Diagnostic]("DIAGNOSTICS_READ_FAILED", "无法读取诊断。")
	}
	return success(rows)
}

func (s *DiagnosticsService) GetImpact(ctx context.Context, request GroupRequest) Result[DiagnosticImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	rows, err := s.read(ctx, DiagnosticQuery{})
	index := slices.IndexFunc(rows, func(d Diagnostic) bool { return d.ID == request.ID })
	if err != nil || index < 0 {
		return problem[DiagnosticImpact]("NOT_FOUND", "找不到诊断。")
	}
	diagnostic := rows[index]
	w := s.workspace.workspace
	configs, err := w.Configurations(ctx)
	if err != nil {
		return problem[DiagnosticImpact]("DIAGNOSTICS_READ_FAILED", "无法读取受影响的配置。")
	}
	affected := make(map[string]bool)
	if diagnostic.TargetID == "" && diagnostic.Subject != "workspace" {
		graph, err := w.DependencyGraph(ctx)
		if err != nil {
			return problem[DiagnosticImpact]("DIAGNOSTICS_READ_FAILED", "无法读取受影响的配置。")
		}
		for _, ref := range graph.Dependents(diagnostic.Subject) {
			affected[ref.ID] = true
		}
	}
	out := DiagnosticImpact{ConfigurationIDs: []string{}, TargetIDs: []string{}}
	for _, cfg := range configs {
		if diagnostic.TargetID != "" {
			if slices.ContainsFunc(cfg.Targets, func(t resources.Target) bool { return t.ID == diagnostic.TargetID }) {
				out.ConfigurationIDs = append(out.ConfigurationIDs, cfg.ID)
				out.TargetIDs = append(out.TargetIDs, diagnostic.TargetID)
			}
			continue
		}
		if diagnostic.Subject == "workspace" || diagnostic.Subject == cfg.ID || affected[cfg.ID] {
			out.ConfigurationIDs = append(out.ConfigurationIDs, cfg.ID)
			for _, target := range cfg.Targets {
				out.TargetIDs = append(out.TargetIDs, target.ID)
			}
		}
	}
	return success(out)
}

func (s *DiagnosticsService) read(ctx context.Context, filter DiagnosticQuery) ([]Diagnostic, error) {
	w := s.workspace.workspace
	rows := []Diagnostic{}
	seen := make(map[string]bool)
	add := func(code, severity, subject, target, field, at string) {
		if code == "" || filter.SubjectID != "" && filter.SubjectID != subject ||
			filter.TargetID != "" && filter.TargetID != target || filter.Severity != "" && filter.Severity != severity || len(rows) >= 2000 {
			return
		}
		bytes := sha256.Sum256([]byte(strings.Join([]string{code, subject, target, field}, "\x00")))
		id := hex.EncodeToString(bytes[:])
		if seen[id] {
			return
		}
		seen[id] = true
		reason, impact, action := diagnosticMessage(code)
		rows = append(rows, Diagnostic{ID: id, Code: code, Severity: severity, Subject: subject, TargetID: target, FieldPath: field, Reason: reason, Impact: impact, Action: action, Time: at})
	}
	if s.configs != nil && s.configs.subscriptionActive {
		if status := s.configs.deliveryStatus(); status.Diagnostic != nil {
			add(status.Diagnostic.Code, "error", "workspace", "", "subscriptionPort", "")
		}
	}
	configs, err := w.Configurations(ctx)
	if err != nil {
		return nil, err
	}
	groups, err := w.GroupGraph(ctx)
	if err != nil {
		return nil, err
	}
	rules, err := w.RuleGraph(ctx)
	if err != nil {
		return nil, err
	}
	dependencies, err := w.DependencyGraph(ctx)
	if err != nil {
		return nil, err
	}
	missingIDs := make(map[string]bool)
	for _, edge := range dependencies.References {
		if dependencies.Identities[edge.Target].Missing {
			missingIDs[edge.Target] = true
		}
	}
	missing := make([]string, 0, len(missingIDs))
	for id := range missingIDs {
		missing = append(missing, id)
	}
	for _, dependent := range dependencies.Dependents(missing...) {
		if dependent.Kind == "rule_set" || dependent.Kind == "configuration" {
			add("MISSING_REFERENCE", "error", dependent.ID, "", "references", "")
		}
	}
	for _, cfg := range configs {
		scope := groups.ConfigurationScope(cfg)
		if scope.Limited {
			add(resources.ExpansionLimit, "error", cfg.ID, "", "scope", "")
		}
		for _, missing := range scope.Missing {
			add("MISSING_REFERENCE", "error", cfg.ID, "", "scope/"+missing.ID, "")
		}
		for _, target := range cfg.Targets {
			state, err := w.GenerationState(ctx, target.ID)
			clear(state.Artifact)
			if err != nil {
				return nil, err
			}
			for _, issue := range state.Diagnostics {
				add(issue.Code, "error", issue.SubjectID, target.ID, issue.Field, state.LastAttempt)
			}
			if len(state.Diagnostics) > 0 && state.Digest != "" {
				add("GENERATION_STALE", "warning", cfg.ID, target.ID, "artifact", state.LastAttempt)
			}
		}
	}
	keys := make([]string, 0, len(groups.Groups))
	for id := range groups.Groups {
		keys = append(keys, id)
	}
	slices.Sort(keys)
	for _, id := range keys {
		item := groups.Groups[id]
		if len(item.Members) == 0 {
			add("EMPTY_GROUP", "warning", id, "", "members", "")
		}
		scope := groups.Expand(item.Members)
		if scope.Limited {
			add(resources.ExpansionLimit, "error", id, "", "members", "")
		}
		for _, missing := range scope.Missing {
			add("MISSING_REFERENCE", "error", id, "", "members/"+missing.ID, "")
		}
	}
	policies, err := w.RoutingPolicies(ctx)
	if err != nil {
		return nil, err
	}
	for _, policy := range policies {
		for _, row := range policy.Classifications {
			for _, id := range row.RuleSetIDs {
				scope := rules.Expand(id)
				if scope.Limited {
					add(resources.ExpansionLimit, "error", policy.ID, "", "classifications/"+row.ID, "")
				} else if len(scope.Missing) > 0 {
					add("MISSING_REFERENCE", "error", policy.ID, "", "classifications/"+row.ID, "")
				}
			}
		}
	}
	dns, err := w.DNSPolicies(ctx)
	if err != nil {
		return nil, err
	}
	for _, policy := range dns {
		for _, match := range policy.Matches {
			expanded := rules.Expand(match.RuleSetID)
			if expanded.Limited {
				add(resources.ExpansionLimit, "error", policy.ID, "", "dnsMatches", "")
			} else if len(expanded.Missing) > 0 {
				add("MISSING_REFERENCE", "error", policy.ID, "", "dnsMatches", "")
			} else if !expanded.DNSApplicable {
				add("INVALID_RULE_SCOPE", "error", policy.ID, "", "dnsMatches", "")
			}
		}
	}
	entries, err := w.SourceEntries(ctx, "", false)
	if err != nil {
		return nil, err
	}
	reader := &SourceService{workspace: s.workspace}
	for _, entry := range entries {
		input, err := reader.savedEntry(ctx, entry.ID)
		if err != nil {
			return nil, err
		}
		add(input.Refresh.Code, "warning", entry.SourceID, "", "entries/"+entry.ID, input.Refresh.LastAttempt)
		for _, record := range input.Input.Records {
			if record.Code != "" && string(record.State) != "non_node" {
				add(record.Code, "warning", entry.SourceID, "", "entries/"+entry.ID, "")
			}
		}
	}
	if err := w.EnsureDetection(ctx); err != nil {
		return nil, err
	}
	tasks, err := w.ListDetectionTasks(ctx, "", 256)
	if err != nil {
		return nil, err
	}
	// Only the newest finished task per subject matters. A later success or
	// cancellation retires older failures, which otherwise leave stale red
	// dots in the diagnostics view forever.
	latestTask := make(map[string]bool)
	for _, task := range tasks {
		if task.State == "queued" || task.State == "running" || latestTask[task.SubjectID] {
			continue
		}
		latestTask[task.SubjectID] = true
		if task.State != "failed" && task.State != "interrupted" {
			continue
		}
		add(task.Reason, "warning", task.SubjectID, "", "tasks/"+task.ID, task.FinishedAt)
		for _, code := range task.Diagnostics {
			add(code, "warning", task.SubjectID, "", "tasks/"+task.ID, task.FinishedAt)
		}
	}
	return rows, nil
}

// diagnosticMessage returns a human reason, its impact and what to do next for
// every code the diagnostics view can emit.
func diagnosticMessage(code string) (string, string, string) {
	switch code {
	case kernel.BusyCode:
		return kernel.BusyMessage, "此次检测已跳过。", "稍后重试检测即可。"
	case "KERNEL_NOT_CONFIGURED":
		return "内置检测组件缺失或已损坏。", "无法执行连通性检测。", "请重新解压或安装 Relayloom。"
	case "KERNEL_UNAPPROVED":
		return "内置检测组件校验未通过。", "当前组件无法启用。", "请重新解压或安装 Relayloom，勿替换内置组件。"
	case "KERNEL_VALIDATION_FAILED":
		return "内置检测组件自检未通过。", "依赖该组件的检测不可用。", "请重新解压或安装 Relayloom。"
	case "SUBSCRIPTION_PORT_CONFLICT":
		return "本机订阅端口已被占用。", "当前订阅不可访问。", "在设置中更换订阅端口或释放占用该端口的程序。"
	case "DELIVERY_UNAVAILABLE":
		return "本机订阅服务未能启动。", "客户端无法拉取当前配置。", "检查订阅端口与内核状态后重新启用订阅。"
	case "GENERATION_FAILED":
		return "最近一次生成失败。", "目标仍使用上一次成功产物。", "查看同目标的生成诊断并修正后重试生成。"
	case "GENERATION_STALE":
		return "最近一次生成未通过。", "交付继续使用上次有效产物。", "修正生成诊断后重新生成。"
	case "ARTIFACT_MISSING":
		return "目标产物尚未生成。", "该目标暂时无法交付。", "运行一次生成。"
	case "ARTIFACT_LIMIT":
		return "生成产物超过 64 MiB。", "此产物无法更新。", "缩减规则或节点范围后重新生成。"
	case "MISSING_REFERENCE":
		return "有引用指向已缺失的资源。", "依赖此资源的目标可能无法生成。", "移除失效引用或重新选择现有资源。"
	case "BINDING_MISSING":
		return "需要为此策略项选择有效出口。", "当前目标无法生成。", "在分流策略中为该项绑定出口。"
	case "EMPTY_GROUP":
		return "代理组没有任何成员。", "引用该组的目标无法生成。", "为代理组添加节点、来源或子组。"
	case "EMPTY_NODE_SCOPE":
		return "节点范围为空。", "目标没有可用的节点。", "为来源或代理组补充节点后重新生成。"
	case "EMPTY_RULE_SCOPE":
		return "规则范围为空。", "相关策略项不会命中任何流量。", "补充规则成员或移除空规则集引用。"
	case "EMPTY_SOURCE":
		return "来源没有可用节点。", "引用该来源的目标缺少出口。", "刷新来源或检查订阅内容。"
	case "INVALID_RULE_SCOPE":
		return "规则范围无法用于此策略。", "该策略项不会生效。", "改用适用于该策略的域名或 IP 规则集。"
	case "INVALID_REFERENCE":
		return "引用关系无效。", "依赖该引用目标可能无法生成。", "重新选择被引用的资源。"
	case "CYCLE_DETECTED":
		return "资源之间形成循环引用。", "涉及的目标无法完成展开。", "移除循环中的一条引用。"
	case "IDENTITY_CONFLICT":
		return "同一资源出现冲突的身份定义。", "相关引用可能指向错误对象。", "检查重复或冲突的来源与节点定义。"
	case "AMBIGUOUS_FIXED_MEMBER":
		return "固定成员存在歧义。", "目标无法确定应使用哪个节点。", "在策略中明确选择单个节点。"
	case "TARGET_GROUP_CYCLE":
		return "目标中的代理组互相嵌套成环。", "该目标无法生成。", "拆分或移除循环嵌套。"
	case "TARGET_GROUP_MEMBER_INCOMPATIBLE":
		return "代理组成员类型不被目标支持。", "该目标无法生成。", "改用目标支持的成员类型。"
	case "TARGET_GROUP_MODE_INCOMPATIBLE":
		return "代理组模式不被目标支持。", "该目标无法生成。", "改用目标支持的组模式。"
	case "TARGET_OUTBOUND_ID_CONFLICT":
		return "目标出口名称发生冲突。", "生成的配置可能无法加载。", "重命名冲突的节点或代理组。"
	case "TARGET_INCOMPATIBLE":
		return "资源与目标格式不兼容。", "该目标无法生成。", "调整资源或切换目标格式。"
	case "TARGET_RULE_INCOMPATIBLE":
		return "规则与目标格式不兼容。", "该目标无法生成。", "调整规则类型或改用兼容规则集。"
	case "TARGET_DNS_INCOMPATIBLE":
		return "DNS 策略与目标不兼容。", "该目标无法生成。", "调整 DNS 策略或更换目标格式。"
	case "TARGET_DNS_BOOTSTRAP_INCOMPATIBLE":
		return "DNS 引导服务器与目标不兼容。", "该目标无法生成。", "为 DNS 策略设置目标支持的引导服务器。"
	case "REMOTE_RULE_INCOMPATIBLE":
		return "远程规则格式不被目标支持。", "该目标无法生成。", "改用目标支持的远程规则格式。"
	case "REMOTE_RULE_BOOTSTRAP_CYCLE":
		return "远程规则下载依赖自身形成循环。", "规则无法下载。", "为远程规则指定独立的下载出口。"
	case "REMOTE_RULE_DOWNLOAD_OUTBOUND_REQUIRED":
		return "远程规则需要指定下载出口。", "规则无法下载。", "为远程规则选择下载出口。"
	case "DNS_MATCH_ORDER_INCOMPATIBLE":
		return "DNS 匹配顺序与目标能力冲突。", "该 DNS 策略无法按预期生效。", "调整匹配顺序或移除冲突项。"
	case "MANUAL_DEFINITION_INCOMPATIBLE":
		return "自建节点定义与当前目标不兼容。", "该节点无法用于此目标。", "修改节点参数或换用兼容目标。"
	case "ROUTING_POLICY_REQUIRED":
		return "目标缺少分流策略。", "该目标无法生成。", "为配置绑定分流策略。"
	case "FINAL_CLASSIFICATION_REQUIRED":
		return "分流策略缺少兜底分类。", "未匹配流量没有出口。", "为分流策略设置兜底分类。"
	case "INVALID_CLASSIFICATION":
		return "分流分类定义无效。", "相关策略无法生效。", "检查分类名称与规则集引用。"
	case "INVALID_BINDING":
		return "策略出口绑定无效。", "相关策略无法生效。", "重新选择有效的出口。"
	case "INVALID_CONNECTION_PREFERENCE":
		return "连接偏好设置无效。", "目标生成可能失败。", "检查连接偏好选项。"
	case "DEFAULT_DNS_RESOLVER_REQUIRED":
		return "缺少默认 DNS 解析器。", "DNS 策略无法生效。", "添加默认 DNS 解析器。"
	case "DNS_BOOTSTRAP_REQUIRED":
		return "DNS 解析器缺少引导服务器。", "域名解析可能失败。", "为解析器设置引导服务器。"
	case "DNS_BOOTSTRAP_CYCLE":
		return "DNS 引导服务器形成循环。", "域名解析可能失败。", "移除循环中的引导依赖。"
	case "INVALID_DNS_RESOLVER":
		return "DNS 解析器配置无效。", "DNS 策略无法生效。", "检查解析器地址与协议。"
	case "INVALID_DNS_ADDRESS":
		return "DNS 服务器地址无效。", "DNS 策略无法生效。", "填写有效的 DNS 地址。"
	case "INVALID_DNS_BOOTSTRAP":
		return "DNS 引导服务器配置无效。", "域名解析可能失败。", "检查引导服务器地址。"
	case "INVALID_DNS_REQUIREMENT":
		return "DNS 策略要求无效。", "DNS 策略无法生效。", "检查策略要求选项。"
	case "DNS_RULE_INAPPLICABLE":
		return "规则集不适用于 DNS 匹配。", "该 DNS 策略项不会生效。", "改用适用于 DNS 的规则集。"
	case "UNSUPPORTED_DNS_PROTOCOL":
		return "目标不支持该 DNS 协议。", "该 DNS 解析器无法下发。", "改用目标支持的 DNS 协议。"
	case "DETECTION_TIMEOUT":
		return "连通性检测超时。", "无法确认节点是否可用。", "稍后重试，或检查网络与检测端点。"
	case "DETECTION_INDETERMINATE":
		return "连通性检测结果不确定。", "节点状态暂时无法判断。", "稍后重试检测。"
	case "TCP_PROBE_REJECTED":
		return "TCP 探测被拒绝。", "该节点可能无法建立连接。", "检查节点地址、端口与服务端状态。"
	case "TCP_PROBE_INDETERMINATE":
		return "TCP 探测结果不确定。", "节点状态暂时无法判断。", "稍后重试检测。"
	case "UDP_PROBE_INDETERMINATE":
		return "UDP 探测结果不确定。", "节点的 UDP 能力暂时无法判断。", "稍后重试检测。"
	case "UDP_MISMATCH":
		return "节点声明支持 UDP，但探测不一致。", "UDP 流量可能失败。", "核对节点 UDP 配置或关闭 UDP 声明。"
	case "PROBE_ENDPOINT_INVALID":
		return "检测端点配置无效。", "无法执行连通性检测。", "在设置中修正检测端点。"
	case "PROBE_ENDPOINT_NOT_CONFIGURED":
		return "尚未配置检测端点。", "无法执行连通性检测。", "在设置中启用默认端点或添加自定义端点。"
	case "PROBE_START_FAILED":
		return "无法启动探测。", "本次检测未执行。", "稍后重试；若持续失败，请重新解压或安装 Relayloom。"
	case "PROBE_CONNECTION_INCOMPATIBLE":
		return "节点与探测方式不兼容。", "该节点无法完成检测。", "检查节点协议参数。"
	case "TASK_INTERRUPTED":
		return "任务被中断。", "任务结果不完整。", "重新执行该任务。"
	case "TASK_CANCELLED":
		return "任务已取消。", "任务没有结果。", "如仍需要，请重新执行。"
	case "SOURCE_NETWORK_FAILED":
		return "无法连接订阅地址。", "来源无法刷新。", "检查网络、代理与订阅地址。"
	case "SOURCE_HTTP_FAILED":
		return "订阅服务器返回错误状态。", "来源无法刷新。", "确认订阅链接仍然有效。"
	case "SOURCE_AUTH_FAILED":
		return "订阅认证失败。", "来源无法刷新。", "检查订阅链接中的凭据是否过期。"
	case "SOURCE_GONE":
		return "订阅地址已失效。", "来源无法刷新。", "向服务商确认或更换订阅链接。"
	case "SOURCE_BODY_INVALID":
		return "订阅返回内容无法识别。", "来源无法刷新。", "确认链接返回的是节点订阅而非网页。"
	case "SOURCE_ENCODING_UNSUPPORTED":
		return "订阅内容编码不受支持。", "来源无法刷新。", "联系服务商或改用其他订阅格式。"
	case "SOURCE_NOT_MODIFIED_WITHOUT_CACHE":
		return "服务器表示内容未变，但本地没有缓存。", "来源没有可用内容。", "重新刷新以获取完整内容。"
	case "SOURCE_REQUEST_CANCELLED":
		return "订阅请求已取消。", "本次刷新未完成。", "重新刷新。"
	case "SOURCE_BUSY":
		return "该来源正在刷新。", "本次请求被跳过。", "等待当前刷新结束后重试。"
	case "NON_SUBSCRIPTION_PAGE":
		return "链接返回的是网页，不是订阅内容。", "来源无法导入。", "使用订阅服务提供的节点订阅链接。"
	case "INVALID_JSON_SUBSCRIPTION":
		return "JSON 订阅格式不正确。", "来源无法导入。", "检查订阅内容或改用支持的格式。"
	case "INVALID_YAML_SUBSCRIPTION":
		return "YAML 订阅格式不正确。", "来源无法导入。", "检查缩进与字段后重试。"
	case "UNRECOGNIZED_JSON_RECORD":
		return "JSON 中存在无法识别的节点记录。", "该条记录被跳过。", "检查记录的协议与字段。"
	case "NO_COMPLETE_RECORDS":
		return "没有可用的完整节点记录。", "来源无法提供节点。", "检查订阅内容或节点参数。"
	case "EMPTY_INPUT":
		return "输入内容为空。", "没有可导入的数据。", "粘贴订阅或单条节点链接。"
	case "INPUT_LIMIT":
		return "输入内容超过大小限制。", "无法导入。", "拆分订阅或减少内容后重试。"
	case "RECORD_LIMIT":
		return "节点记录数超过限制。", "超出部分未被导入。", "拆分来源或减少节点数量。"
	case "INVALID_ENCODING":
		return "内容编码无效。", "无法解析。", "确认输入为 UTF-8 文本。"
	case "INVALID_URI":
		return "节点链接格式不正确。", "无法导入该节点。", "检查链接是否完整、协议是否正确。"
	case "INVALID_URI_QUERY":
		return "节点链接的查询参数无效。", "无法导入该节点。", "检查链接中的参数名与取值。"
	case "AMBIGUOUS_URI_QUERY":
		return "节点链接包含重复或冲突的参数。", "无法确定应采用的取值。", "删除重复参数后重试。"
	case "INVALID_ENDPOINT":
		return "节点地址或端口无效。", "无法导入该节点。", "检查服务器地址与端口。"
	case "INVALID_CONNECTION":
		return "节点连接参数无效。", "无法导入该节点。", "检查协议所需字段是否完整。"
	case "INVALID_RECORD_FIELDS":
		return "节点记录包含无效字段。", "该节点无法导入。", "检查字段类型与取值。"
	case "UNSUPPORTED_RECORD_FIELDS":
		return "节点记录包含暂不支持的字段。", "该节点无法完整导入。", "移除不支持的字段或改用兼容写法。"
	case "UNSUPPORTED_PROTOCOL":
		return "暂不支持该节点协议。", "该节点无法导入。", "使用受支持的协议。"
	case "UNSUPPORTED_TLS_OPTIONS":
		return "TLS 选项组合暂不支持。", "该节点无法导入。", "调整 TLS 相关参数。"
	case "INCOMPATIBLE_TLS_OPTIONS":
		return "TLS 选项之间互相冲突。", "该节点无法导入。", "移除冲突的 TLS 选项。"
	case "INVALID_TLS_OPTIONS":
		return "TLS 参数无效。", "该节点无法导入。", "检查 sni、alpn、insecure 等参数。"
	case "INVALID_REALITY_OPTIONS":
		return "Reality 参数无效。", "该节点无法导入。", "检查公钥、短 ID 与指纹。"
	case "INVALID_VLESS_UUID":
		return "VLESS UUID 格式无效。", "该节点无法导入。", "填写服务商提供的有效 UUID。"
	case "UNSUPPORTED_VLESS_FLOW":
		return "目标不支持该 VLESS flow。", "该节点无法用于此目标。", "移除 flow 或改用支持的取值。"
	case "UNSUPPORTED_VLESS_SECURITY":
		return "目标不支持该 VLESS 安全层。", "该节点无法用于此目标。", "改用支持的 security。"
	case "UNSUPPORTED_VLESS_TRANSPORT":
		return "目标不支持该 VLESS 传输方式。", "该节点无法用于此目标。", "改用支持的传输方式。"
	case "UNSUPPORTED_VLESS_OPTIONS":
		return "VLESS 选项暂不支持。", "该节点无法导入。", "移除不支持的选项。"
	case "UNSUPPORTED_TROJAN_OPTIONS":
		return "Trojan 选项暂不支持。", "该节点无法导入。", "移除不支持的选项。"
	case "UNSUPPORTED_SHADOWSOCKS_CIPHER":
		return "暂不支持该 Shadowsocks 加密方式。", "该节点无法导入。", "改用受支持的加密方式。"
	case "UNSUPPORTED_SHADOWSOCKS_OPTIONS":
		return "Shadowsocks 选项暂不支持。", "该节点无法导入。", "移除不支持的选项。"
	case "INVALID_SHADOWSOCKS_CREDENTIAL":
		return "Shadowsocks 凭据格式无效。", "该节点无法导入。", "检查密码与加密方式的组合。"
	case "UNSUPPORTED_HYSTERIA2_OBFS":
		return "暂不支持该 Hysteria2 混淆方式。", "该节点无法导入。", "移除混淆或改用支持的取值。"
	case "UNSUPPORTED_HYSTERIA2_OPTIONS":
		return "Hysteria2 选项暂不支持。", "该节点无法导入。", "移除不支持的选项。"
	case "UNSUPPORTED_XRAY_SERVER_COUNT":
		return "Xray 记录包含多个服务器。", "该节点无法导入。", "拆分为单服务器节点。"
	case "UNSUPPORTED_XRAY_USER_COUNT":
		return "Xray 记录包含多个用户。", "该节点无法导入。", "拆分为单用户节点。"
	case "INCOMPATIBLE_TRANSPORT_OPTIONS":
		return "传输选项之间互相冲突。", "该节点无法导入。", "移除冲突的传输参数。"
	case "INVALID_ANYTLS_OPTIONS":
		return "anytls 参数无效。", "该节点无法导入。", "检查 udp 与空闲会话设置。"
	case "UNSUPPORTED_ANYTLS_OPTIONS":
		return "anytls 链接包含暂不支持的参数。", "该节点无法导入。", "移除不支持的参数后重试。"
	case "INVALID_REQUEST_PROFILE":
		return "导入请求的设置无效。", "来源刷新可能失败。", "检查请求方式、请求头与超时设置。"
	case "NON_NODE_CONTENT":
		return "内容中没有节点信息。", "该记录被跳过。", "确认来源包含节点订阅内容。"
	case "NON_NODE_OUTBOUND":
		return "该出站不是可导入的节点。", "该记录被跳过。", "移除策略类出站记录。"
	case "UNSUPPORTED_CAPABILITY":
		return "目标不支持此能力。", "相关资源无法下发。", "调整资源或改用支持该能力的目标。"
	}
	return "此项检查需要处理。", "请查看关联的定义或任务。", "根据关联资源修正后重试。"
}
