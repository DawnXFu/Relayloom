package desktop

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/locales"
)

// activityLimit bounds the in-memory view. Logs are never persisted; clearing
// or restarting the application only affects this view, never workspace data.
const activityLimit = 500

// activityDetailLimit caps the collapsible per-row detail list so a large batch
// probe cannot bloat a single log entry.
const activityDetailLimit = 100

// ActivityLogDetail is one expandable line under a grouped log entry. LabelKey
// and ValueKey carry the dictionary keys so a language switch re-renders the
// line; Label and Value keep the text captured when the event happened.
type ActivityLogDetail struct {
	Label    string            `json:"label"`
	Value    string            `json:"value"`
	LabelKey string            `json:"labelKey,omitempty"`
	ValueKey string            `json:"valueKey,omitempty"`
	Params   map[string]string `json:"params,omitempty"`
	Status   string            `json:"status,omitempty"` // "ok" | "warn" | "error" | "muted"
}

// ActivityLogEntry is one redacted, user-facing runtime event. Entries that
// share a GroupKey are merged in place instead of being appended twice.
// TitleKey/DetailKey/Params describe the same text as Title/Detail. An entry
// recorded before the dictionary existed simply has no key and keeps showing
// its saved text.
type ActivityLogEntry struct {
	ID         string              `json:"id"`
	GroupKey   string              `json:"groupKey,omitempty"`
	Time       string              `json:"time"`
	StartedAt  string              `json:"startedAt,omitempty"`
	DurationMs int64               `json:"durationMs,omitempty"`
	Level      string              `json:"level"`
	Category   string              `json:"category"`
	Title      string              `json:"title"`
	Detail     string              `json:"detail"`
	TitleKey   string              `json:"titleKey,omitempty"`
	DetailKey  string              `json:"detailKey,omitempty"`
	Params     map[string]string   `json:"params,omitempty"`
	Code       string              `json:"code,omitempty"`
	SubjectID  string              `json:"subjectId,omitempty"`
	Subject    string              `json:"subject,omitempty"`
	Items      []ActivityLogDetail `json:"items,omitempty"`
}

type ActivityLogQuery struct {
	Category string `json:"category,omitempty"`
	Level    string `json:"level,omitempty"`
	Search   string `json:"search,omitempty"`
}

type activityBuffer struct {
	mu      sync.Mutex
	entries []ActivityLogEntry
}

var (
	activityURLPattern  = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.\-]*://\S+`)
	activityPathPattern = regexp.MustCompile(`(?i)(?:[a-z]:[\\/]|\\\\)[^\s"'<>]*`)
)

// redactActivity strips links, credentials embedded in links and absolute
// local paths. Callers must still avoid passing secrets in the first place.
func redactActivity(text string) string {
	text = activityURLPattern.ReplaceAllString(text, locales.T("activity.redacted.link", nil))
	text = activityPathPattern.ReplaceAllString(text, locales.T("activity.redacted.path", nil))
	return text
}

func (s *WorkspaceService) recordActivity(level, category, title, detail, code, subjectID string) {
	s.appendActivity(ActivityLogEntry{
		Time: time.Now().UTC().Format(time.RFC3339Nano), Level: level, Category: category,
		Title: title, Detail: detail, Code: code, SubjectID: subjectID,
	})
}

// activityEntry builds an entry whose text re-renders after a language switch.
// Title and Detail are still filled for the locale active right now, so copied
// log lines and older clients keep working.
func activityEntry(level, category, titleKey, detailKey string, params map[string]string) ActivityLogEntry {
	if params == nil {
		params = map[string]string{}
	}
	return ActivityLogEntry{
		Time: time.Now().UTC().Format(time.RFC3339Nano), Level: level, Category: category,
		TitleKey: titleKey, DetailKey: detailKey, Params: params,
		Title: locales.T(titleKey, params), Detail: locales.T(detailKey, params),
	}
}

// activityItem builds one expandable detail line from dictionary keys.
func activityItem(labelKey, valueKey string, params map[string]string, status string) ActivityLogDetail {
	if params == nil {
		params = map[string]string{}
	}
	return ActivityLogDetail{
		LabelKey: labelKey, ValueKey: valueKey, Params: params, Status: status,
		Label: locales.T(labelKey, params), Value: locales.T(valueKey, params),
	}
}

