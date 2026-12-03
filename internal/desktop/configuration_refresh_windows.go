package desktop

import (
	"context"
	"slices"

	"relayloom/internal/adapters/sourceinput"
	"relayloom/internal/domain/resources"
)

type ConfigurationRefreshRequest struct {
	ConfigID string `json:"configId"`
	SourceID string `json:"sourceId,omitempty"`
}

type configurationRefresh struct {
	ctx    context.Context
	cancel context.CancelFunc
	epoch  uint64
	key    []byte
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
func (s *ConfigService) editableConfiguration(ctx context.Context, id, revision string) (*resources.Configuration, *Problem) {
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
	if current.Snapshot == nil {
		return nil, configurationConflict[struct{}]("OBJECT_OUT_OF_SCOPE", current.Revision).Error
	}
	return current, nil
}

func (s *ConfigService) beginConfigurationRefresh(ctx context.Context, id, revision string) (*resources.Configuration, *configurationRefresh, *Problem) {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	current, issue := s.editableConfiguration(ctx, id, revision)
	if issue != nil {
		return nil, nil, issue
	}
	key, err := s.workspace.workspace.SourceRequestKey(ctx)
	if err != nil {
		return nil, nil, problemKey[struct{}]("WORKSPACE_UNAVAILABLE", "err.configurations.workspaceUnavailable", nil).Error
	}
	operationContext, cancel := context.WithCancel(ctx)
	work := &configurationRefresh{ctx: operationContext, cancel: cancel, epoch: s.workspace.generation, key: key}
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

func (s *ConfigService) finishConfigurationRefresh(ctx context.Context, previous *resources.Configuration, next resources.Configuration, work *configurationRefresh) Result[resources.Configuration] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	if work.epoch != s.workspace.generation || s.refreshingConfigs[previous.ID] != work {
		return configurationConflict[resources.Configuration]("WORKSPACE_CHANGED", "")
	}
	if work.ctx.Err() != nil {
		return problemKey[resources.Configuration]("SOURCE_REQUEST_CANCELLED", "err.sourcerefresh.sourceRequestCancelled", nil)
	}
	return s.persist(ctx, next, previous)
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
	var next resources.Configuration
	var problem *Problem
	if sourceID == "" {
		next, problem = loadConfigurationRefresh(current, work)
	} else {
		next, problem = loadOwnedSourceRefresh(current, work, sourceID)
	}
	if problem != nil {
		return Result[resources.Configuration]{Error: problem}
	}
	if restored.ID != "" && !liveConfigurationRef(next, restored) {
		return invalidConfigurationChange("UPSTREAM_OBJECT_NOT_FOUND")
	}
	return s.finishConfigurationRefresh(ctx, previous, next, work)
}

func liveConfigurationRef(config resources.Configuration, ref resources.Ref) bool {
	switch ref.Kind {
	case "group":
		return slices.ContainsFunc(config.Groups, func(item resources.Group) bool { return item.ID == ref.ID })
	case "rule_set":
		return slices.ContainsFunc(config.RuleSets, func(item resources.RuleSet) bool { return item.ID == ref.ID })
	default:
		item, ok := config.Snapshot.Catalog().Identities[ref.ID]
		return ok && !item.Missing
	}
}

func loadConfigurationRefresh(current *resources.Configuration, work *configurationRefresh) (resources.Configuration, *Problem) {
	failure := func(code, key string) (resources.Configuration, *Problem) {
		return resources.Configuration{}, problemKey[struct{}](code, key, nil).Error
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
		return resources.Configuration{}, configurationImportFailure[struct{}](&sourceinput.MihomoIssue{Code: code, Path: "url"}).Error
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
		return resources.Configuration{}, configurationImportFailure[struct{}](problem).Error
	}
	nextOrigin := *origin
	nextOrigin.Raw = slices.Clone(raw)
	incoming, _, err := assembleMihomo(draft, current.Name, &nextOrigin, work.key, current)
	if err != nil {
		return failure("REFRESH_FAILED", "err.configurations.refreshFailed")
	}
	next, err := resources.MergeUpstreamDefinitions(*current, incoming, timestamp())
	if err != nil {
		return failure("REFRESH_FAILED", "err.configurations.refreshFailed")
	}
	return next, nil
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
	resources.InvalidateConfigurationMembers(&next, timestamp())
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
