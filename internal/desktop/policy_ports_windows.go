package desktop

import (
	"context"
	"errors"

	"relayloom/internal/application/policies"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

// policyRepoPort adapts the sqlite workspace to the narrow policy ports,
// translating infrastructure sentinels into application-level ones so the use
// case layer never imports database/sql.
type policyRepoPort struct{ workspace *sqlite.Workspace }

func (p policyRepoPort) Configurations(ctx context.Context) ([]resources.Configuration, error) {
	return p.workspace.Configurations(ctx)
}

func (p policyRepoPort) ConfigurationByID(ctx context.Context, id string) (resources.Configuration, error) {
	got, err := p.workspace.ConfigurationByID(ctx, id)
	return got, notFound(err)
}

func (p policyRepoPort) SaveConfiguration(ctx context.Context, config resources.Configuration, previous *resources.Configuration) (resources.Configuration, error) {
	saved, err := p.workspace.SaveConfiguration(ctx, config, previous)
	return saved, conflict(err)
}

func (p policyRepoPort) WorkspaceCatalog(ctx context.Context) (resources.WorkspaceCatalog, error) {
	return p.workspace.WorkspaceCatalog(ctx)
}

func (p policyRepoPort) RoutingPolicies(ctx context.Context) ([]resources.RoutingPolicy, error) {
	return p.workspace.RoutingPolicies(ctx)
}

func (p policyRepoPort) RoutingPolicy(ctx context.Context, id string) (resources.RoutingPolicy, error) {
	got, err := p.workspace.RoutingPolicy(ctx, id)
	return got, notFound(err)
}

func (p policyRepoPort) SaveRoutingPolicy(ctx context.Context, policy resources.RoutingPolicy, previous *resources.RoutingPolicy) (resources.RoutingPolicy, error) {
	saved, err := p.workspace.SaveRoutingPolicy(ctx, policy, previous)
	return saved, conflict(err)
}

func (p policyRepoPort) DeleteRoutingPolicy(ctx context.Context, id string, expectedSeq int64) (string, error) {
	seq, err := p.workspace.DeleteRoutingPolicy(ctx, id, expectedSeq)
	return seq, conflict(err)
}

func (p policyRepoPort) DnsPolicies(ctx context.Context) ([]resources.DnsPolicy, error) {
	return p.workspace.DnsPolicies(ctx)
}

func (p policyRepoPort) DnsPolicy(ctx context.Context, id string) (resources.DnsPolicy, error) {
	got, err := p.workspace.DnsPolicy(ctx, id)
	return got, notFound(err)
}

func (p policyRepoPort) SaveDnsPolicy(ctx context.Context, policy resources.DnsPolicy, previous *resources.DnsPolicy) (resources.DnsPolicy, error) {
	saved, err := p.workspace.SaveDnsPolicy(ctx, policy, previous)
	return saved, conflict(err)
}

func (p policyRepoPort) DeleteDnsPolicy(ctx context.Context, id string, expectedSeq int64) (string, error) {
	seq, err := p.workspace.DeleteDnsPolicy(ctx, id, expectedSeq)
	return seq, conflict(err)
}

func (p policyRepoPort) RuleSets(ctx context.Context) ([]resources.RuleSet, error) {
	return p.workspace.RuleSets(ctx)
}

func (p policyRepoPort) RuleSetByID(ctx context.Context, id string) (resources.RuleSet, error) {
	got, err := p.workspace.RuleSetByID(ctx, id)
	return got, notFound(err)
}

func (p policyRepoPort) SaveRuleSet(ctx context.Context, set resources.RuleSet, previous *resources.RuleSet) (resources.RuleSet, error) {
	saved, err := p.workspace.SaveRuleSet(ctx, set, previous)
	return saved, conflict(err)
}

func (p policyRepoPort) DeleteRuleSet(ctx context.Context, id string, expectedSeq int64) (string, error) {
	seq, err := p.workspace.DeleteRuleSet(ctx, id, expectedSeq)
	return seq, conflict(err)
}

func notFound(err error) error {
	if errors.Is(err, sqlite.ErrNotFound) {
		return policies.ErrNotFound
	}
	return err
}

func conflict(err error) error {
	if errors.Is(err, sqlite.ErrRevisionConflict) {
		return policies.ErrRevisionConflict
	}
	return err
}
