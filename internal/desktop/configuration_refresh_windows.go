package desktop

import (
	"context"
	"slices"

	"relayloom/internal/adapters/sourceinput"
	"relayloom/internal/application/configurations"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

type ConfigurationRefreshRequest struct {
	ConfigID string `json:"configId"`
	SourceID string `json:"sourceId,omitempty"`
}

type configurationRefresh struct {
	ctx      context.Context
	cancel   context.CancelFunc
	epoch    uint64
	key      []byte
	ruleSets map[string]resources.RuleSet
}

func configurationConflict[T any](code, revision string) Result[T] {
	key := "err.configurations.revisionConflict"
	switch code {
	case "CONFIGURATION_UPDATING":
		key = "err.configurations.updating"
	case "WORKSPACE_CHANGED":
		key = "err.configurations.workspaceChanged"
	case "OBJECT_OUT_OF_SCOPE":
		key = "err.configurations.objectOutOfScope"
	}
	result := problemKey[T](code, key, nil)
	result.Error.CurrentRevision = revision
	result.Error.Retryable = code != "OBJECT_OUT_OF_SCOPE"
	return result
}

// The caller holds workspace.mu. The network phase only holds a per-config
// lease, so reads see the previous revision and unrelated writes can proceed.
func (s *ConfigService) editableConfiguration(ctx context.Context, id, revision string, requireSnapshot bool) (*resources.Configuration, *Problem) {
	current, err := s.configuration(ctx, id)
	if err != nil {
		return nil, problemKey[struct{}]("CONFIG_READ_FAILED", "err.configurations.configReadFailed", nil).Error
	}
	if current == nil {
		return nil, problemKey[struct{}]("NOT_FOUND", "err.configurations.notFound", nil).Error
	}
	if s.refreshingConfigs[id] != nil {
		return nil, configurationConflict[struct{}]("CONFIGURATION_UPDATING", current.Revision).Error
	}
	if revision != "" && current.Revision != revision {
		return nil, configurationConflict[struct{}]("REVISION_CONFLICT", current.Revision).Error
	}
	if requireSnapshot && current.Snapshot == nil {
		return nil, configurationConflict[struct{}]("OBJECT_OUT_OF_SCOPE", current.Revision).Error
	}
	return current, nil
}

func (s *ConfigService) beginConfigurationRefresh(ctx context.Context, id, revision string) (*resources.Configuration, *configurationRefresh, *Problem) {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	current, issue := s.editableConfiguration(ctx, id, revision, true)
	if issue != nil {
		return nil, nil, issue
	}
	key, err := s.workspace.workspace.SourceRequestKey(ctx)
	if err != nil {
		return nil, nil, problemKey[struct{}]("WORKSPACE_UNAVAILABLE", "err.configurations.workspaceUnavailable", nil).Error
	}
	setsList, err := s.workspace.workspace.RuleSets(ctx)
	if err != nil {
		clear(key)
		return nil, nil, problemKey[struct{}]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed", nil).Error
	}
	ruleSets := make(map[string]resources.RuleSet, len(setsList))
	for _, item := range setsList {
		ruleSets[item.ID] = item
	}
	operationContext, cancel := context.WithCancel(ctx)
	work := &configurationRefresh{ctx: operationContext, cancel: cancel, epoch: s.workspace.generation, key: key, ruleSets: ruleSets}
	if s.refreshingConfigs == nil {
		s.refreshingConfigs = make(map[string]*configurationRefresh)
	}
	s.refreshingConfigs[id] = work
	return current, work, nil
}

func (s *ConfigService) endConfigurationRefresh(id string, work *configurationRefresh) {
	work.cancel()
	clear(work.key)
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	if s.refreshingConfigs[id] == work {
		delete(s.refreshingConfigs, id)
	}
}

func (s *ConfigService) finishConfigurationRefresh(ctx context.Context, previous *resources.Configuration, assembled assembledMihomoImport, work *configurationRefresh) Result[resources.Configuration] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	if work.epoch != s.workspace.generation || s.refreshingConfigs[previous.ID] != work {
		return configurationConflict[resources.Configuration]("WORKSPACE_CHANGED", "")
	}
	if work.ctx.Err() != nil {
		return problemKey[resources.Configuration]("SOURCE_REQUEST_CANCELLED", "err.sourcerefresh.sourceRequestCancelled", nil)
	}
	if len(assembled.RuleSets) == 0 && len(assembled.DeleteRuleSetIDs) == 0 && assembled.Origin == nil {
		return s.persist(ctx, assembled.Configuration, previous)
	}
	commit, problem := s.refreshCommit(ctx, *previous, assembled)
	if problem != nil {
		return Result[resources.Configuration]{Error: problem}
	}
	saved, err := s.workspace.workspace.CommitConfigurationRefresh(ctx, commit)
	if err != nil {
		return problemKey[resources.Configuration]("CONFIG_SAVE_FAILED", "err.configurations.configWriteFailed", nil)
	}
	if assembled.Origin != nil {
		delete(s.workspace.routingRefreshFailures, previous.ID)
	}
	emitRefreshDefinitions(commit, saved)
	return success(saved)
}

