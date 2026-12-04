package desktop

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/adapters/probe"
	"relayloom/internal/infrastructure/kernel"
	"relayloom/internal/infrastructure/platform"
	"relayloom/internal/infrastructure/sqlite"
	"relayloom/locales"
)

type KernelAdapterStatus struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	License            string   `json:"license"`
	OfficialVersion    string   `json:"officialVersion"`
	OfficialSHA256     string   `json:"officialSha256"`
	Installed          bool     `json:"installed"`
	Active             bool     `json:"active"`
	InstalledVersion   string   `json:"installedVersion,omitempty"`
	InstalledSHA256    string   `json:"installedSha256,omitempty"`
	TrustedLocal       bool     `json:"trustedLocal,omitempty"`
	SupportedProtocols []string `json:"supportedProtocols"`
}

type InstallKernelRequest struct {
	AdapterID string `json:"adapterId"`
	ProxyURL  string `json:"proxyUrl,omitempty"`
}

type LocalKernelPreview struct {
	Cancelled       bool   `json:"cancelled"`
	Token           string `json:"token,omitempty"`
	AdapterID       string `json:"adapterId,omitempty"`
	Version         string `json:"version,omitempty"`
	SHA256          string `json:"sha256,omitempty"`
	MatchesManifest bool   `json:"matchesManifest,omitempty"`
}

type TrustLocalKernelRequest struct {
	Token     string `json:"token"`
	AdapterID string `json:"adapterId"`
	SHA256    string `json:"sha256"`
}

func (s *WorkspaceService) getKernelManager() *kernel.Manager {
	if s.kernelManager != nil {
		return s.kernelManager
	}
	return kernel.NewManager(s.dataDir)
}

func kernelHandlePurpose(adapterID string) string {
	return "kernel:" + adapterID
}

func emitKernelProgress(progress kernel.InstallProgress) {
	if app := application.Get(); app != nil {
		app.Event.Emit("kernel.install.progress", progress)
	}
}

func buildAdapterStatus(mgr *kernel.Manager, m kernel.AdapterManifest, r runtimeSettings) KernelAdapterStatus {
	status := KernelAdapterStatus{
		ID:                 m.ID,
		Name:               m.Name,
		License:            m.License,
		OfficialVersion:    m.Version,
		OfficialSHA256:     m.SHA256,
		Active:             r.activeKernelAdapter() == m.ID,
		SupportedProtocols: probe.SupportedProtocols(m.ID),
	}
	trusted := r.TrustedKernels[m.ID]
	if _, resolved, err := mgr.ResolveBinary(m.ID, trusted.Version, trusted.SHA256); err == nil {
		status.Installed = true
		status.InstalledVersion = resolved.Version
		status.InstalledSHA256 = resolved.SHA256
		status.TrustedLocal = !resolved.MatchesManifest
	}
	return status
}

func (s *WorkspaceService) ListKernelAdapters(ctx context.Context) Result[[]KernelAdapterStatus] {
	s.mu.Lock()
	runtime, err := loadRuntimeSettings(ctx, s.workspace)
	s.mu.Unlock()
	if err != nil {
		return problemKey[[]KernelAdapterStatus]("WORKSPACE_UNAVAILABLE", "err.workspace.workspaceUnavailable", nil)
	}
	mgr := s.getKernelManager()
	manifests := mgr.Manifests()
	out := make([]KernelAdapterStatus, 0, len(manifests))
	for _, m := range manifests {
		out = append(out, buildAdapterStatus(mgr, m, runtime))
	}
	return success(out)
}

