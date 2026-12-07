package desktop

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	detectionapp "relayloom/internal/application/detection"
	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/source"
	"relayloom/internal/infrastructure/sqlite"
	"relayloom/locales"
)

func detectionScopeLabel(scope DetectionScope) string {
	switch scope.Scope {
	case "all":
		return locales.T("activity.detection.allNodes", nil)
	case "source":
		return locales.T("activity.detection.scopeSource", nil)
	case "node":
		return locales.T("activity.detection.scopeNode", nil)
	case "definition":
		return locales.T("activity.detection.scopeConnection", nil)
	}
	return scope.Scope
}

// detectionActivityTitleKey names the dictionary entry for a scope; the key
// travels with the log entry so the row re-renders after a language switch.
func detectionActivityTitleKey(scope DetectionScope) string {
	switch scope.Scope {
	case "all":
		return "activity.detection.titleAll"
	case "source":
		return "activity.detection.titleSource"
	case "node":
		return "activity.detection.titleNode"
	case "definition":
		return "activity.detection.titleConnection"
	}
	return ""
}

func detectionActivityTitle(scope DetectionScope) string {
	if key := detectionActivityTitleKey(scope); key != "" {
		return locales.T(key, nil)
	}
	return scope.Scope
}

// detectionSubjectName resolves a human-readable target for the task row.
func detectionSubjectName(ctx context.Context, w *sqlite.Workspace, scope DetectionScope) string {
	switch scope.Scope {
	case "all":
		return locales.T("activity.detection.allNodes", nil)
	case "source":
		if item, err := w.ImportedSource(ctx, scope.SubjectID); err == nil && item.Name != "" {
			return item.Name
		}
		return locales.T("activity.detection.scopeSource", nil)
	case "node", "definition":
		catalog, err := w.WorkspaceCatalog(ctx)
		if err != nil {
			break
		}
		owner := scope.SubjectID
		if scope.Scope == "definition" {
			owner = catalog.Identities[scope.SubjectID].Owner
		}
		sourceID := catalog.Identities[owner].Owner
		if sourceID == "" {
			break
		}
		state := readSourceIdentity(ctx, w, sourceID)
		for _, node := range state.Nodes {
			if node.ID == owner && len(node.Names) > 0 {
				return node.Names[0]
			}
		}
	}
	return detectionScopeLabel(scope)
}

func readSourceIdentity(ctx context.Context, w *sqlite.Workspace, sourceID string) source.IdentityState {
	raw, err := w.ReadSourceGraph(ctx, sourceID)
	if err != nil || len(raw) == 0 {
		return source.IdentityState{}
	}
	defer clear(raw)
	var graph source.Reconciliation
	if json.Unmarshal(raw, &graph) != nil {
		return source.IdentityState{}
	}
	return graph.State
}

// detectionDefinitionNames maps definition IDs to their node's display name.
func detectionDefinitionNames(ctx context.Context, w *sqlite.Workspace, definitions []detection.Definition) map[string]string {
	names := make(map[string]string, len(definitions))
	states := make(map[string]source.IdentityState)
	for _, definition := range definitions {
		state, ok := states[definition.SourceID]
		if !ok {
			state = readSourceIdentity(ctx, w, definition.SourceID)
			states[definition.SourceID] = state
		}
		name := ""
		for _, node := range state.Nodes {
			if node.ID == definition.NodeID && len(node.Names) > 0 {
				name = node.Names[0]
				break
			}
		}
		if name == "" {
			name = definition.NodeID
		}
		names[definition.DefinitionID] = name
	}
	return names
}

