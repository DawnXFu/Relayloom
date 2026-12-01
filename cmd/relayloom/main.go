package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"golang.org/x/sys/windows"

	"relayloom/frontend"
	"relayloom/internal/desktop"
	"relayloom/internal/infrastructure/sqlite"
	"relayloom/locales"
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
	showMessageBox(locales.T("startup.title", nil), err.Error())
	os.Exit(1)
}

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	kernel32             = windows.NewLazySystemDLL("kernel32.dll")
	procMessageBoxW      = user32.NewProc("MessageBoxW")
	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
	procLoadImageW       = user32.NewProc("LoadImageW")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
	procSendMessageW     = user32.NewProc("SendMessageW")
)

// applyWindowIcons gives the window the same icon as the tray. The group icon
// lives in rsrc_windows_amd64.syso under resource ID 3, matching the Wails
// LoadIconWithResourceID / NewIconFromResource ID.
func applyWindowIcons(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	const (
		wmSetIcon  = 0x0080
		imageIcon  = 1
		iconSmall  = 0
		iconBig    = 1
		smCxIcon   = 11
		smCyIcon   = 12
		smCxSmIcon = 49
		smCySmIcon = 50
	)
	instance, _, _ := procGetModuleHandleW.Call(0)
	for _, slot := range []struct {
		kind, cx, cy uintptr
	}{
		{iconSmall, smCxSmIcon, smCySmIcon},
		{iconBig, smCxIcon, smCyIcon},
	} {
		cx, _, _ := procGetSystemMetrics.Call(slot.cx)
		cy, _, _ := procGetSystemMetrics.Call(slot.cy)
		icon, _, _ := procLoadImageW.Call(instance, 3, imageIcon, cx, cy, 0)
		if icon != 0 {
			procSendMessageW.Call(hwnd, wmSetIcon, slot.kind, icon)
		}
	}
}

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
	locales.SetActive(locales.Resolve(locales.Auto))
	name, err := desktopInstanceName()
	if err != nil {
		return fmt.Errorf("identify desktop instance: %w", err)
	}
	activation, first, err := claimDesktopInstance(name, allowMainWindowFocus)
	if err != nil {
		return fmt.Errorf("claim desktop instance: %w", err)
	}
	if !first {
		return nil
	}
	defer windows.CloseHandle(activation)
	localData, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return fmt.Errorf("locate local application data: %w", err)
	}
	return runWorkspace(filepath.Join(localData, "Relayloom-v2"), activation)
}

func runWorkspace(directory string, activation windows.Handle) (err error) {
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
	application.RegisterEvent[desktop.ChangeEvent]("activity.logged")
	workspaceService := desktop.NewWorkspaceServiceWithDir(workspace, directory)
	resourcesService := desktop.NewResourcesService(workspaceService)
	configService := desktop.NewConfigService(workspaceService)
	app := application.New(application.Options{
		Name: "Relayloom",
		Icon: trayIcon(),
		Assets: application.AssetOptions{
			Handler: application.BundledAssetFileServer(frontend.Assets), Middleware: desktopAssets, DisableLogging: true,
		},
		Windows: application.WindowsOptions{WndClass: mainWindowClass, WebviewUserDataPath: profile, DisableQuitOnLastWindowClosed: true},
		Services: []application.Service{
			application.NewService(workspaceService),
			application.NewService(desktop.NewTasksService(workspaceService)),
			application.NewService(desktop.NewSourceService(workspaceService)),
			application.NewService(resourcesService),
			application.NewService(desktop.NewPoliciesService(workspaceService)),
			application.NewService(configService),
			application.NewService(desktop.NewDiagnosticsService(workspaceService, configService)),
		},
	})
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "Relayloom", Width: 1280, Height: 800, MinWidth: 800, MinHeight: 600, URL: "/",
		BackgroundColour: application.NewRGB(249, 250, 252),
		Windows:          application.WindowsWindow{Theme: application.Light},
	})
	window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		if workspaceService.CloseToTray(context.Background()) {
			event.Cancel()
			window.Hide()
			return
		}
		app.Quit()
	})
	firstShow := make(chan struct{})
	signalFirstShow := sync.OnceFunc(func() { close(firstShow) })
	window.RegisterHook(events.Common.WindowShow, func(event *application.WindowEvent) {
		applyWindowIcons(uintptr(window.NativeWindow()))
		signalFirstShow()
	})
	restore := func() { restoreMainWindow(window) }
	stopActivation, err := watchDesktopActivation(activation, firstShow, restore)
	if err != nil {
		return err
	}
	defer stopActivation()
	menu := app.NewMenu()
	openItem := menu.Add(locales.T("tray.open", nil)).OnClick(func(*application.Context) { restore() })
	menu.AddSeparator()
	quitItem := menu.Add(locales.T("tray.quit", nil)).OnClick(func(*application.Context) { app.Quit() })
	tray := app.SystemTray.New()
	tray.SetIcon(trayIcon()).SetMenu(menu).OnDoubleClick(restore)
	tray.SetTooltip(locales.T("tray.tooltip", nil))
	// The tray is built before the page loads, so the stored preference is
	// resolved here; later changes arrive through the workspace listener.
	locales.SetActive(desktop.StartupLanguage(context.Background(), workspaceService))
	openItem.SetLabel(locales.T("tray.open", nil))
	quitItem.SetLabel(locales.T("tray.quit", nil))
	menu.Update()
	workspaceService.OnLanguageChanged = func(locale string) {
		locales.SetActive(locale)
		openItem.SetLabel(locales.T("tray.open", nil))
		quitItem.SetLabel(locales.T("tray.quit", nil))
		menu.Update()
	}
	return app.Run()
}
