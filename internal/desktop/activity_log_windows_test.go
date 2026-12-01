package desktop

import (
	"strings"
	"testing"
	"time"
)

func TestActivityLogRedactsSecretsAndSupportsFilters(t *testing.T) {
	service := NewWorkspaceService(nil)
	service.recordActivity("error", "source", "来源导入失败 ss://user:fixture@example.com:8388#node",
		"请求 https://example.com/sub?token=secret 失败，文件 C:\\Users\\dawnxfu\\private\\sub.yaml 无法读取。", "SOURCE_NETWORK_FAILED", "subject-1")
	service.recordActivity("info", "detection", "检测完成", "已完成 3/3 项检测。", "", "subject-2")
	rows := requireGenerationResult(t, service.ListLogs(t.Context(), ActivityLogQuery{}))
	if len(*rows) != 2 || (*rows)[0].Title != "检测完成" {
		t.Fatalf("logs are not newest first: %+v", *rows)
	}
	for _, entry := range *rows {
		text := entry.Title + entry.Detail
		for _, secret := range []string{"ss://", "token=secret", "C:\\Users", "example.com", "password"} {
			if strings.Contains(text, secret) {
				t.Fatalf("activity log leaked %q: %q", secret, text)
			}
		}
	}
	byLevel := requireGenerationResult(t, service.ListLogs(t.Context(), ActivityLogQuery{Level: "error"}))
	if len(*byLevel) != 1 || (*byLevel)[0].Code != "SOURCE_NETWORK_FAILED" {
		t.Fatalf("level filter returned %+v", *byLevel)
	}
	byCategory := requireGenerationResult(t, service.ListLogs(t.Context(), ActivityLogQuery{Category: "detection"}))
	if len(*byCategory) != 1 || (*byCategory)[0].Title != "检测完成" {
		t.Fatalf("category filter returned %+v", *byCategory)
	}
	bySearch := requireGenerationResult(t, service.ListLogs(t.Context(), ActivityLogQuery{Search: "3/3"}))
	if len(*bySearch) != 1 {
		t.Fatalf("search filter returned %+v", *bySearch)
	}
	if cleared := service.ClearLogs(t.Context()); !cleared.OK {
		t.Fatal("clear failed")
	}
	if rows := requireGenerationResult(t, service.ListLogs(t.Context(), ActivityLogQuery{})); len(*rows) != 0 {
		t.Fatalf("clear left %d entries", len(*rows))
	}
}

func TestActivityLogGroupsOperationsByKey(t *testing.T) {
	service := NewWorkspaceService(nil)
	start := "2026-11-30T10:00:00Z"
	finish := "2026-11-30T10:00:02.500Z"
	service.upsertActivity(ActivityLogEntry{
		GroupKey: "detection:t1", Time: start, StartedAt: start, Level: "info", Category: "detection",
		Title: "检测单个连接", Detail: "正在检测 0/2 项…", SubjectID: "d1", Subject: "东京 01",
	})
	service.upsertActivity(ActivityLogEntry{
		GroupKey: "detection:t1", Time: finish, Level: "info", Category: "detection",
		Title: "检测单个连接", Detail: "通过 1 · 失败 1 · 无法确认 0", SubjectID: "d1", Subject: "东京 01",
		Items: []ActivityLogDetail{
			{Label: "东京 01", Value: "1371 ms", Status: "ok"},
			{Label: "大阪 02", Value: "超时", Status: "error"},
		},
	})
	rows := requireGenerationResult(t, service.ListLogs(t.Context(), ActivityLogQuery{}))
	if len(*rows) != 1 {
		t.Fatalf("grouped entry was duplicated: %d rows", len(*rows))
	}
	entry := (*rows)[0]
	if entry.DurationMs != 2500 || entry.StartedAt != start || len(entry.Items) != 2 {
		t.Fatalf("grouped entry did not merge: %+v", entry)
	}
	if entry.Subject != "东京 01" || entry.Detail != "通过 1 · 失败 1 · 无法确认 0" {
		t.Fatalf("subject or detail missing: %+v", entry)
	}
	byItem := requireGenerationResult(t, service.ListLogs(t.Context(), ActivityLogQuery{Search: "大阪"}))
	if len(*byItem) != 1 || (*byItem)[0].ID != entry.ID {
		t.Fatalf("item text is not searchable: %+v", *byItem)
	}
}

func TestActivityLogSanitizesGroupedDetails(t *testing.T) {
	service := NewWorkspaceService(nil)
	service.upsertActivity(ActivityLogEntry{
		GroupKey: "generation:cfg:1", Time: time.Now().UTC().Format(time.RFC3339Nano), Level: "info",
		Category: "generation", Title: "配置生成", Subject: "主配置",
		Items: []ActivityLogDetail{
			{Label: "Mihomo YAML", Value: "已更新 https://secret.example/sub?token=abc", Status: "ok"},
		},
	})
	rows := requireGenerationResult(t, service.ListLogs(t.Context(), ActivityLogQuery{}))
	item := (*rows)[0].Items[0]
	if strings.Contains(item.Value, "secret.example") || !strings.Contains(item.Value, "[链接已隐藏]") {
		t.Fatalf("item value was not redacted: %q", item.Value)
	}
}

func TestActivityLogKeepsNewestFiveHundred(t *testing.T) {
	service := NewWorkspaceService(nil)
	for i := range activityLimit + 12 {
		service.recordActivity("info", "system", "事件 "+time.Unix(int64(i), 0).UTC().Format("150405"), "", "", "")
	}
	rows := requireGenerationResult(t, service.ListLogs(t.Context(), ActivityLogQuery{}))
	if len(*rows) != activityLimit {
		t.Fatalf("ring held %d entries", len(*rows))
	}
	first, last := (*rows)[0].Title, (*rows)[len(*rows)-1].Title
	if first != "事件 000831" || last != "事件 000012" {
		t.Fatalf("ring window is wrong: first %q last %q", first, last)
	}
}