func (s *WorkspaceService) InstallOfficialKernel(ctx context.Context, req InstallKernelRequest) Result[KernelAdapterStatus] {
	mgr := s.getKernelManager()
	manifest, ok := mgr.Manifest(req.AdapterID)
	if !ok {
		return problemKey[KernelAdapterStatus]("INVALID_INPUT", "err.kernel.unknownAdapter", nil)
	}

	installCtx, cancel := context.WithCancel(ctx)
	s.kernelMu.Lock()
	if s.kernelCancels == nil {
		s.kernelCancels = make(map[string]context.CancelFunc)
	}
	if _, busy := s.kernelCancels[req.AdapterID]; busy {
		s.kernelMu.Unlock()
		cancel()
		return problemKey[KernelAdapterStatus]("KERNEL_INSTALL_BUSY", "err.kernel.installInProgress", nil)
	}
	s.kernelCancels[req.AdapterID] = cancel
	s.kernelMu.Unlock()

	defer func() {
		cancel()
		s.kernelMu.Lock()
		delete(s.kernelCancels, req.AdapterID)
		s.kernelMu.Unlock()
	}()

	_, err := mgr.InstallOfficial(installCtx, req.AdapterID, req.ProxyURL, emitKernelProgress)
	if err != nil {
		return problemKey[KernelAdapterStatus]("KERNEL_INSTALL_FAILED", "err.kernel.installFailed", nil)
	}

	_, runtime, err := s.mutateRuntimeSettings(ctx, func(r *runtimeSettings) {
		if r.TrustedKernels != nil {
			delete(r.TrustedKernels, req.AdapterID)
		}
		if r.ActiveKernelAdapter == "" {
			r.ActiveKernelAdapter = req.AdapterID
		}
	})
	if err != nil {
		return problemKey[KernelAdapterStatus]("INTERNAL_ERROR", "err.workspace.internalError", nil)
	}
	return success(buildAdapterStatus(mgr, manifest, runtime))
}

func (s *WorkspaceService) CancelKernelInstall(adapterID string) Result[bool] {
	s.kernelMu.Lock()
	cancel, ok := s.kernelCancels[adapterID]
	s.kernelMu.Unlock()
	if ok {
		cancel()
	}
	return success(ok)
}

func (s *WorkspaceService) PickLocalKernel(ctx context.Context, adapterID string) Result[LocalKernelPreview] {
	mgr := s.getKernelManager()
	if _, ok := mgr.Manifest(adapterID); !ok {
		return problemKey[LocalKernelPreview]("INVALID_INPUT", "err.kernel.unknownAdapter", nil)
	}
	path, err := application.Get().Dialog.OpenFile().
		CanChooseFiles(true).CanChooseDirectories(false).
		AddFilter(locales.T("dialog.kernel", nil), "*.exe").
		PromptForSingleSelection()
	if err != nil {
		return problemKey[LocalKernelPreview]("FILE_DIALOG_FAILED", "err.workspace.backupDialogFailed", nil)
	}
	if path == "" {
		return success(LocalKernelPreview{Cancelled: true})
	}
	return s.previewLocalKernel(ctx, adapterID, path)
}

func (s *WorkspaceService) previewLocalKernel(ctx context.Context, adapterID, path string) Result[LocalKernelPreview] {
	if err := platform.ValidateLocalPath(path); err != nil {
		return problemKey[LocalKernelPreview]("INVALID_INPUT", "err.kernel.invalidSelection", nil)
	}
	mgr := s.getKernelManager()
	insp, err := mgr.InspectLocal(ctx, adapterID, path)
	if err != nil {
		return problemKey[LocalKernelPreview]("KERNEL_INSPECT_FAILED", "err.kernel.inspectFailed", nil)
	}
	token, err := s.files.add(fileHandle{path: path, purpose: kernelHandlePurpose(adapterID)})
	if err != nil {
		return problemKey[LocalKernelPreview]("INTERNAL_ERROR", "err.workspace.restoreConfirmationFailed", nil)
	}
	return success(LocalKernelPreview{
		Token:           token,
		AdapterID:       adapterID,
		Version:         insp.Version,
		SHA256:          insp.SHA256,
		MatchesManifest: insp.MatchesManifest,
	})
}

func (s *WorkspaceService) TrustLocalKernel(ctx context.Context, req TrustLocalKernelRequest) Result[KernelAdapterStatus] {
	mgr := s.getKernelManager()
	manifest, ok := mgr.Manifest(req.AdapterID)
	if !ok {
		return problemKey[KernelAdapterStatus]("INVALID_INPUT", "err.kernel.unknownAdapter", nil)
	}
	handle, err := s.files.consume(req.Token, kernelHandlePurpose(req.AdapterID))
	if err != nil || handle.path == "" {
		return problemKey[KernelAdapterStatus]("STALE_CONFIRMATION", "err.kernel.invalidSelection", nil)
	}
	installed, err := mgr.InstallLocal(ctx, req.AdapterID, handle.path, strings.TrimSpace(req.SHA256))
	if err != nil {
		return problemKey[KernelAdapterStatus]("KERNEL_TRUST_FAILED", "err.kernel.trustFailed", nil)
	}
	_, runtime, err := s.mutateRuntimeSettings(ctx, func(r *runtimeSettings) {
		if r.TrustedKernels == nil {
			r.TrustedKernels = make(map[string]TrustedKernel)
		}
		if installed.MatchesManifest {
			delete(r.TrustedKernels, req.AdapterID)
		} else {
			r.TrustedKernels[req.AdapterID] = TrustedKernel{
				Version: installed.Version,
				SHA256:  installed.SHA256,
			}
		}
		r.ActiveKernelAdapter = req.AdapterID
	})
	if err != nil {
		return problemKey[KernelAdapterStatus]("INTERNAL_ERROR", "err.workspace.internalError", nil)
	}
	return success(buildAdapterStatus(mgr, manifest, runtime))
}

