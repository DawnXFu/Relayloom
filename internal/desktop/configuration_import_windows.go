package desktop

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/adapters/sourceinput"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
	"relayloom/internal/infrastructure/sqlite"
	"relayloom/locales"
)

const configurationImportPurpose = "configuration-import"

type ConfigurationImportRequest struct {
	Name       string `json:"name"`
	URL        string `json:"url,omitempty"`
	FileHandle string `json:"fileHandle,omitempty"`
}

type ConfigurationImportResult struct {
	Configuration resources.Configuration `json:"configuration"`
	SourceCount   int                     `json:"sourceCount"`
	NodeCount     int                     `json:"nodeCount"`
	Issues        []FieldIssue            `json:"issues"`
}

type ConfigurationResourceImport struct {
	ConfigID         string `json:"configId"`
	ExpectedRevision string `json:"expectedRevision"`
	Name             string `json:"name"`
	Text             string `json:"text,omitempty"`
	URL              string `json:"url,omitempty"`
}

type ConfigurationResourceResult struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
}

func (s *ConfigService) PickConfigurationFile() Result[PickedImportFile] {
	path, err := application.Get().Dialog.OpenFile().CanChooseFiles(true).CanChooseDirectories(false).
		AddFilter(locales.T("dialog.importSource", nil), "*.yaml;*.yml").PromptForSingleSelection()
	if err != nil {
		return problemKey[PickedImportFile]("FILE_DIALOG_FAILED", "err.sources.fileDialogFailed", nil)
	}
	if path == "" {
		return success(PickedImportFile{Cancelled: true})
	}
	handle, err := s.importFiles.AddSelection(path, configurationImportPurpose)
	if err != nil {
		return problemKey[PickedImportFile]("FILE_INPUT_INVALID", "err.sources.fileInputInvalid", nil)
	}
	return success(PickedImportFile{Handle: handle})
}

