package desktop

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"relayloom/internal/domain/detection"
	"relayloom/internal/infrastructure/kernel"
	"relayloom/internal/infrastructure/sqlite"
)

func settingsView(s sqlite.Settings, r runtimeSettings) WorkspaceSettings {
	return WorkspaceSettings{RefreshMinutes: s.RefreshMinutes, SubscriptionPort: s.SubscriptionPort, Revision: strconv.FormatInt(s.Revision, 10),
		Mihomo: kernelBinaryStatus(r.Mihomo), SingBox: kernelBinaryStatus(r.SingBox), DetectionEndpoints: r.endpointList(), DefaultDetectionEndpointID: r.defaultEndpoint()}
}

func applyRuntimeUpdate(update SettingsUpdate, r *runtimeSettings) bool {
	if update.Mihomo != nil {
		binary, ok := readKernelUpdate(*update.Mihomo)
		if !ok {
			return false
		}
		r.Mihomo = binary
	}
	if update.SingBox != nil {
		binary, ok := readKernelUpdate(*update.SingBox)
		if !ok {
			return false
		}
		r.SingBox = binary
	}
	if update.DetectionEndpoints != nil {
		if !detection.ValidEndpoints(*update.DetectionEndpoints) {
			return false
		}
		r.Endpoints = slices.Clone(*update.DetectionEndpoints)
	}
	if update.DefaultDetectionEndpointID != nil {
		r.DefaultEndpointID = *update.DefaultDetectionEndpointID
	}
	return slices.ContainsFunc(r.endpointList(), func(e detection.Endpoint) bool { return e.ID == r.defaultEndpoint() })
}

type runtimeSettings struct {
	Mihomo, SingBox   kernel.BinaryConfig
	Endpoints         []detection.Endpoint
	DefaultEndpointID string
}

type KernelApproval struct {
	SHA256  string `json:"sha256"`
	Version string `json:"version"`
}

type KernelUpdate struct {
	Path      string           `json:"path"`
	Approvals []KernelApproval `json:"approvals"`
}

type KernelStatus struct {
	State     string           `json:"state"`
	Filename  string           `json:"filename,omitempty"`
	Approvals []KernelApproval `json:"approvals"`
}

type KernelVerificationRequest struct {
	Format string `json:"format"`
}

func (s *WorkspaceService) VerifyKernel(ctx context.Context, request KernelVerificationRequest) Result[KernelStatus] {
	runtime, err := loadRuntimeSettings(ctx, s.workspace)
	if err != nil {
		return problem[KernelStatus]("WORKSPACE_UNAVAILABLE", "无法读取运行配置。")
	}
	var status KernelStatus
	switch request.Format {
	case "mihomo":
		status = kernelBinaryStatus(runtime.Mihomo)
	case "singbox":
		status = kernelBinaryStatus(runtime.SingBox)
	default:
		return problem[KernelStatus]("INVALID_INPUT", "请选择 Mihomo 或 sing-box。")
	}
	issues := runtime.validator().WithApprovedBinary(ctx, request.Format, func(context.Context, string, string) error { return nil })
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

func (r runtimeSettings) validator() *kernel.Validator {
	return kernel.NewValidator(kernel.KernelConfig{Mihomo: r.Mihomo, SingBox: r.SingBox})
}

func (r runtimeSettings) endpointList() []detection.Endpoint {
	return append([]detection.Endpoint{{ID: "default", Name: "默认检测（待配置）"}}, r.Endpoints...)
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

func readKernelUpdate(update KernelUpdate) (kernel.BinaryConfig, bool) {
	config := kernel.BinaryConfig{Path: strings.TrimSpace(update.Path), Approved: map[string][]string{}}
	if config.Path == "" {
		return config, len(update.Approvals) == 0
	}
	if !strings.EqualFold(filepath.Ext(config.Path), ".exe") || localSelectedPath(config.Path) != nil || len(update.Approvals) > 32 {
		return config, false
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
	return config, true
}