// recordActivityKey records a dictionary-backed entry.
func (s *WorkspaceService) recordActivityKey(level, category, titleKey, detailKey string, params map[string]string) {
	s.appendActivity(activityEntry(level, category, titleKey, detailKey, params))
}

// appendActivity adds a standalone entry. It never merges, even if a GroupKey
// is set, so callers that want aggregation must use upsertActivity.
func (s *WorkspaceService) appendActivity(entry ActivityLogEntry) {
	entry = sanitizeActivity(entry)
	if entry.Time == "" {
		entry.Time = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if entry.ID == "" {
		entry.ID = newActivityID()
	}
	if entry.StartedAt == "" {
		entry.StartedAt = entry.Time
	}
	s.activity.mu.Lock()
	s.activity.entries = append(s.activity.entries, entry)
	s.activity.entries = trimActivity(s.activity.entries)
	s.activity.mu.Unlock()
	emitActivity(entry.ID)
}

// upsertActivity keeps one row per GroupKey: the existing entry is updated,
// its detail items are merged by label, and it moves to the newest position.
func (s *WorkspaceService) upsertActivity(entry ActivityLogEntry) {
	entry = sanitizeActivity(entry)
	if entry.Time == "" {
		entry.Time = time.Now().UTC().Format(time.RFC3339Nano)
	}
	s.activity.mu.Lock()
	index := -1
	if entry.GroupKey != "" {
		for i := len(s.activity.entries) - 1; i >= 0; i-- {
			if s.activity.entries[i].GroupKey == entry.GroupKey {
				index = i
				break
			}
		}
	}
	if index < 0 {
		if entry.ID == "" {
			entry.ID = newActivityID()
		}
		if entry.StartedAt == "" {
			entry.StartedAt = entry.Time
		}
		if entry.Level == "" {
			entry.Level = "info"
		}
		s.activity.entries = append(s.activity.entries, entry)
		s.activity.entries = trimActivity(s.activity.entries)
		s.activity.mu.Unlock()
		emitActivity(entry.ID)
		return
	}
	prior := s.activity.entries[index]
	if entry.ID == "" {
		entry.ID = prior.ID
	}
	if entry.StartedAt == "" {
		entry.StartedAt = prior.StartedAt
	}
	entry.Items = mergeActivityDetails(prior.Items, entry.Items)
	if entry.Detail == "" {
		entry.Detail = activityItemsSummary(entry.Category, entry.Items)
	}
	if entry.Level == "" {
		entry.Level = "info"
		if activityItemsHaveProblem(entry.Items) {
			entry.Level = "warning"
		}
	}
	if entry.DurationMs == 0 && entry.StartedAt != "" {
		if start, err := time.Parse(time.RFC3339Nano, entry.StartedAt); err == nil {
			if finish, err := time.Parse(time.RFC3339Nano, entry.Time); err == nil && finish.After(start) {
				entry.DurationMs = finish.Sub(start).Milliseconds()
			}
		}
	}
	s.activity.entries = append(s.activity.entries[:index], s.activity.entries[index+1:]...)
	s.activity.entries = append(s.activity.entries, entry)
	s.activity.mu.Unlock()
	emitActivity(entry.ID)
}

func newActivityID() string {
	if id, err := uuid.NewRandom(); err == nil {
		return id.String()
	}
	return time.Now().UTC().Format("20060102150405.000000000")
}

func trimActivity(entries []ActivityLogEntry) []ActivityLogEntry {
	if len(entries) <= activityLimit {
		return entries
	}
	return append([]ActivityLogEntry(nil), entries[len(entries)-activityLimit:]...)
}

func emitActivity(id string) {
	if app := application.Get(); app != nil {
		app.Event.Emit("activity.logged", ChangeEvent{Type: "activity.logged", SubjectKind: "activity", SubjectID: id})
	}
}

func sanitizeActivity(entry ActivityLogEntry) ActivityLogEntry {
	entry.Title = truncateActivity(redactActivity(entry.Title))
	entry.Detail = truncateActivity(redactActivity(entry.Detail))
	entry.Subject = truncateActivity(redactActivity(entry.Subject))
	for i := range entry.Items {
		entry.Items[i].Label = truncateActivity(redactActivity(entry.Items[i].Label))
		entry.Items[i].Value = truncateActivity(redactActivity(entry.Items[i].Value))
	}
	if len(entry.Items) > activityDetailLimit {
		omitted := len(entry.Items) - activityDetailLimit
		entry.Items = append(slices.Clone(entry.Items[:activityDetailLimit]), activityItem(
			"activity.omitted.label", "activity.omitted.value",
			map[string]string{"count": strconv.Itoa(omitted)}, "muted"))
	}
	return entry
}

// mergeActivityDetails reuses the previous detail list, replacing entries with
// the same label so a multi-target generation job updates each format once.
func mergeActivityDetails(prior, next []ActivityLogDetail) []ActivityLogDetail {
	if len(prior) == 0 {
		return next
	}
	merged := slices.Clone(prior)
	for _, item := range next {
		replaced := false
		for i := range merged {
			if merged[i].Label == item.Label {
				merged[i] = item
				replaced = true
				break
			}
		}
		if !replaced {
			merged = append(merged, item)
		}
	}
	return merged
}

func activityItemsHaveProblem(items []ActivityLogDetail) bool {
	return slices.ContainsFunc(items, func(item ActivityLogDetail) bool {
		return item.Status == "warn" || item.Status == "error"
	})
}

func activityItemsSummary(category string, items []ActivityLogDetail) string {
	if len(items) == 0 {
		return ""
	}
	ok, problem := 0, 0
	for _, item := range items {
		if item.Status == "ok" {
			ok++
		} else if item.Status == "warn" || item.Status == "error" {
			problem++
		}
	}
	if category == "generation" {
		if problem == 0 {
			return locales.T("activity.summary.generation.ok", map[string]string{"count": strconv.Itoa(ok)})
		}
		return locales.T("activity.summary.generation.mixed", map[string]string{
			"updated": strconv.Itoa(ok), "failed": strconv.Itoa(problem),
		})
	}
	if problem == 0 {
		return locales.T("activity.summary.generic.ok", map[string]string{"count": strconv.Itoa(ok)})
	}
	return locales.T("activity.summary.generic.mixed", map[string]string{
		"done": strconv.Itoa(ok), "problem": strconv.Itoa(problem),
	})
}

func truncateActivity(text string) string {
	const limit = 2000
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "…"
}

// ListLogs returns newest first. It never touches workspace state.
func (s *WorkspaceService) ListLogs(_ context.Context, query ActivityLogQuery) Result[[]ActivityLogEntry] {
	search := strings.ToLower(strings.TrimSpace(query.Search))
	s.activity.mu.Lock()
	entries := s.activity.entries
	rows := make([]ActivityLogEntry, 0, len(entries))
	for i := len(entries) - 1; i >= 0; i-- {
		entry := entries[i]
		if query.Category != "" && entry.Category != query.Category ||
			query.Level != "" && entry.Level != query.Level {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(activityHaystack(entry)), search) {
			continue
		}
		rows = append(rows, entry)
	}
	s.activity.mu.Unlock()
	return success(rows)
}

func activityHaystack(entry ActivityLogEntry) string {
	var builder strings.Builder
	builder.WriteString(entry.Title)
	builder.WriteByte(' ')
	builder.WriteString(entry.Detail)
	builder.WriteByte(' ')
	builder.WriteString(entry.Code)
	builder.WriteByte(' ')
	builder.WriteString(entry.Subject)
	for _, item := range entry.Items {
		builder.WriteByte(' ')
		builder.WriteString(item.Label)
		builder.WriteByte(' ')
		builder.WriteString(item.Value)
	}
	return builder.String()
}

// ClearLogs empties only the in-memory view. Business objects, diagnostics and
// persisted detection results are untouched.
func (s *WorkspaceService) ClearLogs(_ context.Context) Result[bool] {
	s.activity.mu.Lock()
	s.activity.entries = nil
	s.activity.mu.Unlock()
	return success(true)
}

// activityDetail turns a diagnostic code into the same Chinese explanation the
// diagnostics view shows, so failures read naturally in the log.
func activityDetail(code string) string {
	reason, impact, action := diagnosticMessage(code)
	return reason + " " + impact + " " + action
}
