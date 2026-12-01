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
)

func detectionScopeLabel(scope DetectionScope) string {
	switch scope.Scope {
	case "all":
		return "全部节点"
	case "source":
		return "单个来源"
	case "node":
		return "单个节点"
	case "definition":
		return "单个连接"
	}
	return scope.Scope
}

func detectionActivityTitle(scope DetectionScope) string {
	return "检测" + detectionScopeLabel(scope)
}

// detectionSubjectName resolves a human-readable target for the task row.
func detectionSubjectName(ctx context.Context, w *sqlite.Workspace, scope DetectionScope) string {
	switch scope.Scope {
	case "all":
		return "全部节点"
	case "source":
		if item, err := w.ImportedSource(ctx, scope.SubjectID); err == nil && item.Name != "" {
			return item.Name
		}
		return "单个来源"
	case "node", "definition":
		graph, err := w.GroupGraph(ctx)
		if err != nil {
			break
		}
		owner := scope.SubjectID
		if scope.Scope == "definition" {
			owner = graph.Identities[scope.SubjectID].Owner
		}
		sourceID := graph.Identities[owner].Owner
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

func probeActivityValue(result detection.Result) (string, string) {
	if result.TCPState == detection.Pass {
		if result.LatencyMs > 0 {
			return strconv.Itoa(result.LatencyMs) + " ms", "ok"
		}
		return "通过", "ok"
	}
	reason := result.Reason
	switch {
	case strings.Contains(reason, "TIMEOUT") || strings.Contains(reason, "DEADLINE"):
		return "超时", "error"
	case strings.Contains(reason, "UNSUPPORTED") || reason == "PROBE_CONNECTION_INCOMPATIBLE" || reason == "TARGET_INCOMPATIBLE":
		return "不支持", "warn"
	case reason == "PROBE_START_FAILED" || reason == "TCP_PROBE_REJECTED" || result.TCPState == detection.Fail:
		return "失败", "error"
	case result.TCPState == detection.Indeterminate:
		return "不可达", "warn"
	}
	return "无法确认", "warn"
}

// detectionOutcome folds the final task state and every probe result into the
// single grouped log row created when the task was queued.
func detectionOutcome(ctx context.Context, w *sqlite.Workspace, task detectionapp.Task, definitions []detection.Definition) ActivityLogEntry {
	results, _ := w.DetectionResults(ctx, detectionFingerprints(definitions))
	names := detectionDefinitionNames(ctx, w, definitions)
	items := make([]ActivityLogDetail, 0, len(results))
	pass, fail, unknown := 0, 0, 0
	for _, result := range results {
		label := names[result.DefinitionID]
		if label == "" {
			label = result.DefinitionID
		}
		value, status := probeActivityValue(result)
		switch status {
		case "ok":
			pass++
		case "error":
			fail++
		default:
			unknown++
		}
		items = append(items, ActivityLogDetail{Label: label, Value: value, Status: status})
	}
	scope := DetectionScope{Scope: task.Scope, SubjectID: task.SubjectID}
	entry := ActivityLogEntry{
		GroupKey: "detection:" + task.ID, Time: task.FinishedAt, Level: "info", Category: "detection",
		Title: detectionActivityTitle(scope), SubjectID: task.SubjectID, Subject: detectionSubjectName(ctx, w, scope),
		Items: items,
	}
	if entry.Time == "" {
		entry.Time = timestamp()
	}
	switch task.State {
	case "succeeded":
		if len(definitions) == 1 && len(items) == 1 {
			entry.Detail = items[0].Value
			if items[0].Status == "ok" {
				entry.Detail += "（通过）"
			}
		} else {
			entry.Detail = "通过 " + strconv.Itoa(pass) + " · 失败 " + strconv.Itoa(fail) + " · 无法确认 " + strconv.Itoa(unknown)
		}
		if fail+unknown > 0 {
			entry.Level = "warning"
		}
	case "interrupted":
		entry.Level, entry.Code, entry.Detail = "warning", task.Reason, "已中断："+activityDetail(task.Reason)
	default:
		entry.Level, entry.Code = "warning", task.Reason
		if task.Reason != "" {
			entry.Detail = "检测失败：" + activityDetail(task.Reason)
		} else {
			entry.Detail = "检测失败"
		}
	}
	return entry
}
