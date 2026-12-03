package desktop

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/domain/resources"
	"relayloom/locales"
)

type RulePackPreview struct {
	Cancelled bool                `json:"cancelled"`
	Pack      *resources.RulePack `json:"pack,omitempty"`
}

type RulePackCommitRequest struct {
	ConfigID        string              `json:"configId"`
	ExpectedRevision string              `json:"expectedRevision,omitempty"`
	BuiltinPackID   string              `json:"builtinPackId,omitempty"`
	Pack            *resources.RulePack `json:"pack,omitempty"`
	SelectedSetKeys []string            `json:"selectedSetKeys,omitempty"`
	DuplicateMode   string              `json:"duplicateMode,omitempty"`
}

type RulePackCommitResult struct {
	SetIDs         []string `json:"setIds"`
	DuplicateNames []string `json:"duplicateNames"`
}

type RulePackExportRequest struct {
	ConfigID   string                 `json:"configId"`
	RuleSetIDs []string               `json:"ruleSetIds"`
	PackMeta   resources.RulePackMeta `json:"packMeta"`
}

type RulePackExport struct {
	Cancelled bool   `json:"cancelled"`
	JSON      string `json:"json,omitempty"`
}

func localizedBuiltinPacks() []resources.RulePack {
	packs := resources.BuiltinRulePacks()
	locale := locales.Active()
	for i := range packs {
		pack := &packs[i]
		pack.Pack.Name = locales.Translate(locale, pack.Pack.Name, nil)
		pack.Pack.Description = locales.Translate(locale, pack.Pack.Description, nil)
		for j := range pack.RuleSets {
			pack.RuleSets[j].Name = locales.Translate(locale, pack.RuleSets[j].Name, nil)
		}
	}
	return packs
}

func (s *ConfigService) ListBuiltinPacks() Result[[]resources.RulePack] {
	return success(localizedBuiltinPacks())
}

func (s *ConfigService) PreviewImportPackJSON(jsonText string) Result[RulePackPreview] {
	if len(jsonText) > resources.MaxRulePackBytes {
		return problemKey[RulePackPreview]("INVALID_INPUT", "err.packs.invalidInput", nil)
	}
	if !utf8.ValidString(jsonText) {
		return problemKey[RulePackPreview]("INVALID_INPUT", "err.packs.invalidInput2", nil)
	}
	decoder := json.NewDecoder(strings.NewReader(jsonText))
	decoder.DisallowUnknownFields()
	var pack resources.RulePack
	if err := decoder.Decode(&pack); err != nil {
		return problemKey[RulePackPreview]("INVALID_INPUT", "err.packs.invalidInput3", nil)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return problemKey[RulePackPreview]("INVALID_INPUT", "err.packs.invalidInput4", nil)
	}
	if code := resources.ValidateRulePack(pack); code != "" {
		return problemKey[RulePackPreview](code, "err.packs.code", nil)
	}
	return success(RulePackPreview{Pack: &pack})
}

func (s *ConfigService) PreviewImportPackFromFile() Result[RulePackPreview] {
	path, err := application.Get().Dialog.OpenFile().CanChooseFiles(true).CanChooseDirectories(false).
		AddFilter(locales.T("dialog.importPack", nil), "*.rlpack.json;*.json").PromptForSingleSelection()
	if err != nil {
		return problemKey[RulePackPreview]("FILE_DIALOG_FAILED", "err.packs.fileDialogFailed", nil)
	}
	if path == "" {
		return success(RulePackPreview{Cancelled: true})
	}
	file, err := os.Open(path)
	if err != nil {
		return problemKey[RulePackPreview]("FILE_INPUT_INVALID", "err.packs.fileInputInvalid", nil)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, resources.MaxRulePackBytes+1))
	if err != nil || len(data) > resources.MaxRulePackBytes {
		clear(data)
		return problemKey[RulePackPreview]("INVALID_INPUT", "err.packs.invalidInput5", nil)
	}
	defer clear(data)
	return s.PreviewImportPackJSON(string(data))
}

