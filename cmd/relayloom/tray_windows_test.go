package main

import (
	"bytes"
	"image/png"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/desktop"
	"relayloom/locales"
)

func TestTrayIconIsValid32x32PNG(t *testing.T) {
	img, err := png.Decode(bytes.NewReader(trayIcon()))
	if err != nil {
		t.Fatalf("tray icon decode failed: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 32 || b.Dy() != 32 {
		t.Fatalf("tray icon dimensions = %dx%d, want 32x32", b.Dx(), b.Dy())
	}
}

func TestTrayTooltipReflectsStateAndLocale(t *testing.T) {
	prev := locales.Active()
	t.Cleanup(func() { locales.SetActive(prev) })

	locales.SetActive(locales.Chinese)
	if got := trayTooltipFor(desktop.TrayState{Listening: true, Port: 17891}); !strings.Contains(got, "127.0.0.1:17891") {
		t.Fatalf("unexpected Chinese ready tooltip: %q", got)
	}
	if got := trayTooltipFor(desktop.TrayState{Listening: false, Port: 17891}); !strings.Contains(got, "17891") {
		t.Fatalf("unexpected Chinese attention tooltip: %q", got)
	}

	locales.SetActive(locales.English)
	if got := trayTooltipFor(desktop.TrayState{Listening: true, Port: 17891}); !strings.Contains(got, "127.0.0.1:17891") {
		t.Fatalf("unexpected English ready tooltip: %q", got)
	}
	if got := trayTooltipFor(desktop.TrayState{Listening: false, Port: 17891}); !strings.Contains(got, "17891") {
		t.Fatalf("unexpected English attention tooltip: %q", got)
	}
}

// TestTrayTooltipAdvertisesTheExternalScope covers an endpoint exposed on every
// IPv4 interface: the tooltip must show the address the user's other devices
// reach, because a phone cannot connect to 127.0.0.1 on this machine.
func TestTrayTooltipAdvertisesTheExternalScope(t *testing.T) {
	prev := locales.Active()
	t.Cleanup(func() { locales.SetActive(prev) })

	for _, locale := range []string{locales.Chinese, locales.English} {
		locales.SetActive(locale)
		got := trayTooltipFor(desktop.TrayState{Listening: true, Port: 17891, ExternalAccess: true})
		if !strings.Contains(got, "0.0.0.0:17891") {
			t.Fatalf("%s external tooltip = %q, want the wildcard address", locale, got)
		}
		if strings.Contains(got, "127.0.0.1") {
			t.Fatalf("%s external tooltip still advertises loopback: %q", locale, got)
		}
		concrete := trayTooltipFor(desktop.TrayState{Listening: true, Port: 17891, ExternalAccess: true, BindHost: "10.66.66.4"})
		if !strings.Contains(concrete, "10.66.66.4:17891") {
			t.Fatalf("%s concrete external tooltip = %q, want 10.66.66.4:17891", locale, concrete)
		}
		// A stopped listener shows the port only: the scope is meaningless
		// while nothing serves.
		if got := trayTooltipFor(desktop.TrayState{Port: 17891, ExternalAccess: true}); strings.Contains(got, "0.0.0.0") {
			t.Fatalf("%s stopped tooltip claims a listening address: %q", locale, got)
		}
	}
}

// TestTrayPopoverGeometry pins the popover contract: the configuration
// switcher plus the enabled subscription list must open at 352x340 on its own
// frontend route.
func TestTrayPopoverGeometry(t *testing.T) {
	if trayPopoverRoute != "/?tray=1" {
		t.Fatalf("popover route = %q, want /?tray=1", trayPopoverRoute)
	}
	if trayPopoverWidth != 352 || trayPopoverHeight != 340 {
		t.Fatalf("popover size = %dx%d, want 352x340", trayPopoverWidth, trayPopoverHeight)
	}
	if trayPopoverOffset <= 0 {
		t.Fatalf("popover offset = %d, want a positive gap", trayPopoverOffset)
	}
}

// trayMenuItems lists the rows of the native menu in their display order.
func trayMenuItems(menu *trayMenu) []*application.MenuItem {
	var items []*application.MenuItem
	for index := 0; ; index++ {
		item := menu.menu.ItemAt(index)
		if item == nil {
			return items
		}
		items = append(items, item)
	}
}

// TestTrayMenuLayout asserts the Magpie-style row order and that every row
// carries real dictionary text rather than a fallback key.
func TestTrayMenuLayout(t *testing.T) {
	prev := locales.Active()
	t.Cleanup(func() { locales.SetActive(prev) })

	locales.SetActive(locales.English)
	menu := newTrayMenu(trayMenuActions{})
	items := trayMenuItems(menu)
	if len(items) != 7 {
		t.Fatalf("menu row count = %d, want 7", len(items))
	}
	if !items[1].IsSeparator() || !items[4].IsSeparator() {
		t.Fatalf("separators at rows 1 and 4 expected, got %v and %v", items[1].IsSeparator(), items[4].IsSeparator())
	}
	for _, index := range []int{0, 2, 3, 5, 6} {
		if items[index].IsSeparator() {
			t.Fatalf("row %d should be a command, not a separator", index)
		}
	}
	want := []string{
		"Open Relayloom",
		"",
		"Open data folder",
		"Retry subscription listener",
		"",
		"Version " + appVersion,
		"Quit Relayloom",
	}
	for index, label := range want {
		if label == "" {
			continue
		}
		if got := items[index].Label(); got != label {
			t.Fatalf("row %d label = %q, want %q", index, got, label)
		}
	}
	if items[5].Enabled() {
		t.Fatal("version row must be a disabled status badge")
	}
	if menu.open != items[0] || menu.openDataDir != items[2] || menu.retry != items[3] ||
		menu.version != items[5] || menu.quit != items[6] {
		t.Fatal("menu rows are not bound to the tracked items")
	}
}

// TestTrayMenuRefreshRelabelsInEveryLocale covers the RefreshLocale path: the
// rows must be re-rendered from the active dictionary without being rebuilt.
func TestTrayMenuRefreshRelabelsInEveryLocale(t *testing.T) {
	prev := locales.Active()
	t.Cleanup(func() { locales.SetActive(prev) })

	state := desktop.TrayState{Port: 17891}
	locales.SetActive(locales.Chinese)
	menu := newTrayMenu(trayMenuActions{})
	menu.apply(state)
	wantChinese := []string{"打开 Relayloom", "打开数据目录", "重新监听本机订阅", "版本 " + appVersion, "退出 Relayloom"}
	if got := []string{menu.open.Label(), menu.openDataDir.Label(), menu.retry.Label(), menu.version.Label(), menu.quit.Label()}; !equalStrings(got, wantChinese) {
		t.Fatalf("Chinese menu labels = %q, want %q", got, wantChinese)
	}

	locales.SetActive(locales.English)
	menu.apply(state)
	wantEnglish := []string{"Open Relayloom", "Open data folder", "Retry subscription listener", "Version " + appVersion, "Quit Relayloom"}
	if got := []string{menu.open.Label(), menu.openDataDir.Label(), menu.retry.Label(), menu.version.Label(), menu.quit.Label()}; !equalStrings(got, wantEnglish) {
		t.Fatalf("English menu labels = %q, want %q", got, wantEnglish)
	}
}

// TestTrayMenuRetryRowTracksListenerState keeps the retry command hidden while
// the listener is up or while no port is configured to retry on.
func TestTrayMenuRetryRowTracksListenerState(t *testing.T) {
	menu := newTrayMenu(trayMenuActions{})
	cases := []struct {
		name   string
		state  desktop.TrayState
		hidden bool
	}{
		{"listening", desktop.TrayState{Listening: true, Port: 17891}, true},
		{"no port", desktop.TrayState{}, true},
		{"listener down", desktop.TrayState{Port: 17891}, false},
	}
	for _, tc := range cases {
		menu.apply(tc.state)
		if got := menu.retry.Hidden(); got != tc.hidden {
			t.Fatalf("%s: retry hidden = %v, want %v", tc.name, got, tc.hidden)
		}
	}
}

// TestTrayVersionLabelReflectsBuildVersion covers the -X main.appVersion
// override used by release builds.
func TestTrayVersionLabelReflectsBuildVersion(t *testing.T) {
	prevLocale, prevVersion := locales.Active(), appVersion
	t.Cleanup(func() {
		locales.SetActive(prevLocale)
		appVersion = prevVersion
	})

	if strings.TrimSpace(appVersion) == "" {
		t.Fatal("appVersion must never be empty")
	}
	locales.SetActive(locales.English)
	if got := trayVersionLabel(); got != "Version "+appVersion {
		t.Fatalf("version label = %q, want %q", got, "Version "+appVersion)
	}

	appVersion = "9.9.9"
	if got := trayVersionLabel(); got != "Version 9.9.9" {
		t.Fatalf("overridden version label = %q, want %q", got, "Version 9.9.9")
	}
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range got {
		if got[index] != want[index] {
			return false
		}
	}
	return true
}
