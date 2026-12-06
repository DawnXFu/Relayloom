// Package packs owns rule-pack parsing, selection, preview and import/export
// orchestration. It depends on narrow ports so the desktop transport layer
// never needs to construct sibling services to complete a use case.
package packs

import (
	"context"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"relayloom/internal/domain/resources"
)

// Semantic error codes returned by pack use cases. The desktop layer maps
// them onto dictionary keys; this package never knows a message key.
const (
	CodeInvalidInput       = "PACK_INVALID_INPUT"
	CodeTooLarge           = "PACK_TOO_LARGE"
	CodeNotUTF8            = "PACK_NOT_UTF8"
	CodeMalformed          = "PACK_MALFORMED"
	CodeTrailingData       = "PACK_TRAILING_DATA"
	CodeInvalidSelection   = "PACK_INVALID_SELECTION"
	CodeNotFound           = "PACK_NOT_FOUND"
	CodeInvalidReference   = "PACK_INVALID_REFERENCE"
	CodeResourceReadFailed = "PACK_RESOURCE_READ_FAILED"
	CodeResourceSaveFailed = "PACK_RESOURCE_SAVE_FAILED"
	CodeInternalError      = "PACK_INTERNAL_ERROR"
	CodeInvalidExport      = "PACK_INVALID_EXPORT"
	CodeExportFailed       = "PACK_EXPORT_FAILED"
)

// Error is a use-case failure carrying a semantic code plus optional field
// details from domain validation.
type Error struct {
	Code       string
	Validation *resources.ValidationResult
}

func (e *Error) Error() string { return e.Code }

func code(value string) *Error { return &Error{Code: value} }

// RuleSetStore is the storage port a pack import/export needs.
type RuleSetStore interface {
	RuleSets(ctx context.Context) ([]resources.RuleSet, error)
	ImportRuleSets(ctx context.Context, sets []resources.RuleSet) ([]resources.RuleSet, error)
}

// BuiltinPacks supplies the localized builtin catalog for selection.
type BuiltinPacks func() []resources.RulePack

// NewID allocates a fresh identifier.
type NewID func() (string, error)

// Service is the single authority for rule-pack use cases.
type Service struct {
	store    RuleSetStore
	builtins BuiltinPacks
	newID    NewID
}

func NewService(store RuleSetStore, builtins BuiltinPacks, newID NewID) *Service {
	return &Service{store: store, builtins: builtins, newID: newID}
}

// CommitRequest selects what an import should create.
type CommitRequest struct {
	BuiltinPackID   string
	Pack            *resources.RulePack
	SelectedSetKeys []string
	DuplicateMode   string
}

// CommitResult reports the created sets and, without a duplicate mode, the
// names that already exist in the workspace.
type CommitResult struct {
	SetIDs         []string
	DuplicateNames []string
}

// Parse validates and decodes one rule-pack JSON document.
func Parse(jsonText string) (resources.RulePack, *Error) {
	if len(jsonText) > resources.MaxRulePackBytes {
		return resources.RulePack{}, code(CodeTooLarge)
	}
	if !utf8.ValidString(jsonText) {
		return resources.RulePack{}, code(CodeNotUTF8)
	}
	decoder := json.NewDecoder(strings.NewReader(jsonText))
	decoder.DisallowUnknownFields()
	var pack resources.RulePack
	if err := decoder.Decode(&pack); err != nil {
		return resources.RulePack{}, code(CodeMalformed)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return resources.RulePack{}, code(CodeTrailingData)
	}
	if result := resources.ValidateRulePack(pack); !result.OK() {
		return resources.RulePack{}, &Error{Code: result.Code(), Validation: &result}
	}
	return pack, nil
}

// SelectSets resolves the request into the pack sets it asks for.
func (s *Service) SelectSets(request CommitRequest) ([]resources.RulePackSet, *Error) {
	if request.BuiltinPackID != "" {
		if request.Pack != nil || len(request.SelectedSetKeys) != 0 {
			return nil, code(CodeInvalidInput)
		}
		for _, pack := range s.builtins() {
			if pack.Pack.ID == request.BuiltinPackID {
				if result := resources.ValidateRulePack(pack); !result.OK() {
					return nil, &Error{Code: result.Code(), Validation: &result}
				}
				return pack.RuleSets, nil
			}
		}
		return nil, code(CodeNotFound)
	}
	if request.Pack == nil || len(request.SelectedSetKeys) == 0 || len(request.SelectedSetKeys) > resources.MaxRulePackSets {
		return nil, code(CodeInvalidInput)
	}
	pack := *request.Pack
	if result := resources.ValidateRulePack(pack); !result.OK() {
		return nil, &Error{Code: result.Code(), Validation: &result}
	}
	data, err := json.Marshal(pack)
	if err != nil || len(data) > resources.MaxRulePackBytes {
		return nil, code(CodeInvalidInput)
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
		return nil, code(CodeInvalidReference)
	}
	return items, nil
}

