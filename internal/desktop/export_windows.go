package desktop

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/application/delivery"
	"relayloom/internal/infrastructure/platform"
)

type ArtifactExport struct {
	TargetID       string `json:"targetId"`
	ExpectedDigest string `json:"expectedDigest"`
	ConfirmSecrets bool   `json:"confirmSecrets"`
	Path           string `json:"path,omitempty"`
	Overwrite      bool   `json:"overwrite,omitempty"`
}

// deliveryRequest is the confirmed part of an export; the path is the
// transport's business and stays out of the use case.
//
// The endpoint itself carries no doc comment on purpose: Wails copies a bound
// method's comment into the generated bindings, so a comment there would be a
// contract diff with no behavior behind it. The use case states the split.
func (request ArtifactExport) deliveryRequest() delivery.ExportRequest {
	return delivery.ExportRequest{
		TargetID:       request.TargetID,
		ExpectedDigest: request.ExpectedDigest,
		ConfirmSecrets: request.ConfirmSecrets,
	}
}

func (s *ConfigService) ExportArtifact(ctx context.Context, request ArtifactExport) Result[FileAction] {
	plan, failed := s.planExport(ctx, request)
	if failed != nil {
		return deliveryFailure[FileAction](failed)
	}
	if request.Overwrite && strings.TrimSpace(request.Path) != "" {
		return s.exportArtifactToPath(ctx, request, request.Path)
	}
	path, err := application.Get().Dialog.SaveFile().
		SetFilename(plan.Filename).
		AddFilter(targetFormatLabel(plan.Format), "*"+plan.Extension).
		PromptForSingleSelection()
	if err != nil {
		return problemKey[FileAction]("FILE_DIALOG_FAILED", "err.export.fileDialogFailed", nil)
	}
	if path == "" {
		return success(FileAction{Cancelled: true})
	}
	return s.exportArtifactToPath(ctx, request, path)
}

// planExport resolves the destination the dialog offers. It holds the workspace
// lock for the one read that names the file, exactly as the handler always has.
func (s *ConfigService) planExport(ctx context.Context, request ArtifactExport) (delivery.ExportPlan, *delivery.Failure) {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	return s.artifactDelivery.PlanExport(ctx, request.deliveryRequest())
}

// exportArtifactToPath writes the published artifact to a chosen path. It keeps
// the workspace lock across the read, the checks and the write: the bytes the
// user confirmed are the bytes that land, even when a publication commits while
// the dialog was open.
func (s *ConfigService) exportArtifactToPath(ctx context.Context, request ArtifactExport, path string) Result[FileAction] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	plan, failed := s.artifactDelivery.PlanExport(ctx, request.deliveryRequest())
	if failed != nil {
		return deliveryFailure[FileAction](failed)
	}
	if platform.ValidateLocalPath(path) != nil || !strings.EqualFold(filepath.Ext(path), plan.Extension) {
		return problemKey[FileAction]("INVALID_INPUT", "err.export.extension", map[string]string{"ext": plan.Extension})
	}
	artifact, failed := s.artifactDelivery.ReadExport(ctx, request.deliveryRequest())
	if failed != nil {
		return deliveryFailure[FileAction](failed)
	}
	defer clear(artifact.Content)
	if !request.Overwrite {
		if _, statErr := os.Stat(path); statErr == nil {
			return success(FileAction{OverwriteRequired: true, Path: path})
		}
	}
	var writeErr error
	if request.Overwrite {
		writeErr = platform.WriteFileRestrictedReplace(path, artifact.Content)
	} else {
		writeErr = platform.WriteFileRestricted(path, artifact.Content)
	}
	if writeErr != nil {
		return problemKey[FileAction]("EXPORT_FAILED", "err.export.exportFailed", nil)
	}
	return success(FileAction{})
}
