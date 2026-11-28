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
		return deliveryFormat{".txt", "text/plain; charset=utf-8", "节点订阅"}, true
	case "mihomo":
		return deliveryFormat{".yaml", "application/yaml; charset=utf-8", "Mihomo YAML"}, true
	case "singbox":
		return deliveryFormat{".json", "application/json; charset=utf-8", "sing-box JSON"}, true
	}
	return deliveryFormat{}, false
}

func (s *ConfigService) ExportArtifact(ctx context.Context, request ArtifactExport) Result[FileAction] {
	if !validUUID(request.TargetID) || len(request.ExpectedDigest) != 64 || !request.ConfirmSecrets {
		return problem[FileAction]("CONFIRMATION_REQUIRED", "请确认导出包含连接凭据的文件。")
	}
	s.workspace.mu.Lock()
	format, err := s.workspace.workspace.TargetFormat(ctx, request.TargetID)
	s.workspace.mu.Unlock()
	delivery, ok := deliveryFormatFor(format)
	if err != nil || !ok {
		return problem[FileAction]("ARTIFACT_MISSING", "当前目标没有可导出的产物。")
	}
	path, err := application.Get().Dialog.SaveFile().SetFilename("Relayloom"+delivery.extension).AddFilter(delivery.label, "*"+delivery.extension).PromptForSingleSelection()
	if err != nil {
		return problem[FileAction]("FILE_DIALOG_FAILED", "无法选择导出位置。")
	}
	if path == "" {
		return success(FileAction{Cancelled: true})
	}
	return s.exportArtifactToPath(ctx, request, path)
}

func (s *ConfigService) exportArtifactToPath(ctx context.Context, request ArtifactExport, path string) Result[FileAction] {
	if !request.ConfirmSecrets {
		return problem[FileAction]("CONFIRMATION_REQUIRED", "请确认导出包含连接凭据的文件。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	format, err := s.workspace.workspace.TargetFormat(ctx, request.TargetID)
	delivery, ok := deliveryFormatFor(format)
	if err != nil || !ok {
		return problem[FileAction]("ARTIFACT_MISSING", "当前目标没有可导出的产物。")
	}
	if localSelectedPath(path) != nil || !strings.EqualFold(filepath.Ext(path), delivery.extension) {
		return problem[FileAction]("INVALID_INPUT", "请选择本地 "+delivery.extension+" 文件。")
	}
	state, err := s.workspace.workspace.GenerationState(ctx, request.TargetID)
	defer clear(state.Artifact)
	if err != nil || len(state.Artifact) == 0 {
		return problem[FileAction]("ARTIFACT_MISSING", "当前目标没有可导出的产物。")
	}
	digest := sha256.Sum256(state.Artifact)
	if state.Digest != request.ExpectedDigest || state.Digest != hex.EncodeToString(digest[:]) {
		return problem[FileAction]("REVISION_CONFLICT", "产物已更新，请检查后重新导出。")
	}
	if err := writeArtifact(path, state.Artifact); err != nil {
		return problem[FileAction]("EXPORT_FAILED", "无法导出，请选择可写位置和新文件名。")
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