// Import creates the selected sets atomically through the store. Without a
// duplicate mode it only reports duplicate names so the user can choose.
func (s *Service) Import(ctx context.Context, request CommitRequest) (CommitResult, *Error) {
	if request.DuplicateMode != "" && request.DuplicateMode != "skip" && request.DuplicateMode != "copy" {
		return CommitResult{}, code(CodeInvalidSelection)
	}
	items, failure := s.SelectSets(request)
	if failure != nil {
		return CommitResult{}, failure
	}
	existingSets, err := s.store.RuleSets(ctx)
	if err != nil {
		return CommitResult{}, code(CodeResourceReadFailed)
	}
	names := make(map[string]bool, len(existingSets))
	for _, set := range existingSets {
		names[set.Name] = true
	}
	result := CommitResult{SetIDs: []string{}, DuplicateNames: []string{}}
	if request.DuplicateMode == "" {
		for _, item := range items {
			name := strings.TrimSpace(item.Name)
			if names[name] && !slicesContains(result.DuplicateNames, name) {
				result.DuplicateNames = append(result.DuplicateNames, name)
			}
		}
		if len(result.DuplicateNames) > 0 {
			return result, nil
		}
	}
	sets := make([]resources.RuleSet, 0, len(items))
	for _, item := range items {
		set := item.RuleSet()
		set.Name = strings.TrimSpace(set.Name)
		if request.BuiltinPackID != "" {
			set.BuiltinKey = item.Key
		}
		if request.DuplicateMode == "skip" && names[set.Name] {
			continue
		}
		id, err := s.newID()
		if err != nil {
			return CommitResult{}, code(CodeInternalError)
		}
		set.ID = id
		if result := resources.ValidateRuleSet(set); !result.OK() {
			return CommitResult{}, &Error{Code: result.Code(), Validation: &result}
		}
		sets = append(sets, set)
	}
	if len(sets) == 0 {
		return result, nil
	}
	saved, err := s.store.ImportRuleSets(ctx, sets)
	if err != nil {
		return CommitResult{}, code(CodeResourceSaveFailed)
	}
	for _, set := range saved {
		result.SetIDs = append(result.SetIDs, set.ID)
	}
	return result, nil
}

// ExportRequest names the sets and metadata for one exported pack.
type ExportRequest struct {
	RuleSetIDs []string
	Meta       resources.RulePackMeta
}

// Export assembles a validated pack document. It also returns the resolved
// pack identifier so transports can suggest a filename without re-parsing.
func (s *Service) Export(ctx context.Context, request ExportRequest, defaultName, defaultDescription string) ([]byte, string, *Error) {
	setsList, err := s.store.RuleSets(ctx)
	if err != nil {
		return nil, "", code(CodeResourceReadFailed)
	}
	sets := make(map[string]resources.RuleSet, len(setsList))
	for _, set := range setsList {
		sets[set.ID] = set
	}
	pack, failure := s.build(request, sets, defaultName, defaultDescription)
	if failure != nil {
		return nil, "", failure
	}
	data, err := json.Marshal(pack)
	if err != nil {
		return nil, "", code(CodeExportFailed)
	}
	if len(data) > resources.MaxRulePackBytes {
		return nil, "", code(CodeInvalidInput)
	}
	return data, pack.Pack.ID, nil
}

func (s *Service) build(request ExportRequest, sets map[string]resources.RuleSet, defaultName, defaultDescription string) (resources.RulePack, *Error) {
	if len(request.RuleSetIDs) == 0 || len(request.RuleSetIDs) > resources.MaxRulePackSets {
		return resources.RulePack{}, code(CodeInvalidExport)
	}
	meta := request.Meta
	if meta.ID == "" {
		id, err := s.newID()
		if err != nil {
			return resources.RulePack{}, code(CodeInternalError)
		}
		meta.ID = "export-" + id
	}
	if strings.TrimSpace(meta.Region) == "" {
		meta.Region = "global"
	} else {
		meta.Region = strings.ToLower(strings.TrimSpace(meta.Region))
	}
	if strings.TrimSpace(meta.Name) == "" {
		meta.Name = defaultName
	}
	if strings.TrimSpace(meta.Description) == "" {
		meta.Description = defaultDescription
	}
	meta.Version = strings.TrimSpace(meta.Version)
	meta.Author = strings.TrimSpace(meta.Author)
	meta.License = strings.TrimSpace(meta.License)
	meta.Homepage = strings.TrimSpace(meta.Homepage)
	meta.SourceURL = strings.TrimSpace(meta.SourceURL)
	if strings.TrimSpace(meta.UpdatedAt) == "" {
		meta.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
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
			return resources.RulePack{}, code(CodeInvalidReference)
		}
		pack.RuleSets = append(pack.RuleSets, resources.RulePackSet{
			Key: "set-" + strconv.Itoa(len(pack.RuleSets)+1), Name: set.Name, Category: set.Category, Atoms: set.Atoms,
			Remote: set.Remote, RemoteVariants: set.RemoteVariants, Geo: set.Geo,
		})
	}
	if notice := resources.OfflineAtomNotice(pack.RuleSets); notice != "" {
		if pack.Pack.License == "" {
			pack.Pack.License = resources.OfflineDomainsAttribution
		}
		pack.Pack.Description += "\n\n" + notice
	}
	if result := resources.ValidateRulePack(pack); !result.OK() {
		return resources.RulePack{}, &Error{Code: result.Code(), Validation: &result}
	}
	return pack, nil
}

func slicesContains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
