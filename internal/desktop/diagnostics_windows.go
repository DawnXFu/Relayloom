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
		reason, impact := diagnosticMessage(code)
		rows = append(rows, Diagnostic{ID: id, Code: code, Severity: severity, Subject: subject, TargetID: target, FieldPath: field, Reason: reason, Impact: impact, Time: at})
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
	for _, task := range tasks {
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

func diagnosticMessage(code string) (string, string) {
	switch code {
	case kernel.BusyCode:
		return kernel.BusyMessage, "此次检测已跳过，可稍后重试。"
	case "KERNEL_NOT_CONFIGURED":
		return "尚未配置本机内核。", "无法执行内核校验或检测。"
	case "KERNEL_UNAPPROVED":
		return "摘要或版本不在批准列表内。", "当前内核无法启用。"
	case "SUBSCRIPTION_PORT_CONFLICT":
		return "本机订阅端口已被占用。", "当前订阅不可访问。"
	case "GENERATION_STALE":
		return "最近生成未通过。", "交付继续使用上次有效产物。"
	case "MISSING_REFERENCE":
		return "有引用指向已缺失的资源。", "依赖此资源的目标可能无法生成。"
	case "BINDING_MISSING":
		return "需要为此策略项选择有效出口。", "当前目标无法生成。"
	case resources.ExpansionLimit:
		return "代理或规则资源展开超过 100,000 边的预算。", "依赖此范围的目标无法更新。"
	case "ARTIFACT_LIMIT":
		return "生成产物超过 64 MiB。", "此产物无法更新。"
	}
	return "此项检查需要处理。", "请查看关联的定义或任务。"
}
