package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"

	"relayloom/internal/domain/resources"
	"relayloom/locales"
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
		return problemKey[[]Diagnostic]("DIAGNOSTICS_READ_FAILED", "err.diagnostics.diagnosticsReadFailed", nil)
	}
	return success(rows)
}

func (s *DiagnosticsService) GetImpact(ctx context.Context, request GroupRequest) Result[DiagnosticImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	rows, err := s.read(ctx, DiagnosticQuery{})
	index := slices.IndexFunc(rows, func(d Diagnostic) bool { return d.ID == request.ID })
	if err != nil || index < 0 {
		return problemKey[DiagnosticImpact]("NOT_FOUND", "err.diagnostics.notFound", nil)
	}
	diagnostic := rows[index]
	w := s.workspace.workspace
	configs, err := w.Configurations(ctx)
	if err != nil {
		return problemKey[DiagnosticImpact]("DIAGNOSTICS_READ_FAILED", "err.diagnostics.diagnosticsReadFailed2", nil)
	}
	affected := make(map[string]bool)
	if diagnostic.TargetID == "" && diagnostic.Subject != "workspace" {
		graph, err := w.DependencyGraph(ctx)
		if err != nil {
			return problemKey[DiagnosticImpact]("DIAGNOSTICS_READ_FAILED", "err.diagnostics.diagnosticsReadFailed3", nil)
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
				} else if scope.Missing {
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
			} else if expanded.Missing {
				add("MISSING_REFERENCE", "error", policy.ID, "", "dnsMatches", "")
			} else if !expanded.Set.DNSApplicable() {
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

// diagnosticMessage renders the shared dictionary entries for a code. The
// frontend resolves the same `diag.<CODE>.*` keys directly so a language
// switch re-renders the diagnostics view; the Go text stays populated for old
// clients and copied log lines. Unknown codes fall back to the generic entry.
func diagnosticMessage(code string) (string, string, string) {
	locale := locales.Active()
	read := func(field string) string {
		text, _ := locales.Lookup(locale, "diag."+code+"."+field)
		if text == "" {
			text, _ = locales.Lookup(locale, "diag.UNKNOWN."+field)
		}
		return text
	}
	return read("reason"), read("impact"), read("action")
}
