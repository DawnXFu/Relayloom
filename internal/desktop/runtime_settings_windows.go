package desktop

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/domain/detection"
	"relayloom/internal/infrastructure/kernel"
	"relayloom/internal/infrastructure/sqlite"
)

const (
	bundledSingBoxVersion = "1.14.6"
	bundledSingBoxSHA256  = "fc8ccbf26ea9d351ec3d7484e6420427513aca2b3d9520b5d68f23efa2f7d419"
)

func bundledSingBoxConfigFromDir(dir string) kernel.BinaryConfig {
	candidate := filepath.Join(dir, "kernels", "sing-box.exe")
	if info, err := os.Lstat(candidate); err == nil && info.Mode().IsRegular() {
		return kernel.BinaryConfig{
			Path:     candidate,
			Approved: map[string][]string{bundledSingBoxSHA256: {bundledSingBoxVersion}},
		}
	}
	return kernel.BinaryConfig{}
}

func bundledSingBoxBinary() kernel.BinaryConfig {
	exe, err := os.Executable()
	if err != nil {
		return kernel.BinaryConfig{}
	}
	return bundledSingBoxConfigFromDir(filepath.Dir(exe))
}

func settingsView(s sqlite.Settings, r runtimeSettings) WorkspaceSettings {
	return WorkspaceSettings{RefreshMinutes: s.RefreshMinutes, SubscriptionPort: s.SubscriptionPort, Revision: strconv.FormatInt(s.Revision, 10),
		SingBox: kernelBinaryStatus(r.effectiveSingBox()), DetectionEndpoints: r.endpointList(), DefaultDetectionEndpointID: r.defaultEndpoint()}
}

func (s *WorkspaceService) applyRuntimeUpdate(update SettingsUpdate, r *runtimeSettings) bool {
	if update.DetectionEndpoints != nil {
		if !detection.ValidEndpoints(*update.DetectionEndpoints) {
			return false
		}
		r.Endpoints = slices.Clone(*update.DetectionEndpoints)
	}
	if update.DefaultDetectionEndpointID != nil {
		r.DefaultEndpointID = *update.DefaultDetectionEndpointID
	}
	if !slices.ContainsFunc(r.endpointList(), func(e detection.Endpoint) bool { return e.ID == r.defaultEndpoint() }) {
		return false
	}
	if update.SingBox != nil {
		binary, ok := s.readKernelUpdate(*update.SingBox, r.effectiveSingBox().Path)
		if !ok {
			return false
		}
		r.SingBox = binary
	}
	return true
}

type runtimeSettings struct {
	SingBox           kernel.BinaryConfig
	Endpoints         []detection.Endpoint
	DefaultEndpointID string
}

type KernelApproval struct {
	SHA256  string `json:"sha256"`
	Version string `json:"version"`
}

type KernelUpdate struct {
	FileHandle string           `json:"fileHandle,omitempty"`
	KeepPath   bool             `json:"keepPath,omitempty"`
	Approvals  []KernelApproval `json:"approvals"`
}

type KernelStatus struct {
	State     string           `json:"state"`
	Filename  string           `json:"filename,omitempty"`
	Approvals []KernelApproval `json:"approvals"`
}

// PickKernelFile returns a one-time handle to a local executable selection.
func (s *WorkspaceService) PickKernelFile(ctx context.Context) Result[PickedImportFile] {
	path, err := application.Get().Dialog.OpenFile().CanChooseFiles(true).CanChooseDirectories(false).
		AddFilter("sing-box", "*.exe").PromptForSingleSelection()
	if err != nil {
		return problem[PickedImportFile]("FILE_DIALOG_FAILED", "无法选择检测内核文件。")
	}
	if path == "" {
		return success(PickedImportFile{Cancelled: true})
	}
	handle, err := s.addKernelSelection(path)
	if err != nil {
		return problem[PickedImportFile]("FILE_INPUT_INVALID", "请选择本机的 .exe 文件。")
	}
	return success(PickedImportFile{Handle: handle})
}

const kernelFilePurpose = "detection-kernel"

func (s *WorkspaceService) addKernelSelection(path string) (string, error) {
	if !strings.EqualFold(filepath.Ext(path), ".exe") {
		return "", errInvalidKernelFile
	}
	file, err := openSelectedFile(path)
	if err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	return s.kernelFiles.add(fileHandle{path: path, purpose: kernelFilePurpose})
}

