package desktop

import (
	"context"
	"errors"

	"relayloom/internal/application/configurations"
	"relayloom/internal/domain/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

// configurationPort adapts the sqlite workspace to the configuration use-case
// ports, translating the infrastructure not-found sentinel.
type configurationPort struct{ workspace *sqlite.Workspace }

func (p configurationPort) Configurations(ctx context.Context) ([]resources.Configuration, error) {
	return p.workspace.Configurations(ctx)
}

func (p configurationPort) WorkspaceCatalog(ctx context.Context) (resources.WorkspaceCatalog, error) {
	return p.workspace.WorkspaceCatalog(ctx)
}

func (p configurationPort) RuleSets(ctx context.Context) ([]resources.RuleSet, error) {
	return p.workspace.RuleSets(ctx)
}

func (p configurationPort) RuleSetExists(ctx context.Context, id string) (bool, error) {
	_, err := p.workspace.RuleSetByID(ctx, id)
	switch {
	case errors.Is(err, sqlite.ErrNotFound):
		return false, nil
	case err != nil:
		return false, err
	default:
		return true, nil
	}
}

func (p configurationPort) RoutingPolicy(ctx context.Context, id string) (resources.RoutingPolicy, error) {
	got, err := p.workspace.RoutingPolicy(ctx, id)
	return got, configurationNotFound(err)
}

func (p configurationPort) DnsPolicy(ctx context.Context, id string) (resources.DnsPolicy, error) {
	got, err := p.workspace.DnsPolicy(ctx, id)
	return got, configurationNotFound(err)
}

func (p configurationPort) GenerationState(ctx context.Context, targetID string) (generation.State, error) {
	return p.workspace.GenerationState(ctx, targetID)
}

func configurationNotFound(err error) error {
	if errors.Is(err, sqlite.ErrNotFound) {
		return configurations.ErrNotFound
	}
	return err
}

// configurationDraftPort adapts the workspace definition lifecycle: stored
// reads, the revision a delete confirms against, and the two writes.
type configurationDraftPort struct{ configurationPort }

func (p configurationDraftPort) Configuration(ctx context.Context, id string) (resources.Configuration, error) {
	got, err := p.workspace.ConfigurationByID(ctx, id)
	return got, configurationNotFound(err)
}

func (p configurationDraftPort) RoutingPolicies(ctx context.Context) ([]resources.RoutingPolicy, error) {
	return p.workspace.RoutingPolicies(ctx)
}

func (p configurationDraftPort) Revision(ctx context.Context) (int64, error) {
	settings, err := p.workspace.Settings(ctx)
	return settings.Revision, err
}

func (p configurationDraftPort) SaveConfiguration(ctx context.Context, config resources.Configuration, previous *resources.Configuration) (resources.Configuration, error) {
	return p.workspace.SaveConfiguration(ctx, config, previous)
}

func (p configurationDraftPort) CommitConfigurationImport(ctx context.Context, commit configurations.ConfigurationImportCommit) (resources.Configuration, error) {
	committed, err := p.workspace.CommitConfigurationImport(ctx, sqlite.ConfigurationImportCommit{
		Configuration: commit.Configuration,
		RoutingPolicy: commit.RoutingPolicy,
		DnsPolicy:     commit.DnsPolicy,
	})
	return committed.Configuration, err
}

func (p configurationDraftPort) DeleteConfiguration(ctx context.Context, id string, expectedSeq int64) (string, error) {
	return p.workspace.DeleteConfiguration(ctx, id, expectedSeq)
}
