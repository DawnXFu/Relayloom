package desktop

import (
	"context"
	"io"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/application/packs"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/platform"
	"relayloom/locales"
)

type RulePackPreview struct {
	Cancelled bool                `json:"cancelled"`
	Pack      *resources.RulePack `json:"pack,omitempty"`
}

type RulePackCommitRequest struct {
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
	RuleSetIDs []string               `json:"ruleSetIds"`
	PackMeta   resources.RulePackMeta `json:"packMeta"`
}

type RulePackExport struct {
	Cancelled bool   `json:"cancelled"`
	JSON      string `json:"json,omitempty"`
}

// packUseCase is the one application service every pack RPC delegates to, so
// ConfigService and PolicyService can no longer construct each other.
func packUseCase(workspace *WorkspaceService) *packs.Service {
	return packs.NewService(workspace.workspace, localizedBuiltinPacks, func() (string, error) {
		id, err := uuid.NewRandom()
		return id.String(), err
	})
}

// packProblem keeps the wire-level problem codes and dictionary keys that the
// frontend already consumes, mapping them from semantic application codes.
func packProblem[T any](failure *packs.Error) Result[T] {
	if failure.Validation != nil {
		return validationProblem[T](*failure.Validation)
	}
	problemCode, key := "INVALID_INPUT", "err.packs.invalidInput"
	switch failure.Code {
	case packs.CodeTooLarge:
		key = "err.packs.invalidInput"
	case packs.CodeNotUTF8:
		key = "err.packs.utf8Invalid"
	case packs.CodeMalformed:
		key = "err.packs.formatInvalid"
	case packs.CodeTrailingData:
		key = "err.packs.singleObjectRequired"
	case packs.CodeInvalidSelection:
		key = "err.packs.invalidSelection"
	case packs.CodeNotFound:
		problemCode, key = "NOT_FOUND", "err.packs.invalidSelection"
	case packs.CodeResourceReadFailed:
		problemCode, key = "RESOURCE_READ_FAILED", "err.packs.resourceReadFailed"
	case packs.CodeResourceSaveFailed:
		problemCode, key = "RESOURCE_SAVE_FAILED", "err.packs.resourceSaveFailed"
	case packs.CodeInternalError:
		problemCode, key = "INTERNAL_ERROR", "err.rules.internalError"
	case packs.CodeInvalidExport:
		key = "err.packs.invalidExport"
	case packs.CodeExportFailed:
		problemCode, key = "EXPORT_FAILED", "err.packs.exportFailed"
	default:
		return validationCodeProblem[T](failure.Code)
	}
	return problemKey[T](problemCode, key, nil)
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
			if pack.RuleSets[j].Category == "pack.group.games" {
				pack.RuleSets[j].Description = locales.Translate(locale, "pack.set."+pack.RuleSets[j].Key+".description", nil)
			}
			if pack.RuleSets[j].Category != "" {
				pack.RuleSets[j].Category = locales.Translate(locale, pack.RuleSets[j].Category, nil)
			}
		}
	}
	return packs
}

func localizedBuiltinDnsPacks() []resources.DnsPack {
	packs := resources.BuiltinDnsPacks()
	locale := locales.Active()
	for i := range packs {
		pack := &packs[i]
		pack.Pack.Name = locales.Translate(locale, pack.Pack.Name, nil)
		pack.Pack.Description = locales.Translate(locale, pack.Pack.Description, nil)
		for j := range pack.Presets {
			pack.Presets[j].Name = locales.Translate(locale, pack.Presets[j].Name, nil)
			if pack.Presets[j].Category != "" {
				pack.Presets[j].Category = locales.Translate(locale, pack.Presets[j].Category, nil)
			}
			if pack.Presets[j].Description != "" {
				pack.Presets[j].Description = locales.Translate(locale, pack.Presets[j].Description, nil)
			}
		}
	}
	return packs
}

func (s *ConfigService) ListBuiltinPacks() Result[[]resources.RulePack] {
	return success(localizedBuiltinPacks())
}

func previewPackJSON(workspace *WorkspaceService, jsonText string) Result[RulePackPreview] {
	pack, failure := packs.Parse(jsonText)
	if failure != nil {
		return packProblem[RulePackPreview](failure)
	}
	return success(RulePackPreview{Pack: &pack})
}

func (s *ConfigService) PreviewImportPackJSON(jsonText string) Result[RulePackPreview] {
	return previewPackJSON(s.workspace, jsonText)
}

func (s *ConfigService) PreviewImportPackFromFile() Result[RulePackPreview] {
	path, err := application.Get().Dialog.OpenFile().CanChooseFiles(true).CanChooseDirectories(false).
		AddFilter(locales.T("dialog.importPack", nil), "*.rlp;*.rlpack.json;*.json").PromptForSingleSelection()
	if err != nil {
		return problemKey[RulePackPreview]("FILE_DIALOG_FAILED", "err.packs.fileDialogFailed", nil)
	}
	if path == "" {
		return success(RulePackPreview{Cancelled: true})
	}
	file, err := platform.OpenSelectedFile(path)
	if err != nil {
		return problemKey[RulePackPreview]("FILE_INPUT_INVALID", "err.packs.fileInputInvalid", nil)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, resources.MaxRulePackBytes+1))
	if err != nil || len(data) > resources.MaxRulePackBytes {
		clear(data)
		return problemKey[RulePackPreview]("INVALID_INPUT", "err.packs.invalidInput", nil)
	}
	defer clear(data)
	return s.PreviewImportPackJSON(string(data))
}

func (s *ConfigService) CommitImportPack(ctx context.Context, request RulePackCommitRequest) Result[RulePackCommitResult] {
	return s.workspace.policies().ImportRulePack(ctx, request)
}

func (s *ConfigService) ExportRulePack(ctx context.Context, request RulePackExportRequest) Result[RulePackExport] {
	return s.workspace.policies().ExportRulePack(ctx, request)
}
