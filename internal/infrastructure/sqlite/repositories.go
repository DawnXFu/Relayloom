package sqlite

import (
	"context"

	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

type PolicyRepo struct{ *Workspace }
type ConfigRepo struct{ *Workspace }
type SourceRepo struct{ *Workspace }
type GenerationRepo struct{ *Workspace }
type DetectionRepo struct{ *Workspace }
type SettingsRepo struct{ *Workspace }

// The Workspace still exposes one delegating method per operation so callers
// keep compiling while features move onto narrow repositories.

// PolicyRepo accessor and delegations.
func (w *Workspace) Policies() *PolicyRepo { return &PolicyRepo{w} }

func (w *Workspace) RuleSets(ctx context.Context) ([]resources.RuleSet, error) {
	return w.Policies().RuleSets(ctx)
}
func (w *Workspace) RuleSetByID(ctx context.Context, id string) (resources.RuleSet, error) {
	return w.Policies().RuleSetByID(ctx, id)
}
func (w *Workspace) SaveRuleSet(ctx context.Context, set resources.RuleSet, previous *resources.RuleSet) (resources.RuleSet, error) {
	return w.Policies().SaveRuleSet(ctx, set, previous)
}
func (w *Workspace) ImportRuleSets(ctx context.Context, sets []resources.RuleSet) ([]resources.RuleSet, error) {
	return w.Policies().ImportRuleSets(ctx, sets)
}
func (w *Workspace) DeleteRuleSet(ctx context.Context, id string, expectedSeq int64) (string, error) {
	return w.Policies().DeleteRuleSet(ctx, id, expectedSeq)
}
func (w *Workspace) RoutingPolicies(ctx context.Context) ([]resources.RoutingPolicy, error) {
	return w.Policies().RoutingPolicies(ctx)
}
func (w *Workspace) RoutingPolicy(ctx context.Context, id string) (resources.RoutingPolicy, error) {
	return w.Policies().RoutingPolicy(ctx, id)
}
func (w *Workspace) SaveRoutingPolicy(ctx context.Context, policy resources.RoutingPolicy, previous *resources.RoutingPolicy) (resources.RoutingPolicy, error) {
	return w.Policies().SaveRoutingPolicy(ctx, policy, previous)
}
func (w *Workspace) DeleteRoutingPolicy(ctx context.Context, id string, expectedSeq int64) (string, error) {
	return w.Policies().DeleteRoutingPolicy(ctx, id, expectedSeq)
}
func (w *Workspace) DnsPolicies(ctx context.Context) ([]resources.DnsPolicy, error) {
	return w.Policies().DnsPolicies(ctx)
}
func (w *Workspace) DnsPolicy(ctx context.Context, id string) (resources.DnsPolicy, error) {
	return w.Policies().DnsPolicy(ctx, id)
}
func (w *Workspace) SaveDnsPolicy(ctx context.Context, policy resources.DnsPolicy, previous *resources.DnsPolicy) (resources.DnsPolicy, error) {
	return w.Policies().SaveDnsPolicy(ctx, policy, previous)
}
func (w *Workspace) DeleteDnsPolicy(ctx context.Context, id string, expectedSeq int64) (string, error) {
	return w.Policies().DeleteDnsPolicy(ctx, id, expectedSeq)
}
func (w *Workspace) CommitConfigurationImport(ctx context.Context, commit ConfigurationImportCommit) (ConfigurationImportCommit, error) {
	return w.Policies().CommitConfigurationImport(ctx, commit)
}
func (w *Workspace) CommitConfigurationRefresh(ctx context.Context, commit ConfigurationRefreshCommit) (resources.Configuration, error) {
	return w.Policies().CommitConfigurationRefresh(ctx, commit)
}

// ConfigRepo accessor and delegations.
func (w *Workspace) Configs() *ConfigRepo { return &ConfigRepo{w} }

func (w *Workspace) TargetOwner(ctx context.Context, id string) (string, error) {
	return w.Configs().TargetOwner(ctx, id)
}
func (w *Workspace) TargetFormat(ctx context.Context, targetID string) (string, error) {
	return w.Configs().TargetFormat(ctx, targetID)
}
func (w *Workspace) TargetDescriptor(ctx context.Context, targetID string) (string, string, error) {
	return w.Configs().TargetDescriptor(ctx, targetID)
}
func (w *Workspace) Configurations(ctx context.Context) ([]resources.Configuration, error) {
	return w.Configs().Configurations(ctx)
}
func (w *Workspace) ConfigurationByID(ctx context.Context, id string) (resources.Configuration, error) {
	return w.Configs().ConfigurationByID(ctx, id)
}
func (w *Workspace) SaveConfiguration(ctx context.Context, config resources.Configuration, previous *resources.Configuration) (resources.Configuration, error) {
	return w.Configs().SaveConfiguration(ctx, config, previous)
}
func (w *Workspace) DeleteConfiguration(ctx context.Context, id string, expectedSeq int64) (string, error) {
	return w.Configs().DeleteConfiguration(ctx, id, expectedSeq)
}
func (w *Workspace) Subscription(ctx context.Context, targetID string) (Subscription, error) {
	return w.Configs().Subscription(ctx, targetID)
}
func (w *Workspace) SaveSubscription(ctx context.Context, targetID string, value Subscription, digest []byte) error {
	return w.Configs().SaveSubscription(ctx, targetID, value, digest)
}
func (w *Workspace) SubscriptionTarget(ctx context.Context, digest []byte) (string, error) {
	return w.Configs().SubscriptionTarget(ctx, digest)
}

// OrderRepo accessor and delegations.
func (w *Workspace) Orders() *OrderRepo { return &OrderRepo{w} }

func (w *Workspace) SaveDisplayOrder(ctx context.Context, scope string, orderedIDs []string) error {
	return w.Orders().SaveDisplayOrder(ctx, scope, orderedIDs)
}
func (w *Workspace) ReorderDisplaySubset(ctx context.Context, scope string, allIDsInCurrentOrder []string, subsetOrderedIDs []string) error {
	return w.Orders().ReorderDisplaySubset(ctx, scope, allIDsInCurrentOrder, subsetOrderedIDs)
}
func (w *Workspace) SaveSourceGraphOrder(ctx context.Context, sourceID string, graph []byte, identity source.IdentityState) (int64, error) {
	return w.Sources().SaveSourceGraphOrder(ctx, sourceID, graph, identity)
}

// SourceRepo accessor and delegations.
func (w *Workspace) Sources() *SourceRepo { return &SourceRepo{w} }

func (w *Workspace) SourceRequestKey(ctx context.Context) ([]byte, error) {
	return w.Sources().SourceRequestKey(ctx)
}
func (w *Workspace) CommitSourceInput(ctx context.Context, value SourceEntryImport) (int64, error) {
	return w.Sources().CommitSourceInput(ctx, value)
}
func (w *Workspace) SourceEntries(ctx context.Context, sourceID string, urlOnly bool) ([]SourceEntryRef, error) {
	return w.Sources().SourceEntries(ctx, sourceID, urlOnly)
}
func (w *Workspace) SourceEntry(ctx context.Context, entryID string) (SourceEntryRef, error) {
	return w.Sources().SourceEntry(ctx, entryID)
}
func (w *Workspace) HasProxySource(ctx context.Context, sourceID string) (bool, error) {
	return w.Sources().HasProxySource(ctx, sourceID)
}
func (w *Workspace) ManualSourceID(ctx context.Context) (string, error) {
	return w.Sources().ManualSourceID(ctx)
}
func (w *Workspace) ReadSourceGraph(ctx context.Context, sourceID string) ([]byte, error) {
	return w.Sources().ReadSourceGraph(ctx, sourceID)
}
func (w *Workspace) CommitSourceRefresh(ctx context.Context, value SourceEntryImport) (int64, error) {
	return w.Sources().CommitSourceRefresh(ctx, value)
}
func (w *Workspace) RemoveSourceEntry(ctx context.Context, value SourceEntryImport) (int64, error) {
	return w.Sources().RemoveSourceEntry(ctx, value)
}
func (w *Workspace) ImportedSources(ctx context.Context, after string, limit int) ([]ImportedSource, error) {
	return w.Sources().ImportedSources(ctx, after, limit)
}
func (w *Workspace) ImportedSource(ctx context.Context, id string) (ImportedSource, error) {
	return w.Sources().ImportedSource(ctx, id)
}
func (w *Workspace) ReadSourceInput(ctx context.Context, entryID string) ([]byte, error) {
	return w.Sources().ReadSourceInput(ctx, entryID)
}
func (w *Workspace) HasSourceEntry(ctx context.Context, entryID string) (bool, error) {
	return w.Sources().HasSourceEntry(ctx, entryID)
}
func (w *Workspace) RenameSource(ctx context.Context, id, name string, expectedSeq int64) (int64, error) {
	return w.Sources().RenameSource(ctx, id, name, expectedSeq)
}

// GenerationRepo accessor and delegations.
func (w *Workspace) Generations() *GenerationRepo { return &GenerationRepo{w} }

func (w *Workspace) ReadGenerationPlan(ctx context.Context, targetID string) (GenerationPlan, error) {
	return w.Generations().ReadGenerationPlan(ctx, targetID)
}
func (w *Workspace) PlanGeneration(ctx context.Context, targetID string, sequence int64, hash string, now int64) (GenerationPlan, error) {
	return w.Generations().PlanGeneration(ctx, targetID, sequence, hash, now)
}
func (w *Workspace) GenerationState(ctx context.Context, targetID string) (generation.State, error) {
	return w.Generations().GenerationState(ctx, targetID)
}
func (w *Workspace) SaveGeneration(ctx context.Context, targetID string, plan GenerationPlan, state generation.State) error {
	return w.Generations().SaveGeneration(ctx, targetID, plan, state)
}
func (w *Workspace) WorkspaceCatalog(ctx context.Context) (resources.WorkspaceCatalog, error) {
	return w.Generations().WorkspaceCatalog(ctx)
}
func (w *Workspace) SourceImpact(ctx context.Context, sourceID string) (SourceDeletionImpact, error) {
	return w.Generations().SourceImpact(ctx, sourceID)
}
func (w *Workspace) ReferencingConfigurations(ctx context.Context, ids ...string) ([]string, error) {
	return w.Generations().ReferencingConfigurations(ctx, ids...)
}
func (w *Workspace) DeleteOwnedObjects(ctx context.Context, id string, expectedSeq int64, kinds ...string) (string, error) {
	return w.Generations().DeleteOwnedObjects(ctx, id, expectedSeq, kinds...)
}

// DetectionRepo accessor and delegations.
func (w *Workspace) Detections() *DetectionRepo { return &DetectionRepo{w} }

func (w *Workspace) PutDetectionTask(ctx context.Context, task detection.Task, inputs detection.Inputs) error {
	return w.Detections().PutDetectionTask(ctx, task, inputs)
}
func (w *Workspace) ReadDetectionTask(ctx context.Context, key string, byRequest bool) (detection.Task, detection.Inputs, error) {
	return w.Detections().ReadDetectionTask(ctx, key, byRequest)
}
func (w *Workspace) ListDetectionTasks(ctx context.Context, state string, limit int) ([]detection.Task, error) {
	return w.Detections().ListDetectionTasks(ctx, state, limit)
}
func (w *Workspace) UpdateDetectionTask(ctx context.Context, task detection.Task, expected string) error {
	return w.Detections().UpdateDetectionTask(ctx, task, expected)
}
func (w *Workspace) SaveDetectionResult(ctx context.Context, result detection.Result) error {
	return w.Detections().SaveDetectionResult(ctx, result)
}
func (w *Workspace) DetectionResults(ctx context.Context, definitions map[string]string) ([]detection.Result, error) {
	return w.Detections().DetectionResults(ctx, definitions)
}

// SettingsRepo accessor and delegations.
func (w *Workspace) SettingsRepo() *SettingsRepo { return &SettingsRepo{w} }

func (w *Workspace) Settings(ctx context.Context) (Settings, error) {
	return w.SettingsRepo().Settings(ctx)
}
func (w *Workspace) UpdateSettings(ctx context.Context, settings Settings) (int64, error) {
	return w.SettingsRepo().UpdateSettings(ctx, settings)
}
func (w *Workspace) RuntimeSettings(ctx context.Context) ([]byte, error) {
	return w.SettingsRepo().RuntimeSettings(ctx)
}
