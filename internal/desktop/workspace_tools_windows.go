package desktop

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"relayloom/internal/infrastructure/platform"
	"relayloom/locales"
)

const licenseReadLimit = 256 << 10

// CloseToTray reports whether closing the main window should hide it. It reads
// the cached atomic preference without acquiring workspace.mu so the Win32 UI
// thread in WindowClosing can never stall behind background work.
func (s *WorkspaceService) CloseToTray(_ context.Context) bool {
	return s.closeToTray.Load()
}

// OpenDataDir reveals the application data directory in Explorer.
func (s *WorkspaceService) OpenDataDir(_ context.Context) Result[bool] {
	dir := strings.TrimSpace(s.dataDir)
	if dir == "" {
		return problemKey[bool]("WORKSPACE_UNAVAILABLE", "err.workspacetools.workspaceUnavailable", nil)
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return problemKey[bool]("WORKSPACE_UNAVAILABLE", "err.workspacetools.workspaceUnavailable", nil)
	}
	if err := platform.OpenDirectory(dir); err != nil {
		return problemKey[bool]("OPEN_FAILED", "err.workspacetools.openFailed", nil)
	}
	return success(true)
}

// fallbackLicenseSummary is the built-in notice used in development, where the
// packaged THIRD_PARTY_LICENSES.md is absent.
func fallbackLicenseSummary() string {
	return locales.T("license.fallback", nil)
}

// GetLicenseSummary returns the license and third-party notice text for the
// settings dialog. Release and scripted builds embed LICENSE and the generated
// THIRD_PARTY_LICENSES.md directly into relayloom.exe; uninjected development
// runs fall back to nearby files and then to a short built-in notice.
func (s *WorkspaceService) GetLicenseSummary(_ context.Context) Result[string] {
	if text, ok := embeddedLicenseBundle(); ok {
		return success(text)
	}
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "THIRD_PARTY_LICENSES.md"))
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(wd, "THIRD_PARTY_LICENSES.md"),
			filepath.Join(wd, "licenses", "THIRD-PARTY-NOTICES.md"))
	}
	for _, path := range candidates {
		if text, ok := readLicenseFile(path); ok {
			return success(text)
		}
	}
	return success(fallbackLicenseSummary())
}

// DesktopIntegrationStatus reports the current Windows Start Menu shortcut and
// login autostart registration state.
type DesktopIntegrationStatus struct {
	StartMenuShortcut bool `json:"startMenuShortcut"`
	AutoStart         bool `json:"autoStart"`
}

// ReconcileDesktopIntegration refreshes any already-enabled Start Menu shortcut
// or login autostart entry to point at the current executable path. Disabled
// entries are never created.
func ReconcileDesktopIntegration() error {
	return platform.DefaultDesktopIntegration().Reconcile()
}

func (s *WorkspaceService) desktopIntegration() *platform.DesktopIntegration {
	if s.integration != nil {
		return s.integration
	}
	return platform.DefaultDesktopIntegration()
}

// GetDesktopIntegration returns whether the Start Menu shortcut and login
// autostart entry are currently enabled.
func (s *WorkspaceService) GetDesktopIntegration(_ context.Context) Result[DesktopIntegrationStatus] {
	state, err := s.desktopIntegration().Status()
	if err != nil {
		return problemKey[DesktopIntegrationStatus]("INTEGRATION_READ_FAILED", "err.workspacetools.integrationReadFailed", nil)
	}
	return success(DesktopIntegrationStatus{
		StartMenuShortcut: state.StartMenuShortcut,
		AutoStart:         state.AutoStart,
	})
}

// SetStartMenuShortcut creates or removes Relayloom's Start Menu shortcut.
func (s *WorkspaceService) SetStartMenuShortcut(_ context.Context, enabled bool) Result[DesktopIntegrationStatus] {
	state, err := s.desktopIntegration().SetStartMenuShortcut(enabled)
	if err != nil {
		return problemKey[DesktopIntegrationStatus]("SHORTCUT_UPDATE_FAILED", "err.workspacetools.shortcutUpdateFailed", nil)
	}
	return success(DesktopIntegrationStatus{
		StartMenuShortcut: state.StartMenuShortcut,
		AutoStart:         state.AutoStart,
	})
}

// SetAutoStart creates or removes Relayloom's HKCU Run autostart (--tray) entry.
func (s *WorkspaceService) SetAutoStart(_ context.Context, enabled bool) Result[DesktopIntegrationStatus] {
	state, err := s.desktopIntegration().SetAutoStart(enabled)
	if err != nil {
		return problemKey[DesktopIntegrationStatus]("AUTOSTART_UPDATE_FAILED", "err.workspacetools.autoStartUpdateFailed", nil)
	}
	return success(DesktopIntegrationStatus{
		StartMenuShortcut: state.StartMenuShortcut,
		AutoStart:         state.AutoStart,
	})
}

// CleanupSystemTraces removes the Start Menu shortcut and autostart registry
// entry. When revealDataDir is true and the data directory exists, Explorer is
// opened with the data directory selected so the user can delete it after quitting.
func (s *WorkspaceService) CleanupSystemTraces(_ context.Context, revealDataDir bool) Result[DesktopIntegrationStatus] {
	state, err := s.desktopIntegration().Cleanup()
	if err != nil {
		return problemKey[DesktopIntegrationStatus]("CLEANUP_FAILED", "err.workspacetools.cleanupFailed", nil)
	}
	if revealDataDir {
		dir := strings.TrimSpace(s.dataDir)
		if dir != "" {
			if info, statErr := os.Stat(dir); statErr == nil && info.IsDir() {
				if openErr := platform.RevealInExplorer(dir); openErr != nil {
					return problemKey[DesktopIntegrationStatus]("OPEN_FAILED", "err.workspacetools.openFailed", nil)
				}
			}
		}
	}
	return success(DesktopIntegrationStatus{
		StartMenuShortcut: state.StartMenuShortcut,
		AutoStart:         state.AutoStart,
	})
}

func readLicenseFile(path string) (string, bool) {
	file, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, licenseReadLimit))
	if err != nil || len(strings.TrimSpace(string(data))) == 0 {
		return "", false
	}
	return string(data), true
}
