package desktop

import (
	"context"
	"strconv"

	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/application/sources"
	"relayloom/internal/domain/source"
	"relayloom/locales"
)

// sourceEffects renders the host side of a committed source change: localized
// activity, automatic detection and the two existing change events. The use
// case decides when each runs; this type only performs it.
type sourceEffects struct{ service *SourceService }

func (e sourceEffects) Detection(ctx context.Context, sourceID string, prior, next source.IdentityState) {
	e.service.workspace.background.EnqueueDetection(ctx, sourceID, sourceIdentityDelta{prior: prior, next: next})
}

func (e sourceEffects) Imported(_ context.Context, sourceID, name string, nodes int) {
	imported := activityEntry("info", "source", "activity.source.imported", "activity.source.importedDetail",
		map[string]string{"count": strconv.Itoa(nodes)})
	imported.SubjectID, imported.Subject = sourceID, name
	e.service.workspace.upsertActivity(imported)
}

func (e sourceEffects) ImportFailed(_ context.Context, sourceID, name, code string) {
	e.service.workspace.upsertActivity(ActivityLogEntry{Time: timestamp(), Level: "error", Category: "source",
		Title: locales.T("activity.source.importFailed", nil), TitleKey: "activity.source.importFailed",
		Detail: activityDetail(code), Code: code,
		SubjectID: sourceID, Subject: name})
}

func (e sourceEffects) Refreshed(_ context.Context, sourceID, name string, status sources.RefreshState) {
	switch status.State {
	case "failed":
		failed := activityEntry("warning", "source", "activity.source.refreshFailed", "", nil)
		failed.Detail, failed.Code = activityDetail(status.Code), status.Code
		failed.SubjectID, failed.Subject = sourceID, name
		e.service.workspace.upsertActivity(failed)
	case "updated":
		updated := activityEntry("info", "source", "activity.source.updated", "activity.source.updatedDetail", map[string]string{
			"added": strconv.Itoa(status.Added), "removed": strconv.Itoa(status.Removed),
			"changed": strconv.Itoa(status.Changed),
		})
		updated.SubjectID, updated.Subject = sourceID, name
		e.service.workspace.upsertActivity(updated)
	default:
		unchanged := activityEntry("info", "source", "activity.source.unchanged", "activity.source.unchangedDetail", nil)
		unchanged.SubjectID, unchanged.Subject = sourceID, name
		e.service.workspace.upsertActivity(unchanged)
	}
}

func (e sourceEffects) DefinitionChanged(_ context.Context, sourceID string, sequence int64) {
	emitSourceDefinition(sourceID, strconv.FormatInt(sequence, 10))
}

func (e sourceEffects) RefreshChanged(_ context.Context, sourceID string, sequence int64) {
	if app := application.Get(); app != nil {
		app.Event.Emit("source.refresh.changed", ChangeEvent{
			Type: "source.refresh.changed", Seq: strconv.FormatInt(sequence, 10), SubjectKind: "source", SubjectID: sourceID,
		})
	}
}

func (e sourceEffects) RefreshFailure(ctx context.Context, entryID, code string) {
	e.service.logRefreshFailure(ctx, entryID, code)
}
