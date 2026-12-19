package desktop

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/application/gateway"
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
	tasksService     *TasksService
	sourceService    *SourceService
	configService    *ConfigService
	services         []application.Service
	profile          string
	shutdown         sync.Once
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
	tasksService := NewTasksService(workspaceService)
	sourceService := NewSourceService(workspaceService)
	configService := NewConfigService(workspaceService)
	services := []application.Service{
		application.NewService(workspaceService),
		application.NewService(tasksService),
		application.NewService(sourceService),
		application.NewService(NewPolicyService(workspaceService)),
		application.NewService(configService),
	}
	return &Host{
		workspace:        workspace,
		workspaceService: workspaceService,
		tasksService:     tasksService,
		sourceService:    sourceService,
		configService:    configService,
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

// TrayState describes the local subscription listener status shown in the
// native desktop system tray. Kept on Host (outside Wails-bound services) so
// cmd/relayloom never reaches into infrastructure packages or drifts bindings.
// ExternalAccess reports that the listener answers on every IPv4 interface,
// which is what the tooltip advertises instead of the loopback address.
type TrayState struct {
	Listening      bool
	Port           int
	ExternalAccess bool
	BindHost       string
}

// WorkspaceService returns the service that owns the workspace lifecycle. The
// host keeps it so the command can wire the tray, language switching and the
// close-to-tray window hook.
func (h *Host) WorkspaceService() *WorkspaceService {
	return h.workspaceService
}

// TrayState returns the current local subscription listener status for native
// tray chrome. The scope comes from the gateway snapshot the status carries, so
// the tooltip advertises the address the socket really serves rather than the
// one the request asked for.
func (h *Host) TrayState(ctx context.Context) TrayState {
	res := h.configService.GetSubscriptionServerStatus(ctx)
	if !res.OK || res.Data == nil {
		return TrayState{}
	}
	return TrayState{
		Listening:      res.Data.State == "enabled",
		Port:           res.Data.Port,
		ExternalAccess: gateway.BindScope(res.Data.ActualScope).IsExternal(),
		BindHost:       res.Data.ActualHost,
	}
}

// OnTrayStateChanged registers a callback invoked whenever the local
// subscription listener binds, fails or stops.
func (h *Host) OnTrayStateChanged(fn func(TrayState)) {
	h.configService.setTrayStateHook(fn)
}

// RetrySubscriptionListener re-arms the local subscription endpoint from the
// saved workspace settings.
func (h *Host) RetrySubscriptionListener(ctx context.Context) {
	_ = h.configService.RebindSubscriptionServer(ctx)
}

// OpenDataDir reveals the workspace directory in the OS file manager.
func (h *Host) OpenDataDir(ctx context.Context) {
	_ = h.workspaceService.OpenDataDir(ctx)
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

// PrepareShutdown releases every resource that outlives the process — the
// loopback subscription listener, the running detection probe, the source
// refresh loop and any kernel install child process — without waiting for the
// Wails service drain. Quitting calls it before app.Quit so a relaunch that
// starts while the old process is still tearing down does not find its own
// previous process holding the subscription port.
func (h *Host) PrepareShutdown() {
	h.shutdown.Do(func() {
		h.configService.prepareShutdown()
		h.tasksService.prepareShutdown()
		h.sourceService.prepareShutdown()
		h.workspaceService.cancelAllKernelInstalls()
	})
}

// Close releases the workspace database and its file locks. It runs the
// prepared shutdown first so closing a host directly is as complete as
// quitting the application.
func (h *Host) Close() error {
	h.PrepareShutdown()
	return h.workspace.Close()
}
