package desktop

import (
	"context"

	"relayloom/internal/domain/resources"
)

// Callers hold workspace.mu so the impact and confirmation sequence agree.
func (s *WorkspaceService) deletionImpact(ctx context.Context, ids ...string) (resources.DeletionImpact, error) {
	graph, err := s.workspace.DependencyGraph(ctx)
	if err != nil {
		return resources.DeletionImpact{}, err
	}
	return graph.DeletionImpact(ids...), nil
}

func dependencyIDs(dependents []resources.Ref) []string {
	ids := make([]string, 0, len(dependents))
	for _, ref := range dependents {
		ids = append(ids, ref.ID)
	}
	return ids
}
