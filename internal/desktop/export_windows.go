package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/infrastructure/platform"
	"relayloom/locales"
)

type ArtifactExport struct {
	TargetID       string `json:"targetId"`
	ExpectedDigest string `json:"expectedDigest"`
	ConfirmSecrets bool   `json:"confirmSecrets"`
}

type deliveryFormat struct{ extension, media, label string }

func deliveryFormatFor(format string) (deliveryFormat, bool) {
	switch format {
	case "uri_base64":
		return deliveryFormat{".txt", "text/plain; charset=utf-8", locales.T("delivery.formatNodes", nil)}, true
	case "mihomo":
		return deliveryFormat{".yaml", "application/yaml; charset=utf-8", "Mihomo YAML"}, true
	case "singbox":
		return deliveryFormat{".json", "application/json; charset=utf-8", "sing-box JSON"}, true
	}
	return deliveryFormat{}, false
}

func (s *ConfigService) ExportArtifact(ctx context.Context, request ArtifactExport) Result[FileAction] {
	if !validUUID(request.TargetID) || len(request.ExpectedDigest) != 64 || !request.ConfirmSecrets {
		return problemKey[FileAction]("CONFIRMATION_REQUIRED", "err.export.confirmationRequired", nil)
	}
	s.workspace.mu.Lock()
	format, err := s.workspace.workspace.TargetFormat(ctx, request.TargetID)
	s.workspace.mu.Unlock()
	delivery, ok := deliveryFormatFor(format)
	if err != nil || !ok {
		return problemKey[FileAction]("ARTIFACT_MISSING", "err.export.artifactMissing", nil)
	}
	path, err := application.Get().Dialog.SaveFile().SetFilename("Relayloom"+delivery.extension).AddFilter(delivery.label, "*"+delivery.extension).PromptForSingleSelection()
	if err != nil {
		return problemKey[FileAction]("FILE_DIALOG_FAILED", "err.export.fileDialogFailed", nil)
	}
	if path == "" {
		return success(FileAction{Cancelled: true})
	}
	return s.exportArtifactToPath(ctx, request, path)
}

func (s *ConfigService) exportArtifactToPath(ctx context.Context, request ArtifactExport, path string) Result[FileAction] {
	if !request.ConfirmSecrets {
		return problemKey[FileAction]("CONFIRMATION_REQUIRED", "err.export.confirmationRequired", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	format, err := s.workspace.workspace.TargetFormat(ctx, request.TargetID)
	delivery, ok := deliveryFormatFor(format)
	if err != nil || !ok {
		return problemKey[FileAction]("ARTIFACT_MISSING", "err.export.artifactMissing", nil)
	}
	if platform.ValidateLocalPath(path) != nil || !strings.EqualFold(filepath.Ext(path), delivery.extension) {
		return problemKey[FileAction]("INVALID_INPUT", "err.export.extension", map[string]string{"ext": delivery.extension})
	}
	state, err := s.workspace.workspace.GenerationState(ctx, request.TargetID)
	defer clear(state.Artifact)
	if err != nil || len(state.Artifact) == 0 {
		return problemKey[FileAction]("ARTIFACT_MISSING", "err.export.artifactMissing", nil)
	}
	digest := sha256.Sum256(state.Artifact)
	if state.Digest != request.ExpectedDigest || state.Digest != hex.EncodeToString(digest[:]) {
		return problemKey[FileAction]("REVISION_CONFLICT", "err.export.revisionConflict", nil)
	}
	if err := platform.WriteFileRestricted(path, state.Artifact); err != nil {
		return problemKey[FileAction]("EXPORT_FAILED", "err.export.exportFailed", nil)
	}
	return success(FileAction{})
}
