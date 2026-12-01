package desktop

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"relayloom/locales"
)

const licenseReadLimit = 256 << 10

// openDataDirectory is replaceable in tests so no Explorer window is launched.
var openDataDirectory = func(dir string) error {
	return exec.Command("explorer.exe", dir).Start()
}

// CloseToTray reports whether closing the main window should hide it. The
// default is to keep running in the tray; an explicit "quit" behavior exits.
func (s *WorkspaceService) CloseToTray(ctx context.Context) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	runtime, err := loadRuntimeSettings(ctx, s.workspace)
	if err != nil {
		return true
	}
	return runtime.CloseBehavior != "quit"
}

// OpenDataDir reveals the application data directory in Explorer.
func (s *WorkspaceService) OpenDataDir(_ context.Context) Result[bool] {
	dir := strings.TrimSpace(s.dataDir)
	if dir == "" {
		return problemKey[bool]("WORKSPACE_UNAVAILABLE", "err.workspacetools.workspaceUnavailable", nil)
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return problemKey[bool]("WORKSPACE_UNAVAILABLE", "err.workspacetools.workspaceUnavailable2", nil)
	}
	if err := openDataDirectory(dir); err != nil {
		return problemKey[bool]("OPEN_FAILED", "err.workspacetools.openFailed", nil)
	}
	return success(true)
}

// fallbackLicenseSummary is the built-in notice used in development, where the
// packaged THIRD_PARTY_LICENSES.md is absent.
func fallbackLicenseSummary() string {
	return locales.T("license.fallback", nil)
}

// GetLicenseSummary returns the bundled third-party license text for the
// settings dialog. Reads are capped and fall back to a short built-in notice in
// development where the packaged file is absent.
func (s *WorkspaceService) GetLicenseSummary(_ context.Context) Result[string] {
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "THIRD_PARTY_LICENSES.md"))
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(wd, "THIRD_PARTY_LICENSES.md"),
			filepath.Join(wd, "docs", "implementation", "I18-licenses.md"))
	}
	for _, path := range candidates {
		if text, ok := readLicenseFile(path); ok {
			return success(text)
		}
	}
	return success(fallbackLicenseSummary())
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