func (s *ConfigService) CommitImportPack(ctx context.Context, request RulePackCommitRequest) Result[RulePackCommitResult] {
	if !validUUID(request.ConfigID) || (request.DuplicateMode != "" && request.DuplicateMode != "skip" && request.DuplicateMode != "copy") {
		return problemKey[RulePackCommitResult]("INVALID_INPUT", "err.packs.invalidSelection", nil)
	}
	items, code := selectedPackSets(request)
	if code != "" {
		return problemKey[RulePackCommitResult](code, "err.packs.invalidSelection", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	config, err := s.configuration(ctx, request.ConfigID)
	if err != nil || config == nil {
		return problemKey[RulePackCommitResult]("NOT_FOUND", "err.configurations.notFound", nil)
	}
	if s.refreshingConfigs[config.ID] != nil {
		return configurationConflict[RulePackCommitResult]("CONFIGURATION_UPDATING", config.Revision)
	}
	if request.ExpectedRevision != "" && config.Revision != request.ExpectedRevision {
		return configurationConflict[RulePackCommitResult]("REVISION_CONFLICT", config.Revision)
	}
	names := make(map[string]bool, len(config.RuleSets))
	for _, set := range config.RuleSets {
		names[set.Name] = true
	}

	result := RulePackCommitResult{SetIDs: []string{}, DuplicateNames: []string{}}
	if request.DuplicateMode == "" {
		for _, item := range items {
			name := strings.TrimSpace(item.Name)
			if names[name] && !slices.Contains(result.DuplicateNames, name) {
				result.DuplicateNames = append(result.DuplicateNames, name)
			}
		}
		if len(result.DuplicateNames) > 0 {
			return success(result)
		}
	}
	sets := make([]resources.RuleSet, 0, len(items))
	for _, item := range items {
		set := item.RuleSet()
		set.Name = strings.TrimSpace(set.Name)
		if request.DuplicateMode == "skip" && names[set.Name] {
			continue
		}
		id, err := uuid.NewRandom()
		if err != nil {
			return problemKey[RulePackCommitResult]("INTERNAL_ERROR", "err.rules.internalError", nil)
		}
		set.ID = id.String()
		sets = append(sets, set)
	}
	if len(sets) == 0 {
		return success(result)
	}
	next := *config
	next.RuleSets = append(slices.Clone(config.RuleSets), sets...)
	catalog, err := s.configurationCatalog(ctx, next)
	if err != nil {
		return problemKey[RulePackCommitResult]("RESOURCE_READ_FAILED", "err.packs.resourceReadFailed", nil)
	}
	if code := resources.ValidateConfiguration(catalog, next, config); code != "" {
		return problemKey[RulePackCommitResult](code, "err.packs.code", nil)
	}
	saved, err := s.workspace.workspace.SaveConfiguration(ctx, next, config)
	if err != nil {
		return problemKey[RulePackCommitResult]("RESOURCE_SAVE_FAILED", "err.packs.resourceSaveFailed", nil)
	}
	emitResourceDefinition("configuration", saved.ID, saved.Revision)
	for _, set := range sets {
		result.SetIDs = append(result.SetIDs, set.ID)
	}
	return success(result)
}

func selectedPackSets(request RulePackCommitRequest) ([]resources.RulePackSet, string) {
	if request.BuiltinPackID != "" {
		if request.Pack != nil || len(request.SelectedSetKeys) != 0 {
			return nil, "INVALID_INPUT"
		}
		for _, pack := range localizedBuiltinPacks() {
			if pack.Pack.ID == request.BuiltinPackID {
				return pack.RuleSets, resources.ValidateRulePack(pack)
			}
		}
		return nil, "NOT_FOUND"
	}
	if request.Pack == nil || len(request.SelectedSetKeys) == 0 || len(request.SelectedSetKeys) > resources.MaxRulePackSets {
		return nil, "INVALID_INPUT"
	}
	pack := *request.Pack
	if code := resources.ValidateRulePack(pack); code != "" {
		return nil, code
	}
	data, err := json.Marshal(pack)
	if err != nil || len(data) > resources.MaxRulePackBytes {
		return nil, "INVALID_INPUT"
	}
	selected := make(map[string]bool, len(request.SelectedSetKeys))
	for _, key := range request.SelectedSetKeys {
		selected[key] = true
	}
	items := make([]resources.RulePackSet, 0, len(selected))
	for _, item := range pack.RuleSets {
		if selected[item.Key] {
			items = append(items, item)
		}
	}
	if len(items) != len(selected) {
		return nil, "INVALID_REFERENCE"
	}
	return items, ""
}

func (s *ConfigService) ExportRulePack(ctx context.Context, request RulePackExportRequest) Result[RulePackExport] {
	if !validUUID(request.ConfigID) {
		return problemKey[RulePackExport]("INVALID_INPUT", "err.packs.invalidExport", nil)
	}
	s.workspace.mu.Lock()
	config, err := s.configuration(ctx, request.ConfigID)
	s.workspace.mu.Unlock()
	if err != nil || config == nil {
		return problemKey[RulePackExport]("NOT_FOUND", "err.configurations.notFound", nil)
	}
	sets := make(map[string]resources.RuleSet, len(config.RuleSets))
	for _, rs := range config.RuleSets {
		sets[rs.ID] = rs
	}
	pack, code := buildRulePack(sets, request)
	if code != "" {
		return problemKey[RulePackExport](code, "err.packs.invalidExport", nil)
	}
	data, err := json.Marshal(pack)
	if err != nil {
		return problemKey[RulePackExport]("EXPORT_FAILED", "err.packs.exportFailed", nil)
	}
	if len(data) > resources.MaxRulePackBytes {
		return problemKey[RulePackExport]("INVALID_INPUT", "err.packs.invalidInput", nil)
	}
	if application.Get() == nil {
		return success(RulePackExport{JSON: string(data)})
	}
	name := strings.TrimSpace(pack.Pack.ID) + ".rlpack.json"
	path, err := application.Get().Dialog.SaveFile().SetFilename(name).
		AddFilter(locales.T("dialog.exportPack", nil), "*.rlpack.json").PromptForSingleSelection()
	if err != nil {
		return problemKey[RulePackExport]("FILE_DIALOG_FAILED", "err.packs.fileDialogFailed2", nil)
	}
	if path == "" {
		return success(RulePackExport{Cancelled: true})
	}
	if !strings.HasSuffix(strings.ToLower(path), ".json") {
		path += ".rlpack.json"
	}
	if err := writeArtifact(path, data); err != nil {
		return problemKey[RulePackExport]("EXPORT_FAILED", "err.packs.exportFailed2", nil)
	}
	return success(RulePackExport{})
}

func buildRulePack(sets map[string]resources.RuleSet, request RulePackExportRequest) (resources.RulePack, string) {
	if len(request.RuleSetIDs) == 0 || len(request.RuleSetIDs) > resources.MaxRulePackSets {
		return resources.RulePack{}, "INVALID_INPUT"
	}
	meta := request.PackMeta
	if meta.ID == "" {
		id, err := uuid.NewRandom()
		if err != nil {
			return resources.RulePack{}, "INTERNAL_ERROR"
		}
		meta.ID = "export-" + id.String()
	}
	if meta.Region == "" {
		meta.Region = "custom"
	}
	if strings.TrimSpace(meta.Name) == "" {
		meta.Name = locales.T("pack.exportName", nil)
	}
	if strings.TrimSpace(meta.Description) == "" {
		meta.Description = locales.T("pack.exportDescription", nil)
	}
	pack := resources.RulePack{SchemaVersion: resources.RulePackSchemaVersion, Pack: meta}
	seen := make(map[string]bool, len(request.RuleSetIDs))
	for _, id := range request.RuleSetIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		set, found := sets[id]
		if !found {
			return resources.RulePack{}, "INVALID_REFERENCE"
		}
		pack.RuleSets = append(pack.RuleSets, resources.RulePackSet{
			Key: "set-" + strconv.Itoa(len(pack.RuleSets)+1), Name: set.Name, Atoms: set.Atoms,
			Remote: set.Remote, RemoteVariants: set.RemoteVariants, Geo: set.Geo,
		})
	}
	if notice := resources.OfflineAtomNotice(pack.RuleSets); notice != "" {
		if pack.Pack.License == "" {
			pack.Pack.License = resources.OfflineDomainsAttribution
		}
		pack.Pack.Description += "\n\n" + notice
	}
	return pack, resources.ValidateRulePack(pack)
}
