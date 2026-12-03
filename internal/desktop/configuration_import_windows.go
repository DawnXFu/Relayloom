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
	var raw []byte
	if url != "" {
		var code string
		raw, code = fetch(ctx, sourceinput.RequestProfile{URL: url})
		if code != "" {
			return configurationImportFailure[ConfigurationImportResult](&sourceinput.MihomoIssue{Code: code, Path: "url"})
		}
	} else {
		raw, err = s.importFiles.Consume(request.FileHandle, configurationImportPurpose)
		if err != nil {
			return problemKey[ConfigurationImportResult]("FILE_INPUT_INVALID", "err.sources.fileInputInvalid", nil)
		}
	}
	defer clear(raw)
	draft, issue := sourceinput.ImportMihomo(ctx, raw, fetch)
	if issue != nil {
		return configurationImportFailure[ConfigurationImportResult](issue)
	}
	origin := &resources.InputOrigin{ID: resources.OriginID(uuid.NewString()), URL: url, Raw: raw}
	config, _, err := assembleMihomo(draft, name, origin, key, nil)
	if err != nil {
		return problemKey[ConfigurationImportResult]("INTERNAL_ERROR", "err.configurations.internalError", nil)
	}
	catalog := config.Snapshot.Catalog()
	if code := resources.ValidateConfiguration(catalog, config, nil); code != "" {
		if code != "INVALID_BINDING" || len(resources.ExpandScope(catalog, config).Empty) == 0 {
			return configurationImportFailure[ConfigurationImportResult](&sourceinput.MihomoIssue{Code: code, Path: "configuration"})
		}
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	if epoch != s.workspace.generation {
		return configurationConflict[ConfigurationImportResult]("WORKSPACE_CHANGED", "")
	}
	saved := s.persist(ctx, config, nil)
	if !saved.OK {
		return Result[ConfigurationImportResult]{Error: saved.Error}
	}
	result := ConfigurationImportResult{Configuration: *saved.Data, SourceCount: len(config.Snapshot.Sources), Issues: []FieldIssue{}}
	for _, item := range config.Snapshot.Sources {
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
	if code := resources.ValidateConfiguration(private.Catalog(), next, current); code != "" {
		result := invalidConfigurationChange(code)
		return Result[ConfigurationResourceResult]{Error: result.Error}
	}
	saved := s.finishConfigurationRefresh(ctx, current, next, work)
	if !saved.OK {
		return Result[ConfigurationResourceResult]{Error: saved.Error}
	}
	return success(ConfigurationResourceResult{ID: string(item.ID), Revision: saved.Data.Revision})
}

func (s *ConfigService) ImportRuleSet(ctx context.Context, request ConfigurationResourceImport) Result[ConfigurationResourceResult] {
	if request.ExpectedRevision == "" || request.URL != "" || len(request.Text) > maxImportSize {
		return problemKey[ConfigurationResourceResult]("INVALID_INPUT", "err.configurations.invalidInput", nil)
	}
	atoms, err := resources.ParseRuleFile(request.Text)
	if err != nil {
		return configurationImportFailure[ConfigurationResourceResult](&sourceinput.MihomoIssue{Code: "INVALID_RULE_FILE", Path: "text"})
	}
	item := resources.RuleSet{ID: uuid.NewString(), Name: strings.TrimSpace(request.Name), SourceKind: "file", Atoms: atoms}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	current, failed := s.editableConfiguration(ctx, request.ConfigID, request.ExpectedRevision)
	if failed != nil {
		return Result[ConfigurationResourceResult]{Error: failed}
	}
	next := *current
	next.RuleSets = append(slices.Clone(next.RuleSets), item)
	saved := s.saveOwnedConfiguration(ctx, next, current)
	if !saved.OK {
		return Result[ConfigurationResourceResult]{Error: saved.Error}
	}
	return success(ConfigurationResourceResult{ID: item.ID, Revision: saved.Data.Revision})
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