// A failed fetch keeps the last parsed rules and marks them stale. Refresh and
// workspace guards prevent an outdated attempt from marking a newer snapshot.
func (s *ConfigService) recordRoutingRefreshFailure(previous *resources.Configuration, work *configurationRefresh) {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	if work.ctx.Err() != nil || work.epoch != s.workspace.generation || s.refreshingConfigs[previous.ID] != work ||
		previous.Snapshot == nil || previous.Snapshot.Origin == nil || previous.Snapshot.Origin.URL == "" {
		return
	}
	if s.workspace.routingRefreshFailures == nil {
		s.workspace.routingRefreshFailures = make(map[string]uint64)
	}
	s.workspace.routingRefreshFailures[previous.ID] = work.epoch
	emitResourceDefinition("configuration", previous.ID, previous.Revision)
}

// refreshCommit plans the policy and rule-set delta of a refresh. The planning
// itself lives in the application layer; this method only loads the stored
// state and maps a rejection onto a problem.
func (s *ConfigService) refreshCommit(ctx context.Context, previous resources.Configuration, assembled assembledMihomoImport) (sqlite.ConfigurationRefreshCommit, *Problem) {
	commit := sqlite.ConfigurationRefreshCommit{
		Configuration:     assembled.Configuration,
		PrevConfiguration: &previous,
		SaveRuleSets:      assembled.RuleSets,
		PrevRuleSets:      assembled.PrevRuleSets,
	}
	w := s.workspace.workspace
	existingSets, err := w.RuleSets(ctx)
	if err != nil {
		return commit, refreshReadProblem()
	}
	routing, err := w.RoutingPolicies(ctx)
	if err != nil {
		return commit, refreshReadProblem()
	}
	dns, err := w.DnsPolicies(ctx)
	if err != nil {
		return commit, refreshReadProblem()
	}
	plan, err := configurations.PlanRefresh(configurations.SubscriptionRefresh{
		Previous:            previous,
		Configuration:       assembled.Configuration,
		Origin:              assembled.Origin,
		IncomingRules:       assembled.IncomingSubRules,
		BindingMap:          assembled.BindingMap,
		IncomingDNS:         assembled.IncomingSubDNS,
		IncomingDNSDeclared: assembled.IncomingSubDNSDeclared,
		RuleSets:            assembled.RuleSets,
		DeleteRuleSetIDs:    assembled.DeleteRuleSetIDs,
	}, existingSets, routing, dns, timestamp())
	if err != nil {
		return commit, mapApplicationError[resources.Configuration](err, refreshFailures).Error
	}
	commit.RoutingPolicy, commit.PrevRoutingPolicy = plan.RoutingPolicy, plan.PreviousRoutingPolicy
	for _, update := range plan.DependentRouting {
		commit.DependentRouting = append(commit.DependentRouting, sqlite.RoutingPolicyUpdate(update))
	}
	commit.DnsPolicy, commit.PrevDnsPolicy = plan.DnsPolicy, plan.PreviousDnsPolicy
	commit.DeleteRuleSetIDs = plan.DeleteRuleSetIDs
	return commit, nil
}

// refreshFailures names how a refresh reports a failure that crossed the
// application layer: a planning rejection keeps its field issues, and anything
// else is a refresh that could not be planned.
var refreshFailures = readFailures{failed: spec("REFRESH_FAILED", "err.configurations.refreshFailed")}

// refreshReadProblem reports a stored state the refresh could not read.
func refreshReadProblem() *Problem {
	return problemKey[resources.Configuration]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed", nil).Error
}