var errInvalidKernelFile = errors.New("invalid kernel executable selection")

func (s *WorkspaceService) VerifyKernel(ctx context.Context) Result[KernelStatus] {
	s.mu.Lock()
	runtime, err := loadRuntimeSettings(ctx, s.workspace)
	status, validator := kernelBinaryStatus(runtime.effectiveSingBox()), runtime.validator()
	s.mu.Unlock()
	if err != nil {
		return problem[KernelStatus]("WORKSPACE_UNAVAILABLE", "无法读取运行配置。")
	}
	release, ok := kernel.DetectionGate.TryLock()
	if !ok {
		return problem[KernelStatus](kernel.BusyCode, kernel.BusyMessage)
	}
	defer release()
	issues := validator.WithApprovedBinary(ctx, func(context.Context, string, string) error { return nil })
	status.State = "verified"
	if len(issues) > 0 {
		status.State = issues[0].Code
	}
	return success(status)
}

func loadRuntimeSettings(ctx context.Context, workspace *sqlite.Workspace) (runtimeSettings, error) {
	var value runtimeSettings
	data, err := workspace.RuntimeSettings(ctx)
	if err != nil || len(data) == 0 {
		return value, err
	}
	defer clear(data)
	err = json.Unmarshal(data, &value)
	return value, err
}

func (r runtimeSettings) effectiveSingBox() kernel.BinaryConfig {
	if r.SingBox.Path != "" {
		return r.SingBox
	}
	return bundledSingBoxBinary()
}

func (r runtimeSettings) validator() *kernel.Validator {
	return kernel.NewValidator(kernel.KernelConfig{SingBox: r.effectiveSingBox()})
}

func (r runtimeSettings) endpointList() []detection.Endpoint {
	return append([]detection.Endpoint{{
		ID:     "default",
		Name:   "默认连通性检测（gstatic 204）",
		TCPURL: "https://www.gstatic.com/generate_204",
	}}, r.Endpoints...)
}

func (r runtimeSettings) defaultEndpoint() string {
	if r.DefaultEndpointID == "" {
		return "default"
	}
	return r.DefaultEndpointID
}

func kernelBinaryStatus(binary kernel.BinaryConfig) KernelStatus {
	status := KernelStatus{State: "KERNEL_NOT_CONFIGURED", Approvals: []KernelApproval{}}
	if binary.Path == "" {
		return status
	}
	status.Filename = filepath.Base(binary.Path)
	status.State = "KERNEL_UNAPPROVED"
	for digest, versions := range binary.Approved {
		for _, version := range versions {
			status.Approvals = append(status.Approvals, KernelApproval{SHA256: digest, Version: version})
		}
	}
	slices.SortFunc(status.Approvals, func(a, b KernelApproval) int { return strings.Compare(a.SHA256+"/"+a.Version, b.SHA256+"/"+b.Version) })
	if len(status.Approvals) > 0 {
		status.State = "configured"
	}
	return status
}

func (s *WorkspaceService) readKernelUpdate(update KernelUpdate, savedPath string) (kernel.BinaryConfig, bool) {
	config := kernel.BinaryConfig{Approved: map[string][]string{}}
	if len(update.Approvals) > 32 || update.KeepPath && (update.FileHandle != "" || savedPath == "") {
		return config, false
	}
	if !update.KeepPath && update.FileHandle == "" {
		return config, len(update.Approvals) == 0
	}
	for _, approved := range update.Approvals {
		raw, err := hex.DecodeString(approved.SHA256)
		version := strings.TrimPrefix(approved.Version, "v")
		if err != nil || len(raw) != 32 || version == "" || len(version) > 96 || strings.ContainsFunc(version, func(c rune) bool { return unicode.IsControl(c) || unicode.IsSpace(c) }) {
			return config, false
		}
		digest := hex.EncodeToString(raw)
		if !slices.Contains(config.Approved[digest], version) {
			config.Approved[digest] = append(config.Approved[digest], version)
		}
	}
	for _, versions := range config.Approved {
		slices.Sort(versions)
	}
	if update.KeepPath {
		config.Path = savedPath
	} else {
		selection, err := s.kernelFiles.consume(update.FileHandle, kernelFilePurpose)
		if err != nil || localSelectedPath(selection.path) != nil {
			return config, false
		}
		config.Path = selection.path
	}
	return config, true
}
