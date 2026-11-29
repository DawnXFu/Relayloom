package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"golang.org/x/sys/windows"

	"relayloom/frontend"
	"relayloom/internal/desktop"
	"relayloom/internal/infrastructure/sqlite"
)

func main() {
	if err := run(); err != nil {
		reportStartupError(err)
	}
}

// reportStartupError surfaces a fatal startup failure to the user. The packaged
// binary is built with -H windowsgui (no console), so log.Fatal alone would hide
// the reason; show a native message box before exiting.
func reportStartupError(err error) {
	log.Printf("relayloom startup failed: %v", err)
	showMessageBox("Relayloom 启动失败", err.Error())
	os.Exit(1)
}

var (
	user32          = windows.NewLazySystemDLL("user32.dll")
	procMessageBoxW = user32.NewProc("MessageBoxW")
)

func showMessageBox(caption, text string) {
	captionPtr, err := windows.UTF16PtrFromString(caption)
	if err != nil {
		return
	}
	textPtr, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	const mbOK, mbIconError = 0x00000000, 0x00000010
	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(textPtr)), uintptr(unsafe.Pointer(captionPtr)), mbOK|mbIconError)
}

func run() error {
	localData, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return fmt.Errorf("locate local application data: %w", err)
	}
	return runWorkspace(filepath.Join(localData, "Relayloom-v2"))
}

func runWorkspace(directory string) (err error) {
	workspace, err := sqlite.OpenWorkspace(context.Background(), directory)
	if err != nil {
		return fmt.Errorf("workspace startup refused: %w", err)
	}
	defer func() { err = errors.Join(err, workspace.Close()) }()
	profile, err := workspace.WebViewProfile()
	if err != nil {
		return fmt.Errorf("prepare WebView2 profile: %w", err)
	}
	application.RegisterEvent[desktop.ChangeEvent]("workspace.changed")
	application.RegisterEvent[desktop.ChangeEvent]("definition.changed")
	application.RegisterEvent[desktop.ChangeEvent]("source.refresh.changed")
	application.RegisterEvent[desktop.ChangeEvent]("target.generation.changed")
	application.RegisterEvent[desktop.ChangeEvent]("delivery.changed")
	application.RegisterEvent[desktop.ChangeEvent]("task.changed")
	application.RegisterEvent[desktop.ChangeEvent]("diagnostics.changed")
	workspaceService := desktop.NewWorkspaceService(workspace)
	configService := desktop.NewConfigService(workspaceService)
	app := application.New(application.Options{
		Name: "Relayloom",
		Assets: application.AssetOptions{
			Handler: application.BundledAssetFileServer(frontend.Assets), Middleware: desktopAssets, DisableLogging: true,
		},
		Windows: application.WindowsOptions{WebviewUserDataPath: profile, DisableQuitOnLastWindowClosed: true},
		Services: []application.Service{
			application.NewService(workspaceService),
			application.NewService(desktop.NewTasksService(workspaceService)),
			application.NewService(desktop.NewSourceService(workspaceService)),
			application.NewService(desktop.NewResourcesService(workspaceService)),
			application.NewService(desktop.NewPoliciesService(workspaceService)),
			application.NewService(configService),
			application.NewService(desktop.NewDiagnosticsService(workspaceService, configService)),
		},
	})
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "Relayloom", Width: 1280, Height: 800, URL: "/",
	})
	window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		event.Cancel()
		window.Hide()
	})
	restore := func() { window.Show(); window.Restore(); window.Focus() }
	menu := app.NewMenu()
	menu.Add("打开 Relayloom").OnClick(func(*application.Context) { restore() })
	menu.AddSeparator()
	menu.Add("退出 Relayloom").OnClick(func(*application.Context) { app.Quit() })
	tray := app.SystemTray.New()
	tray.SetIcon(trayIcon()).SetMenu(menu).OnDoubleClick(restore)
	tray.SetTooltip("Relayloom")
	return app.Run()
}
