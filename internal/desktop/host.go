package desktop

import (
	"context"
	"errors"
	"fmt"

	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/infrastructure/kernel"
	"relayloom/internal/infrastructure/sqlite"
)

// Host is the assembled desktop application: the open workspace, its Wails
// services and the WebView2 profile directory. OpenHost is the single assembly
// entry point for cmd/relayloom, so the command depends on this package instead
// of reaching into infrastructure/sqlite or infrastructure/kernel directly.
type Host struct {
	workspace        *sqlite.Workspace
	workspaceService *WorkspaceService
	services         []application.Service
	profile          string
}

// OpenHost opens the workspace under dataDir and assembles everything the
// Wails application needs. On failure the partially opened workspace is closed
// before the error is returned, so the caller only has to Close a host it
// received.
func OpenHost(ctx context.Context, dataDir string) (*Host, error) {
	workspace, err := sqlite.OpenWorkspace(ctx, dataDir)
	if err != nil {
		return nil, fmt.Errorf("open workspace: %w", err)
	}
	host, err := newHost(workspace, dataDir)
	if err != nil {
		return nil, errors.Join(err, workspace.Close())
	}
	return host, nil
}

func newHost(workspace *sqlite.Workspace, dataDir string) (*Host, error) {
	profile, err := workspace.WebViewProfile()
	if err != nil {
		return nil, fmt.Errorf("prepare WebView2 profile: %w", err)
	}
	registerDesktopEvents()
	workspaceService := NewWorkspaceServiceWithDir(workspace, dataDir)
	services := []application.Service{
		application.NewService(workspaceService),
		application.NewService(NewTasksService(workspaceService)),
		application.NewService(NewSourceService(workspaceService)),
		application.NewService(NewPolicyService(workspaceService)),
		application.NewService(NewConfigService(workspaceService)),
	}
	return &Host{
		workspace:        workspace,
		workspaceService: workspaceService,
		services:         services,
		profile:          profile,
	}, nil
}

// registerDesktopEvents declares every event the frontend subscribes to. Wails
// requires the names to be registered before the application emits them.
func registerDesktopEvents() {
	application.RegisterEvent[ChangeEvent]("workspace.changed")
	application.RegisterEvent[ChangeEvent]("definition.changed")
	application.RegisterEvent[ChangeEvent]("source.refresh.changed")
	application.RegisterEvent[ChangeEvent]("target.generation.changed")
	application.RegisterEvent[ChangeEvent]("delivery.changed")
	application.RegisterEvent[ChangeEvent]("task.changed")
	application.RegisterEvent[ChangeEvent]("diagnostics.changed")
	application.RegisterEvent[ChangeEvent]("activity.logged")
	application.RegisterEvent[kernel.InstallProgress]("kernel.install.progress")
}

// WorkspaceService returns the service that owns the workspace lifecycle. The
// host keeps it so the command can wire the tray, language switching and the
// close-to-tray window hook.
func (h *Host) WorkspaceService() *WorkspaceService {
	return h.workspaceService
}

// Services returns the Wails service list, in the order the application
// registers it.
func (h *Host) Services() []application.Service {
	return h.services
}

// WebViewProfile returns the WebView2 user data directory prepared while the
// workspace was opened.
func (h *Host) WebViewProfile() string {
	return h.profile
}

// Close releases the workspace database and its file locks.
func (h *Host) Close() error {
	return h.workspace.Close()
}
