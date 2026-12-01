package desktop

import "context"

// TombstoneLabel is the saved display name of a deleted object.
type TombstoneLabel struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type TombstoneLabelList struct {
	Items []TombstoneLabel `json:"items"`
}

// ListTombstoneLabels exposes deletion labels so the interface can describe a
// missing reference by its original name instead of a raw identifier.
func (s *WorkspaceService) ListTombstoneLabels(ctx context.Context) Result[TombstoneLabelList] {
	s.mu.Lock()
	defer s.mu.Unlock()
	labels, err := s.workspace.TombstoneLabels(ctx)
	if err != nil {
		return problemKey[TombstoneLabelList]("WORKSPACE_UNAVAILABLE", "err.tombstones.workspaceUnavailable", nil)
	}
	items := make([]TombstoneLabel, 0, len(labels))
	for _, label := range labels {
		items = append(items, TombstoneLabel{ID: label.ID, Kind: label.Kind, Name: label.Name})
	}
	return success(TombstoneLabelList{Items: items})
}
