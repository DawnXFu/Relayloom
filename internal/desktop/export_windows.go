package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/google/uuid"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"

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
		return problemKey[FileAction]("CONFIRMATION_REQUIRED", "err.export.confirmationRequired2", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	format, err := s.workspace.workspace.TargetFormat(ctx, request.TargetID)
	delivery, ok := deliveryFormatFor(format)
	if err != nil || !ok {
		return problemKey[FileAction]("ARTIFACT_MISSING", "err.export.artifactMissing2", nil)
	}
	if localSelectedPath(path) != nil || !strings.EqualFold(filepath.Ext(path), delivery.extension) {
		return problemKey[FileAction]("INVALID_INPUT", "err.export.extension", map[string]string{"ext": delivery.extension})
	}
	state, err := s.workspace.workspace.GenerationState(ctx, request.TargetID)
	defer clear(state.Artifact)
	if err != nil || len(state.Artifact) == 0 {
		return problemKey[FileAction]("ARTIFACT_MISSING", "err.export.artifactMissing3", nil)
	}
	digest := sha256.Sum256(state.Artifact)
	if state.Digest != request.ExpectedDigest || state.Digest != hex.EncodeToString(digest[:]) {
		return problemKey[FileAction]("REVISION_CONFLICT", "err.export.revisionConflict", nil)
	}
	if err := writeArtifact(path, state.Artifact); err != nil {
		return problemKey[FileAction]("EXPORT_FAILED", "err.export.exportFailed", nil)
	}
	return success(FileAction{})
}

func writeArtifact(path string, content []byte) error {
	// Write the credential-bearing file in the selected directory with an ACL
	// restricted to the current user before any bytes are written.
	id, err := uuid.NewRandom()
	if err != nil {
		return err
	}
	temporary := filepath.Join(filepath.Dir(path), ".relayloom-export-"+id.String())
	from, err := windows.UTF16PtrFromString(temporary)
	if err != nil {
		return err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;SY)(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return err
	}
	attributes := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: descriptor}
	handle, err := windows.CreateFile(from, windows.GENERIC_WRITE, 0, &attributes, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err
	}
	defer os.Remove(temporary)
	file := os.NewFile(uintptr(handle), temporary)
	_, err = file.Write(content)
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
}
