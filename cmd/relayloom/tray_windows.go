package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"relayloom/internal/desktop"
	"relayloom/locales"
)

// appVersion is the identifier shown in the tray's right-click menu. Both build
// flows override it with -X main.appVersion=<version> in the linker flags: the
// release flow passes the release version, the build flow passes a
// 0.0.0-dev+<commit> string. An unstamped `go build` must not claim a release.
var appVersion = "0.0.0-dev"

//go:embed tray_icon.png
var trayIconPNG []byte

const (
	// trayPopoverRoute is the frontend entry point for the frameless popover.
	// It renders the configuration switcher and the enabled subscription list
	// instead of the full window.
	trayPopoverRoute = "/?tray=1"
	// trayPopoverWidth and trayPopoverHeight size that popover so the switcher
	// chrome and the subscription rows fit without a scrollbar.
	trayPopoverWidth  = 352
	trayPopoverHeight = 340
	// trayPopoverOffset is the gap in pixels between the tray icon and the
	// popover it opens.
	trayPopoverOffset = 8
)

// trayClickDebounce absorbs the click on the tray icon that arrives right
// after the popover hid itself on focus loss: without it the popover would
// close and immediately reopen.
const trayClickDebounce = 250 * time.Millisecond

func trayIcon() []byte {
	return trayIconPNG
}

// trayTooltipFor renders the tray tooltip for one listener state. The ready row
// is authored with the loopback address because that is the default scope; an
// endpoint exposed on every IPv4 interface advertises the wildcard address the
// user's other devices actually connect to, so the tooltip never points a phone
// at 127.0.0.1.
func trayTooltipFor(state desktop.TrayState) string {
	if state.Port <= 0 {
		return locales.T("tray.tooltip", nil)
	}
	params := map[string]string{"port": strconv.Itoa(state.Port)}
	if !state.Listening {
		return locales.T("tray.tooltipAttention", params)
	}
	ready := locales.T("tray.tooltipReady", params)
	if state.ExternalAccess {
		host := state.BindHost
		if host == "" {
			host = "0.0.0.0"
		}
		return strings.ReplaceAll(ready, "127.0.0.1:", host+":")
	}
	return ready
}

// trayMenuActions are the native commands the right-click menu dispatches.
type trayMenuActions struct {
	open          func()
	openDataDir   func()
	retryListener func()
	quit          func()
}

// trayMenu keeps the native right-click menu together with the rows whose
// label or visibility tracks the listener state and the active locale. Keeping
// the item pointers lets UpdateState and RefreshLocale relabel in place instead
// of rebuilding the menu, so the click handlers survive every refresh.
type trayMenu struct {
	menu        *application.Menu
	open        *application.MenuItem
	openDataDir *application.MenuItem
	retry       *application.MenuItem
	version     *application.MenuItem
	quit        *application.MenuItem
}

// newTrayMenu builds the native tray menu: the primary window action first, the
// workspace and listener maintenance rows next, then the read-only version row
// and quit.
func newTrayMenu(actions trayMenuActions) *trayMenu {
	menu := application.NewMenu()
	m := &trayMenu{menu: menu}

	m.open = menu.Add(locales.T("tray.open", nil))
	m.open.OnClick(func(*application.Context) { actions.open() })
	menu.AddSeparator()

	m.openDataDir = menu.Add(locales.T("tray.openDataDir", nil))
	m.openDataDir.OnClick(func(*application.Context) { actions.openDataDir() })
	m.retry = menu.Add(locales.T("tray.retryListener", nil))
	m.retry.OnClick(func(*application.Context) { actions.retryListener() })
	menu.AddSeparator()

	// The version row is a status badge, not a command, so it stays disabled.
	m.version = menu.Add(trayVersionLabel())
	m.version.SetEnabled(false)
	m.quit = menu.Add(locales.T("tray.quit", nil))
	m.quit.OnClick(func(*application.Context) { actions.quit() })

	return m
}