func (s *ConfigService) ImportConfiguration(ctx context.Context, request ConfigurationImportRequest) Result[ConfigurationImportResult] {
	name, url := strings.TrimSpace(request.Name), strings.TrimSpace(request.URL)
	if !validSourceName(name) || (url == "") == (request.FileHandle == "") {
		return problemKey[ConfigurationImportResult]("INVALID_INPUT", "err.configurations.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	epoch := s.workspace.generation
	key, err := s.workspace.workspace.SourceRequestKey(ctx)
	s.workspace.mu.Unlock()
	if err != nil {
		return problemKey[ConfigurationImportResult]("WORKSPACE_UNAVAILABLE", "err.configurations.workspaceUnavailable", nil)
	}
	defer clear(key)
	fetcher := sourceinput.NewFetcher()
	fetch := func(ctx context.Context, profile sourceinput.RequestProfile) ([]byte, string) {
		return fetcher.FetchRaw(ctx, key, profile)
	}
	raw, issue, problem := s.readConfigurationImport(ctx, url, request.FileHandle, fetch)
	if problem != nil {
		return Result[ConfigurationImportResult]{Error: problem}
	}
	if issue != nil {
		return configurationImportFailure[ConfigurationImportResult](issue)
	}
	defer clear(raw)
	draft, issue := sourceinput.ImportMihomo(ctx, raw, fetch)
	if issue != nil {
		return configurationImportFailure[ConfigurationImportResult](issue)
	}
	origin := &resources.InputOrigin{ID: resources.OriginID(uuid.NewString()), URL: url, Raw: raw}
	assembled, _, err := assembleMihomo(draft, name, origin, key, nil, nil)
	if err != nil {
		return problemKey[ConfigurationImportResult]("INTERNAL_ERROR", "err.configurations.internalError", nil)
	}
	if issue := validateImportedConfiguration(assembled); issue != nil {
		return configurationImportFailure[ConfigurationImportResult](issue)
	}
	return s.commitConfigurationImport(ctx, epoch, assembled, draft)
}

// readConfigurationImport loads the profile text from the URL or the picked
// file handle. A remote profile reports its fetch code as a diagnostic issue,
// while a spent picker handle is a request-level failure.
func (s *ConfigService) readConfigurationImport(ctx context.Context, url, handle string, fetch func(context.Context, sourceinput.RequestProfile) ([]byte, string)) ([]byte, *sourceinput.MihomoIssue, *Problem) {
	if url != "" {
		raw, code := fetch(ctx, sourceinput.RequestProfile{URL: url})
		if code != "" {
			return nil, &sourceinput.MihomoIssue{Code: code, Path: "url"}, nil
		}
		return raw, nil, nil
	}
	raw, err := s.importFiles.Consume(handle, configurationImportPurpose)
	if err != nil {
		return nil, nil, problemKey[ConfigurationImportResult]("FILE_INPUT_INVALID", "err.sources.fileInputInvalid", nil).Error
	}
	return raw, nil, nil
}

// validateImportedConfiguration checks the assembled objects before anything is
// stored, reporting the first object that cannot be saved.
func validateImportedConfiguration(assembled assembledMihomoImport) *sourceinput.MihomoIssue {
	config := assembled.Configuration
	catalog := config.Snapshot.Catalog()
	if result := resources.ValidateConfiguration(catalog, config, resources.ConfigurationOptions{}); !result.OK() {
		if result.Code() != "INVALID_BINDING" || len(resources.ExpandScope(catalog, config).Empty) == 0 {
			return mihomoIssueFromResult(result, "configuration")
		}
	}
	ruleSets := make(map[string]resources.RuleSet, len(assembled.RuleSets))
	for _, set := range assembled.RuleSets {
		if result := resources.ValidateRuleSet(set); !result.OK() && result.Code() != "INVALID_BINDING" {
			return mihomoIssueFromResult(result, "rule-providers")
		}
		ruleSets[set.ID] = set
	}
	if assembled.RoutingPolicy != nil {
		if result := resources.ValidateRoutingPolicy(*assembled.RoutingPolicy, ruleSets, resources.RoutingPolicyOptions{}); !result.OK() {
			return mihomoIssueFromResult(result, "rules")
		}
	}
	if assembled.DnsPolicy != nil {
		if result := resources.ValidateDnsPolicy(*assembled.DnsPolicy, ruleSets, resources.DnsPolicyOptions{}); !result.OK() {
			return mihomoIssueFromResult(result, "dns")
		}
	}
	return nil
}

// commitConfigurationImport stores the validated import and announces every
// object it created.
func (s *ConfigService) commitConfigurationImport(ctx context.Context, epoch uint64, assembled assembledMihomoImport, draft sourceinput.MihomoDraft) Result[ConfigurationImportResult] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	if epoch != s.workspace.generation {
		return configurationConflict[ConfigurationImportResult]("WORKSPACE_CHANGED", "")
	}
	committed, err := s.workspace.workspace.CommitConfigurationImport(ctx, sqlite.ConfigurationImportCommit{
		Configuration: assembled.Configuration,
		RoutingPolicy: assembled.RoutingPolicy,
		DnsPolicy:     assembled.DnsPolicy,
		RuleSets:      assembled.RuleSets,
	})
	if err != nil {
		return problemKey[ConfigurationImportResult]("CONFIG_SAVE_FAILED", "err.configurations.configWriteFailed", nil)
	}
	for _, set := range committed.RuleSets {
		emitResourceDefinition("rule_set", set.ID, set.Revision)
	}
	if committed.RoutingPolicy != nil {
		emitResourceDefinition("routing_policy", committed.RoutingPolicy.ID, committed.RoutingPolicy.Revision)
	}
	if committed.DnsPolicy != nil {
		emitResourceDefinition("dns_policy", committed.DnsPolicy.ID, committed.DnsPolicy.Revision)
	}
	emitResourceDefinition("configuration", committed.Configuration.ID, committed.Configuration.Revision)
	result := ConfigurationImportResult{Configuration: committed.Configuration, SourceCount: len(committed.Configuration.Snapshot.Sources), Issues: []FieldIssue{}}
	for _, item := range committed.Configuration.Snapshot.Sources {
		result.NodeCount += len(item.Nodes)
	}
	for _, item := range draft.Issues {
		result.Issues = append(result.Issues, importFieldIssue(&item))
	}
	return success(result)
}

func configurationImportFailure[T any](issue *sourceinput.MihomoIssue) Result[T] {
	field := importFieldIssue(issue)
	result := problemKey[T](issue.Code, field.MessageKey, field.Params)
	result.Error.FieldIssues = []FieldIssue{field}
	return result
}

// mihomoIssueFromResult keeps the domain code and precise path of the first
// validation issue, falling back to the import section name when the domain
// issue carries no path of its own.
func mihomoIssueFromResult(result resources.ValidationResult, fallbackPath string) *sourceinput.MihomoIssue {
	issue, ok := result.First()
	if !ok {
		return &sourceinput.MihomoIssue{Code: "INVALID_INPUT", Path: fallbackPath}
	}
	path := issue.Path
	if path == "" {
		path = fallbackPath
	}
	return &sourceinput.MihomoIssue{Code: issue.Code, Path: path}
}

func importFieldIssue(issue *sourceinput.MihomoIssue) FieldIssue {
	params := map[string]string{"code": issue.Code}
	if issue.Provider != "" {
		params["provider"] = issue.Provider
		params["groups"] = strings.Join(issue.Groups, ", ")
		return fieldIssue(issue.Path, issue.Code, "err.configurations.providerField", params)
	}
	return fieldIssue(issue.Path, issue.Code, "err.configurations.importField", params)
}

func (s *ConfigService) ImportNodeLinks(ctx context.Context, request ConfigurationResourceImport) Result[ConfigurationResourceResult] {
	name := strings.TrimSpace(request.Name)
	if !validSourceName(name) || request.ExpectedRevision == "" || (request.Text == "") == (request.URL == "") || len(request.Text) > maxImportSize {
		return problemKey[ConfigurationResourceResult]("INVALID_INPUT", "err.configurations.invalidInput", nil)
	}
	current, work, failed := s.beginConfigurationRefresh(ctx, request.ConfigID, request.ExpectedRevision)
	if failed != nil {
		return Result[ConfigurationResourceResult]{Error: failed}
	}
	defer s.endConfigurationRefresh(request.ConfigID, work)
	raw := []byte(request.Text)
	defer func() { clear(raw) }()
	var nodes []sourceinput.MihomoNode
	var issue *sourceinput.MihomoIssue
	if request.URL != "" {
		request.URL = strings.TrimSpace(request.URL)
		var code string
		raw, code = sourceinput.NewFetcher().FetchRaw(work.ctx, work.key, sourceinput.RequestProfile{URL: request.URL})
		if code != "" {
			return configurationImportFailure[ConfigurationResourceResult](&sourceinput.MihomoIssue{Code: code, Path: "url"})
		}
		nodes, issue = sourceinput.ParseMihomoProvider(raw)
	} else {
		nodes, issue = sourceinput.ParseNodeLinks(raw)
	}
	if issue != nil {
		return configurationImportFailure[ConfigurationResourceResult](issue)
	}
	item, err := ownedSource(sourceinput.MihomoSource{Name: name, Profile: sourceinput.RequestProfile{URL: request.URL}, Raw: raw, Nodes: nodes}, work.key, request.URL != "")
	if err != nil {
		return problemKey[ConfigurationResourceResult]("INTERNAL_ERROR", "err.configurations.internalError", nil)
	}
	next := *current
	private := *current.Snapshot
	next.Snapshot = &private
	next.Snapshot.Sources = append(slices.Clone(private.Sources), item)
	next.Scope = append(slices.Clone(current.Scope), resources.Ref{Kind: "source", ID: string(item.ID)})
	if result := resources.ValidateConfiguration(private.Catalog(), next, resources.ConfigurationOptions{Previous: current}); !result.OK() {
		invalid := validationProblem[ConfigurationResourceResult](result)
		return Result[ConfigurationResourceResult]{Error: invalid.Error}
	}
	saved := s.finishConfigurationRefresh(ctx, current, assembledMihomoImport{Configuration: next}, work)
	if !saved.OK {
		return Result[ConfigurationResourceResult]{Error: saved.Error}
	}
	return success(ConfigurationResourceResult{ID: string(item.ID), Revision: saved.Data.Revision})
}

func (s *ConfigService) ImportRuleSet(ctx context.Context, request ConfigurationResourceImport) Result[ConfigurationResourceResult] {
	if request.URL != "" || len(request.Text) > maxImportSize {
		return problemKey[ConfigurationResourceResult]("INVALID_INPUT", "err.configurations.invalidInput", nil)
	}
	atoms, err := resources.ParseRuleFile(request.Text)
	if err != nil {
		return configurationImportFailure[ConfigurationResourceResult](&sourceinput.MihomoIssue{Code: "INVALID_RULE_FILE", Path: "text"})
	}
	item := resources.RuleSet{ID: uuid.NewString(), Name: strings.TrimSpace(request.Name), SourceKind: "file", Atoms: atoms}
	if result := resources.ValidateRuleSet(item); !result.OK() {
		return validationProblem[ConfigurationResourceResult](result)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	if request.ConfigID != "" {
		if request.ExpectedRevision == "" {
			return problemKey[ConfigurationResourceResult]("INVALID_INPUT", "err.configurations.invalidInput", nil)
		}
		if _, failed := s.editableConfiguration(ctx, request.ConfigID, request.ExpectedRevision, false); failed != nil {
			return Result[ConfigurationResourceResult]{Error: failed}
		}
	}
	saved, err := s.workspace.workspace.SaveRuleSet(ctx, item, nil)
	if err != nil {
		return problemKey[ConfigurationResourceResult]("CONFIG_SAVE_FAILED", "err.configurations.configWriteFailed", nil)
	}
	emitResourceDefinition("rule_set", saved.ID, saved.Revision)
	return success(ConfigurationResourceResult{ID: saved.ID, Revision: saved.Revision})
}

func ownedSource(draft sourceinput.MihomoSource, key []byte, managedNodes bool) (resources.OwnedSource, error) {
	item := resources.OwnedSource{
		ID: resources.SourceID(uuid.NewString()), Name: draft.Name, URL: draft.Profile.URL,
		UserAgent: draft.Profile.UserAgent, Accept: draft.Profile.Accept, Authorization: draft.Profile.Authorization,
		UpstreamKey: draft.UpstreamKey, Raw: draft.Raw, RefreshSeconds: draft.RefreshSeconds,
	}
	if item.URL != "" {
		item.LastRefresh = timestamp()
	}
	for _, node := range draft.Nodes {
		connection := *node.Record.Connection
		fingerprint, err := source.ConnectionFingerprint(key, connection)
		if err != nil {
			return resources.OwnedSource{}, err
		}
		item.Nodes = append(item.Nodes, resources.OwnedNode{
			ID: resources.NodeID(uuid.NewString()), DefinitionID: uuid.NewString(),
			Name: node.Record.Name, UpstreamKey: node.UpstreamKey, Fingerprint: fingerprint,
			Connection: connection, Managed: managedNodes,
		})
	}
	return item, nil
}
