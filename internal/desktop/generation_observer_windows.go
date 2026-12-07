package desktop

import (
	"strconv"

	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/application/generationruntime"
	"relayloom/locales"
)

// generationObserver turns a committed publication into the activity row and
// the two notifications the workspace has always shown.
//
// It is the transport half of publication: the runtime decides what was
// published and keeps the artifact, this decides how the desktop narrates it.
// Both events carry the observed sequence so a listener can tell a stale
// notification from a newer one without re-reading the workspace.
type generationObserver struct{ workspace *WorkspaceService }

func (o generationObserver) Published(publication generationruntime.Publication) {
	code := ""
	item := ActivityLogDetail{Label: targetFormatLabel(publication.Target.Format), LabelKey: targetFormatLabelKey(publication.Target.Format)}
	valueKey := "activity.generation.updated"
	if publication.Produced {
		item.Status = "ok"
	} else {
		item.Status = "warn"
		if publication.Digest != "" {
			valueKey = "activity.generation.kept"
		} else {
			valueKey = "activity.generation.none"
		}
		if len(publication.Diagnostics) > 0 {
			code = publication.Diagnostics[0].Code
		}
	}
	if code != "" {
		item.ValueKey = "activity.generation.withReason"
		item.Params = map[string]string{"status": locales.T(valueKey, nil), "reason": activityDetail(code)}
		item.Value = locales.T(item.ValueKey, item.Params)
	} else {
		item.ValueKey, item.Value = valueKey, locales.T(valueKey, nil)
	}
	o.workspace.upsertActivity(ActivityLogEntry{
		GroupKey:  "generation:" + publication.ConfigID + ":" + strconv.FormatInt(publication.Plan.ObservedSeq, 10),
		Time:      timestamp(),
		Category:  "generation",
		Title:     locales.T("activity.generation.title", nil),
		TitleKey:  "activity.generation.title",
		Code:      code,
		SubjectID: publication.ConfigID, Subject: publication.ConfigName,
		Items: []ActivityLogDetail{item},
	})
	app := application.Get()
	if app == nil {
		return
	}
	event := ChangeEvent{
		Type: "target.generation.changed", Seq: strconv.FormatInt(publication.Plan.ObservedSeq, 10),
		SubjectKind: "configuration", SubjectID: publication.ConfigID, TargetID: publication.Target.ID,
	}
	app.Event.Emit(event.Type, event)
	event.Type = "diagnostics.changed"
	app.Event.Emit(event.Type, event)
}

// targetFormatLabel names one output format in the activity row. Product names
// such as "Mihomo YAML" stay untranslated; only the node-list format has a
// dictionary entry.
func targetFormatLabel(format string) string {
	switch format {
	case "mihomo":
		return "Mihomo YAML"
	case "singbox":
		return "sing-box JSON"
	case "uri_base64":
		return locales.T("delivery.formatNodes", nil)
	}
	return format
}

// targetFormatLabelKey carries the dictionary key for the labels that
// translate; product names such as "Mihomo YAML" stay as they are.
func targetFormatLabelKey(format string) string {
	if format == "uri_base64" {
		return "delivery.formatNodes"
	}
	return ""
}