// trayVersionLabel renders the disabled status row, e.g. "Version 0.1.0".
func trayVersionLabel() string {
	return locales.T("tray.version", map[string]string{"version": appVersion})
}

// apply relabels every row, re-hides the state-dependent ones and pushes the
// result to the native menu. Menu.Update is a no-op without a running
// application, which keeps the menu inspectable from tests.
func (m *trayMenu) apply(state desktop.TrayState) {
	m.open.SetLabel(locales.T("tray.open", nil))
	m.openDataDir.SetLabel(locales.T("tray.openDataDir", nil))
	m.retry.SetLabel(locales.T("tray.retryListener", nil))
	// Retrying only makes sense while the loopback listener is down and a port
	// is already configured.
	m.retry.SetHidden(state.Listening || state.Port <= 0)
	m.version.SetLabel(trayVersionLabel())
	m.quit.SetLabel(locales.T("tray.quit", nil))
	m.menu.Update()
}

type desktopTray struct {
	mu            sync.Mutex
	destroyed     bool
	state         desktop.TrayState
	lastLostFocus time.Time
	tray          *application.SystemTray
	popover       *application.WebviewWindow
	menu          *trayMenu
	restore       func()
	quit          func()
}

func newDesktopTray(app *application.App, host *desktop.Host, restore, quit func()) *desktopTray {
	popover := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "tray-popover",
		Title:            "Relayloom",
		URL:              trayPopoverRoute,
		Width:            trayPopoverWidth,
		Height:           trayPopoverHeight,
		DisableResize:    true,
		Frameless:        true,
		AlwaysOnTop:      true,
		Hidden:           true,
		HideOnFocusLost:  true,
		HideOnEscape:     true,
		BackgroundColour: application.NewRGB(255, 255, 255),
		Windows: application.WindowsWindow{
			HiddenOnTaskbar: true,
			Theme:           application.SystemDefault,
		},
	})
	popover.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		event.Cancel()
		popover.Hide()
	})

	tray := app.SystemTray.New()
	tray.SetIcon(trayIcon())
	tray.SetTooltip(locales.T("tray.tooltip", nil))
	tray.AttachWindow(popover)
	tray.WindowOffset(trayPopoverOffset)
	tray.WindowDebounce(trayClickDebounce)

	dt := &desktopTray{
		tray:    tray,
		popover: popover,
		restore: restore,
		quit:    quit,
	}
	dt.menu = newTrayMenu(trayMenuActions{
		open:          dt.OpenMain,
		openDataDir:   func() { go host.OpenDataDir(context.Background()) },
		retryListener: func() { go host.RetrySubscriptionListener(context.Background()) },
		quit:          dt.Quit,
	})
	tray.SetMenu(dt.menu.menu)

	// Record when focus loss hides the popover so a click on the tray icon
	// that triggered the focus loss cleanly dismisses instead of reopening.
	popover.OnWindowEvent(events.Common.WindowLostFocus, func(*application.WindowEvent) {
		dt.mu.Lock()
		dt.lastLostFocus = time.Now()
		dt.mu.Unlock()
	})

	// Left click toggles the custom popover; right click dismisses it and opens
	// the native menu; double click restores the main window.
	tray.OnClick(dt.Toggle)
	tray.OnRightClick(dt.ShowMenu)
	tray.OnDoubleClick(dt.OpenMain)

	dt.UpdateState(host.TrayState(context.Background()))
	return dt
}

func (d *desktopTray) Toggle() {
	d.mu.Lock()
	if d.destroyed || d.popover == nil {
		d.mu.Unlock()
		return
	}
	recentlyHidden := time.Since(d.lastLostFocus) < trayClickDebounce
	popover := d.popover
	tray := d.tray
	d.mu.Unlock()

	if recentlyHidden {
		return
	}
	if popover.IsVisible() {
		popover.Hide()
		return
	}
	_ = tray.PositionWindow(popover, trayPopoverOffset)
	popover.Show().Focus()
}

