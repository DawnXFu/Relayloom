package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"golang.org/x/sys/windows"

	"relayloom/frontend"
	"relayloom/internal/desktop"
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

type launchOptions struct {
	startInTray bool
}

func parseLaunchOptions(args []string) launchOptions {
	var opts launchOptions
	for _, arg := range args {
		if arg == "--tray" || arg == "-tray" {
			opts.startInTray = true
		}
	}
	return opts
}

func run() error {
	opts := parseLaunchOptions(os.Args[1:])
	locales.SetActive(locales.Resolve(locales.Auto))
	name, err := desktopInstanceName()
	if err != nil {
		return fmt.Errorf("identify desktop instance: %w", err)
	}
	activation, first, err := claimDesktopInstanceWithWake(name, allowMainWindowFocus, !opts.startInTray)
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
	if err := desktop.ReconcileDesktopIntegration(); err != nil {
		log.Printf("reconcile desktop integration: %v", err)
	}
	return runWorkspace(filepath.Join(localData, "Relayloom"), activation, opts.startInTray)
}

func runWorkspace(directory string, activation windows.Handle, startInTray bool) (err error) {
	host, err := desktop.OpenHost(context.Background(), directory)
	if err != nil {
		return fmt.Errorf("workspace startup refused: %w", err)
	}
	defer func() { err = errors.Join(err, host.Close()) }()
	workspaceService := host.WorkspaceService()
	var window *application.WebviewWindow
	var tray *desktopTray
	app := application.New(application.Options{
		Name: "Relayloom",
		Icon: trayIcon(),
		Assets: application.AssetOptions{
			Handler: withTrayActions(withTitleBarAppearance(application.BundledAssetFileServer(frontend.Assets), func() *application.WebviewWindow {
				return window
			}), func() *desktopTray {
				return tray
			}), Middleware: desktopAssets, DisableLogging: true,
		},
		Windows:  application.WindowsOptions{WndClass: mainWindowClass, WebviewUserDataPath: host.WebViewProfile(), DisableQuitOnLastWindowClosed: true},
		Services: host.Services(),
	})
	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "Relayloom", Width: 1280, Height: 800, MinWidth: 800, MinHeight: 600, URL: "/",
		Hidden:           startInTray,
		BackgroundColour: application.NewRGB(249, 250, 252),
		Windows:          application.WindowsWindow{Theme: application.Light},
	})
	quitApp := sync.OnceFunc(func() {
		if tray != nil {
			tray.Destroy()
		}
		// Release the loopback listener, the running probe and the kernel
		// children before Wails starts draining services. The drain waits for
		// each service, and holding the subscription port through that wait is
		// what made an immediate relaunch collide with its own previous
		// process.
		host.PrepareShutdown()
		// Hard safety net: if Wails/WebView2 ever stalls during teardown on
		// Windows, release handles and exit so no headless zombie remains.
		time.AfterFunc(5*time.Second, func() {
			_ = host.Close()
			_ = windows.CloseHandle(activation)
			os.Exit(0)
		})
		app.Quit()
	})
	workspaceService.OnQuit = quitApp
	window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		if workspaceService.CloseToTray(context.Background()) {
			event.Cancel()
			window.Hide()
			return
		}
		quitApp()
	})
	firstShow, signalFirstShow := newStartupVisibilitySignal(startInTray)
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
	// The tray is built before the page loads, so the stored preference is
	// resolved here; later changes arrive through the workspace listener.
	locales.SetActive(desktop.StartupLanguage(context.Background(), workspaceService))
	tray = newDesktopTray(app, host, restore, quitApp)
	host.OnTrayStateChanged(func(state desktop.TrayState) {
		tray.UpdateState(state)
	})
	workspaceService.OnLanguageChanged = func(locale string) {
		locales.SetActive(locale)
		tray.RefreshLocale()
	}
	return app.Run()
}