// probeActivityValue maps a probe result onto a dictionary key plus the row
// status. The key travels with the log so the value re-renders on a language
// switch instead of freezing the text captured at record time.
func probeActivityValue(result detection.Result) (string, string) {
	if result.TCPState == detection.Pass {
		if result.LatencyMs > 0 {
			return "", "ok"
		}
		return "activity.probe.pass", "ok"
	}
	reason := result.Reason
	switch {
	case strings.Contains(reason, "TIMEOUT") || strings.Contains(reason, "DEADLINE"):
		return "activity.probe.timeout", "error"
	case strings.Contains(reason, "UNSUPPORTED") || reason == "PROBE_CONNECTION_INCOMPATIBLE" || reason == "TARGET_INCOMPATIBLE":
		return "activity.probe.unsupported", "warn"
	case reason == "PROBE_START_FAILED" || reason == "TCP_PROBE_REJECTED" || result.TCPState == detection.Fail:
		return "activity.probe.failed", "error"
	case result.TCPState == detection.Indeterminate:
		return "activity.probe.unreachable", "warn"
	}
	return "activity.probe.unknown", "warn"
}

// detectionOutcome folds the final task state and every probe result into the
// single grouped log row created when the task was queued.
func detectionOutcome(ctx context.Context, w *sqlite.Workspace, task detectionapp.Task, definitions []detection.Definition) ActivityLogEntry {
	results, _ := w.DetectionResults(ctx, detectionapp.Fingerprints(definitions))
	names := detectionDefinitionNames(ctx, w, definitions)
	items := make([]ActivityLogDetail, 0, len(results))
	pass, fail, unknown := 0, 0, 0
	for _, result := range results {
		label := names[result.DefinitionID]
		if label == "" {
			label = result.DefinitionID
		}
		valueKey, status := probeActivityValue(result)
		text := ""
		if valueKey == "" {
			// A pass with a measured latency has language-neutral text.
			text = strconv.Itoa(result.LatencyMs) + " ms"
		} else {
			text = locales.T(valueKey, nil)
		}
		switch status {
		case "ok":
			pass++
		case "error":
			fail++
		default:
			unknown++
		}
		items = append(items, ActivityLogDetail{Label: label, Value: text, ValueKey: valueKey, Status: status})
	}
	scope := DetectionScope{Scope: task.Scope, SubjectID: task.SubjectID}
	entry := ActivityLogEntry{
		GroupKey: "detection:" + task.ID, Time: task.FinishedAt, Level: "info", Category: "detection",
		Title: detectionActivityTitle(scope), TitleKey: detectionActivityTitleKey(scope),
		SubjectID: task.SubjectID, Subject: detectionSubjectName(ctx, w, scope),
		Items: items,
	}
	if entry.Time == "" {
		entry.Time = timestamp()
	}
	switch task.State {
	case "succeeded":
		if len(definitions) == 1 && len(items) == 1 {
			if items[0].Status == "ok" {
				entry.DetailKey = "activity.detection.passedValue"
				entry.Params = map[string]string{"value": items[0].Value}
				entry.Detail = locales.T(entry.DetailKey, entry.Params)
			} else {
				entry.DetailKey, entry.Detail = items[0].ValueKey, items[0].Value
			}
		} else {
			entry.DetailKey = "activity.detection.summary"
			entry.Params = map[string]string{"pass": strconv.Itoa(pass), "fail": strconv.Itoa(fail), "unknown": strconv.Itoa(unknown)}
			entry.Detail = locales.T(entry.DetailKey, entry.Params)
		}
		if fail+unknown > 0 {
			entry.Level = "warning"
		}
	case "interrupted":
		entry.Level, entry.Code = "warning", task.Reason
		entry.DetailKey = "activity.detection.interrupted"
		entry.Params = map[string]string{"reason": activityDetail(task.Reason)}
		entry.Detail = locales.T(entry.DetailKey, entry.Params)
	default:
		entry.Level, entry.Code = "warning", task.Reason
		if task.Reason != "" {
			entry.DetailKey = "activity.detection.failedWithReason"
			entry.Params = map[string]string{"reason": activityDetail(task.Reason)}
		} else {
			entry.DetailKey = "activity.detection.failed"
		}
		entry.Detail = locales.T(entry.DetailKey, entry.Params)
	}
	return entry
}