// OpenMain is the double-click and menu entry point: it dismisses the popover
// before restoring the main window so the two never overlap.
func (d *desktopTray) OpenMain() {
	d.Hide()
	if d.restore != nil {
		d.restore()
	}
}

// ShowMenu is the right-click entry point. The frameless popover is hidden
// first so the native menu does not compete with it for focus.
func (d *desktopTray) ShowMenu() {
	d.Hide()
	d.mu.Lock()
	destroyed := d.destroyed
	tray := d.tray
	hasMenu := d.menu != nil
	d.mu.Unlock()
	if destroyed || tray == nil || !hasMenu {
		return
	}
	tray.OpenMenu()
}

// Quit runs the shutdown path owned by the command entry point.
func (d *desktopTray) Quit() {
	d.mu.Lock()
	quit := d.quit
	d.mu.Unlock()
	if quit != nil {
		quit()
	}
}

func (d *desktopTray) Hide() {
	d.mu.Lock()
	popover := d.popover
	destroyed := d.destroyed
	d.mu.Unlock()
	if !destroyed && popover != nil {
		popover.Hide()
	}
}

func (d *desktopTray) popoverWindowID() uint {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.destroyed || d.popover == nil {
		return 0
	}
	return d.popover.ID()
}

// UpdateState refreshes both native surfaces: the tray tooltip and the
// right-click menu labels/visibility. The native calls happen outside the lock
// so a click handler on the main thread can never wait behind a state update
// that is itself waiting for the main thread.
func (d *desktopTray) UpdateState(state desktop.TrayState) {
	d.mu.Lock()
	if d.destroyed {
		d.mu.Unlock()
		return
	}
	d.state = state
	tray := d.tray
	menu := d.menu
	d.mu.Unlock()

	tray.SetTooltip(trayTooltipFor(state))
	if menu != nil {
		menu.apply(state)
	}
}

// RefreshLocale re-renders the tooltip and every menu row in the new locale.
func (d *desktopTray) RefreshLocale() {
	d.mu.Lock()
	if d.destroyed {
		d.mu.Unlock()
		return
	}
	state := d.state
	tray := d.tray
	menu := d.menu
	d.mu.Unlock()

	tray.SetTooltip(trayTooltipFor(state))
	if menu != nil {
		menu.apply(state)
	}
}

func (d *desktopTray) Destroy() {
	d.mu.Lock()
	if d.destroyed {
		d.mu.Unlock()
		return
	}
	d.destroyed = true
	popover := d.popover
	tray := d.tray
	d.mu.Unlock()

	if popover != nil {
		popover.Hide()
	}
	// Destroying the tray also destroys the menu it owns.
	if tray != nil {
		tray.Destroy()
	}
}

// withTrayActions handles native tray-window actions (open main window, hide
// popover) over an internal route authenticated to the tray popover's Wails
// window ID, keeping the /wails/runtime bridge allow-list strictly locked to
// bound service calls.
func withTrayActions(next http.Handler, trayFn func() *desktopTray) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/relayloom/tray-action" {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		tray := trayFn()
		var popoverID uint
		if tray != nil {
			popoverID = tray.popoverWindowID()
		}
		if popoverID == 0 || r.Header.Get("Origin") != desktopOrigin ||
			r.Header.Get("X-Wails-Window-Id") != strconv.FormatUint(uint64(popoverID), 10) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || contentType != "application/json" {
			http.Error(w, "JSON body required", http.StatusUnsupportedMediaType)
			return
		}
		var payload struct {
			Action string `json:"action"`
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64))
		if err != nil || json.Unmarshal(body, &payload) != nil {
			http.Error(w, "invalid tray action", http.StatusBadRequest)
			return
		}
		switch payload.Action {
		case "open":
			go tray.OpenMain()
		case "hide":
			go tray.Hide()
		default:
			http.Error(w, "invalid tray action", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