// emitRefreshDefinitions announces every resource a committed refresh touched.
func emitRefreshDefinitions(commit sqlite.ConfigurationRefreshCommit, saved resources.Configuration) {
	for _, set := range commit.SaveRuleSets {
		emitResourceDefinition("rule_set", set.ID, saved.Revision)
	}
	for _, setID := range commit.DeleteRuleSetIDs {
		emitResourceDefinition("rule_set", setID, saved.Revision)
	}
	if commit.RoutingPolicy != nil {
		emitResourceDefinition("routing_policy", commit.RoutingPolicy.ID, saved.Revision)
	}
	for _, update := range commit.DependentRouting {
		emitResourceDefinition("routing_policy", update.Policy.ID, saved.Revision)
	}
	if commit.DnsPolicy != nil {
		emitResourceDefinition("dns_policy", commit.DnsPolicy.ID, saved.Revision)
	}
	emitResourceDefinition("configuration", saved.ID, saved.Revision)
}

func (s *ConfigService) RefreshConfiguration(ctx context.Context, request ConfigurationRefreshRequest) Result[resources.Configuration] {
	current, work, issue := s.beginConfigurationRefresh(ctx, request.ConfigID, "")
	if issue != nil {
		return Result[resources.Configuration]{Error: issue}
	}
	defer s.endConfigurationRefresh(request.ConfigID, work)
	return s.refreshConfiguration(ctx, current, work)
}

func (s *ConfigService) refreshConfiguration(ctx context.Context, current *resources.Configuration, work *configurationRefresh) Result[resources.Configuration] {
	return s.refreshRestoring(ctx, current, current, work, resources.Ref{}, "")
}

func (s *ConfigService) refreshRestoring(ctx context.Context, previous, current *resources.Configuration, work *configurationRefresh, restored resources.Ref, sourceID resources.SourceID) Result[resources.Configuration] {
	var assembled assembledMihomoImport
	var problem *Problem
	if sourceID == "" {
		assembled, problem = loadConfigurationRefresh(current, work)
	} else {
		var next resources.Configuration
		next, problem = loadOwnedSourceRefresh(current, work, sourceID)
		assembled = assembledMihomoImport{Configuration: next}
	}
	if problem != nil {
		if sourceID == "" {
			s.recordRoutingRefreshFailure(previous, work)
		}
		return Result[resources.Configuration]{Error: problem}
	}
	if restored.ID != "" {
		found := liveConfigurationRef(assembled.Configuration, restored)
		if !found && restored.Kind == "rule_set" {
			found = slices.ContainsFunc(assembled.RuleSets, func(set resources.RuleSet) bool { return set.ID == restored.ID }) ||
				work.ruleSets[restored.ID].ID != ""
		}
		if !found {
			return invalidConfigurationChange("UPSTREAM_OBJECT_NOT_FOUND")
		}
	}
	return s.finishConfigurationRefresh(ctx, previous, assembled, work)
}

func liveConfigurationRef(config resources.Configuration, ref resources.Ref) bool {
	return configurations.LiveRef(config, ref)
}

func loadConfigurationRefresh(current *resources.Configuration, work *configurationRefresh) (assembledMihomoImport, *Problem) {
	failure := func(code, key string) (assembledMihomoImport, *Problem) {
		return assembledMihomoImport{}, problemKey[struct{}](code, key, nil).Error
	}
	origin := current.Snapshot.Origin
	if origin == nil || origin.URL == "" {
		return failure("SOURCE_NOT_REMOTE", "err.configurations.notRemote")
	}
	fetcher := sourceinput.NewFetcher()
	fetch := func(ctx context.Context, profile sourceinput.RequestProfile) ([]byte, string) {
		return fetcher.FetchRaw(ctx, work.key, profile)
	}
	raw, code := fetch(work.ctx, sourceinput.RequestProfile{
		URL: origin.URL, UserAgent: origin.UserAgent, Accept: origin.Accept, Authorization: origin.Authorization,
	})
	defer clear(raw)
	if code != "" {
		return assembledMihomoImport{}, configurationImportFailure[struct{}](&sourceinput.MihomoIssue{Code: code, Path: "url"}).Error
	}
	kept := make(map[string][]byte)
	for _, item := range current.Snapshot.Sources {
		if item.UpstreamKey != "" && (!item.Managed || item.Suppressed) {
			kept[item.UpstreamKey] = item.Raw
		}
	}
	draft, problem := sourceinput.ImportMihomoWithProviders(work.ctx, raw, fetch, func(key string) ([]byte, bool) {
		raw, ok := kept[key]
		return raw, ok
	})
	if problem != nil {
		return assembledMihomoImport{}, configurationImportFailure[struct{}](problem).Error
	}
	nextOrigin := *origin
	nextOrigin.Raw = slices.Clone(raw)
	assembled, _, err := assembleMihomo(draft, current.Name, &nextOrigin, work.key, current, work.ruleSets)
	if err != nil {
		return failure("REFRESH_FAILED", "err.configurations.refreshFailed")
	}
	merged, err := resources.MergeUpstreamDefinitions(*current, assembled.Configuration, timestamp())
	if err != nil {
		return failure("REFRESH_FAILED", "err.configurations.refreshFailed")
	}
	assembled.Configuration = merged
	return assembled, nil
}