func (s *WorkspaceService) SetActiveKernel(ctx context.Context, adapterID string) Result[WorkspaceSettings] {
	mgr := s.getKernelManager()
	if _, ok := mgr.Manifest(adapterID); !ok {
		return problemKey[WorkspaceSettings]("INVALID_INPUT", "err.kernel.unknownAdapter", nil)
	}
	s.mu.Lock()
	runtime, err := loadRuntimeSettings(ctx, s.workspace)
	s.mu.Unlock()
	if err != nil {
		return problemKey[WorkspaceSettings]("WORKSPACE_UNAVAILABLE", "err.workspace.workspaceUnavailable", nil)
	}
	trusted := runtime.TrustedKernels[adapterID]
	if _, _, err := mgr.ResolveBinary(adapterID, trusted.Version, trusted.SHA256); err != nil {
		return problemKey[WorkspaceSettings]("KERNEL_NOT_INSTALLED", "err.kernel.notInstalled", nil)
	}
	settings, updated, err := s.mutateRuntimeSettings(ctx, func(r *runtimeSettings) {
		r.ActiveKernelAdapter = adapterID
	})
	if err != nil {
		return problemKey[WorkspaceSettings]("INTERNAL_ERROR", "err.workspace.internalError", nil)
	}
	return success(settingsView(settings, updated))
}

func (s *WorkspaceService) UninstallKernel(ctx context.Context, adapterID string) Result[KernelAdapterStatus] {
	mgr := s.getKernelManager()
	manifest, ok := mgr.Manifest(adapterID)
	if !ok {
		return problemKey[KernelAdapterStatus]("INVALID_INPUT", "err.kernel.unknownAdapter", nil)
	}
	if err := mgr.Uninstall(adapterID); err != nil {
		return problemKey[KernelAdapterStatus]("KERNEL_UNINSTALL_FAILED", "err.kernel.uninstallFailed", nil)
	}
	_, runtime, err := s.mutateRuntimeSettings(ctx, func(r *runtimeSettings) {
		if r.TrustedKernels != nil {
			delete(r.TrustedKernels, adapterID)
		}
	})
	if err != nil {
		return problemKey[KernelAdapterStatus]("INTERNAL_ERROR", "err.workspace.internalError", nil)
	}
	return success(buildAdapterStatus(mgr, manifest, runtime))
}

func (s *WorkspaceService) mutateRuntimeSettings(ctx context.Context, mutate func(*runtimeSettings)) (sqlite.Settings, runtimeSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.workspace.Settings(ctx)
	if err != nil {
		return sqlite.Settings{}, runtimeSettings{}, err
	}
	runtime, err := loadRuntimeSettings(ctx, s.workspace)
	if err != nil {
		return sqlite.Settings{}, runtimeSettings{}, err
	}
	mutate(&runtime)
	payload, err := json.Marshal(runtime)
	if err != nil {
		return sqlite.Settings{}, runtimeSettings{}, err
	}
	defer clear(payload)
	storedRefresh := current.RefreshMinutes
	if storedRefresh < 15 {
		storedRefresh = sqlite.DefaultRefreshMinutes
	}
	nextRev, err := s.workspace.UpdateSettings(ctx, sqlite.Settings{
		RefreshMinutes:   storedRefresh,
		SubscriptionPort: current.SubscriptionPort,
		Revision:         current.Revision,
		Runtime:          payload,
	})
	if err != nil {
		return sqlite.Settings{}, runtimeSettings{}, err
	}
	current.Revision = nextRev
	emitWorkspaceChange(strconv.FormatInt(nextRev, 10))
	return current, runtime, nil
}

func (s *WorkspaceService) cancelAllKernelInstalls() {
	s.kernelMu.Lock()
	defer s.kernelMu.Unlock()
	for id, cancel := range s.kernelCancels {
		cancel()
		delete(s.kernelCancels, id)
	}
}
