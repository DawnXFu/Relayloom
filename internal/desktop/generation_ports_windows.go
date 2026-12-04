package desktop

import (
	"context"
	"errors"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

// generationPort adapts the sqlite workspace to the generation use-case ports.
type generationPort struct{ workspace *sqlite.Workspace }

func (p generationPort) WorkspaceCatalog(ctx context.Context) (resources.WorkspaceCatalog, error) {
	return p.workspace.WorkspaceCatalog(ctx)
}

func (p generationPort) RoutingPolicy(ctx context.Context, id string) (resources.RoutingPolicy, error) {
	got, err := p.workspace.RoutingPolicy(ctx, id)
	if errors.Is(err, sqlite.ErrNotFound) {
		return got, generation.ErrNotFound
	}
	return got, err
}

func (p generationPort) DnsPolicy(ctx context.Context, id string) (resources.DnsPolicy, error) {
	got, err := p.workspace.DnsPolicy(ctx, id)
	if errors.Is(err, sqlite.ErrNotFound) {
		return got, generation.ErrNotFound
	}
	return got, err
}

func (p generationPort) RuleSets(ctx context.Context) ([]resources.RuleSet, error) {
	return p.workspace.RuleSets(ctx)
}

func (p generationPort) ReadSourceGraph(ctx context.Context, sourceID string) ([]byte, error) {
	return p.workspace.ReadSourceGraph(ctx, sourceID)
}

func (p generationPort) ReadSourceInput(ctx context.Context, entryID string) ([]byte, error) {
	return p.workspace.ReadSourceInput(ctx, entryID)
}

func (p generationPort) GeoSettings(ctx context.Context) (generation.GeoSettings, error) {
	settings, err := loadRuntimeSettings(ctx, p.workspace)
	if err != nil {
		return generation.GeoSettings{}, err
	}
	return settings.geoSettings(), nil
}