func (s *ConfigService) RefreshSource(ctx context.Context, request ConfigurationRefreshRequest) Result[resources.Configuration] {
	if request.SourceID == "" {
		return invalidConfigurationChange("INVALID_INPUT")
	}
	current, work, issue := s.beginConfigurationRefresh(ctx, request.ConfigID, "")
	if issue != nil {
		return Result[resources.Configuration]{Error: issue}
	}
	defer s.endConfigurationRefresh(request.ConfigID, work)
	return s.refreshOwnedSource(ctx, current, work, resources.SourceID(request.SourceID))
}

func (s *ConfigService) refreshOwnedSource(ctx context.Context, current *resources.Configuration, work *configurationRefresh, id resources.SourceID) Result[resources.Configuration] {
	return s.refreshRestoring(ctx, current, current, work, resources.Ref{}, id)
}

func loadOwnedSourceRefresh(current *resources.Configuration, work *configurationRefresh, id resources.SourceID) (resources.Configuration, *Problem) {
	index := current.Snapshot.SourceIndex(id)
	if index < 0 {
		return resources.Configuration{}, configurationConflict[struct{}]("OBJECT_OUT_OF_SCOPE", current.Revision).Error
	}
	prior := current.Snapshot.Sources[index]
	if prior.URL == "" || prior.Missing || prior.Suppressed {
		return resources.Configuration{}, problemKey[struct{}]("SOURCE_NOT_REMOTE", "err.configurations.notRemote", nil).Error
	}
	raw, code := sourceinput.NewFetcher().FetchRaw(work.ctx, work.key, sourceinput.RequestProfile{
		URL: prior.URL, UserAgent: prior.UserAgent, Accept: prior.Accept, Authorization: prior.Authorization,
	})
	defer clear(raw)
	if code != "" {
		return resources.Configuration{}, configurationImportFailure[struct{}](&sourceinput.MihomoIssue{Code: code, Path: "source.url"}).Error
	}
	nodes, problem := sourceinput.ParseMihomoProvider(raw)
	if problem != nil {
		return resources.Configuration{}, configurationImportFailure[struct{}](problem).Error
	}
	incoming, err := ownedSource(sourceinput.MihomoSource{
		Name: prior.Name, UpstreamKey: prior.UpstreamKey, RefreshSeconds: prior.RefreshSeconds,
		Profile: sourceinput.RequestProfile{URL: prior.URL, UserAgent: prior.UserAgent, Accept: prior.Accept, Authorization: prior.Authorization},
		Raw:     slices.Clone(raw), Nodes: nodes,
	}, work.key, true)
	if err != nil {
		return resources.Configuration{}, problemKey[struct{}]("REFRESH_FAILED", "err.configurations.refreshFailed", nil).Error
	}
	incoming.Managed = prior.Managed
	resolved, _, err := resources.ReconcileOwnedSource(prior, incoming, allocateConfigurationID)
	if err != nil {
		return resources.Configuration{}, problemKey[struct{}]("REFRESH_FAILED", "err.configurations.refreshFailed", nil).Error
	}
	next := *current
	snapshot := *current.Snapshot
	next.Snapshot = &snapshot
	snapshot.Sources = slices.Clone(snapshot.Sources)
	snapshot.Sources[index] = resolved
	next.InvalidateMembers(timestamp())
	return next, nil
}

func missingOwnedRefs(catalog resources.WorkspaceCatalog) map[resources.Ref]bool {
	missing := make(map[resources.Ref]bool)
	for id, item := range catalog.Identities {
		if !item.Missing {
			continue
		}
		kind := item.Kind
		if kind == "proxy_node" {
			kind = "node"
		}
		missing[resources.Ref{Kind: kind, ID: id}] = true
	}
	return missing
}
