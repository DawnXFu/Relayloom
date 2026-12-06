package main

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strconv"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"
)

var setDWMWindowAttribute = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")

// The asset middleware authenticates the host and WebView before this handler runs.
func withTitleBarAppearance(next http.Handler, mainWindow func() *application.WebviewWindow) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/relayloom/title-bar" {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		window := mainWindow()
		if window == nil || r.Header.Get("Origin") != desktopOrigin ||
			r.Header.Get("X-Wails-Window-Id") != strconv.FormatUint(uint64(window.ID()), 10) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || contentType != "application/json" {
			http.Error(w, "JSON body required", http.StatusUnsupportedMediaType)
			return
		}
		var appearance struct {
			Scheme string `json:"scheme"`
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64))
		if err != nil || json.Unmarshal(body, &appearance) != nil ||
			(appearance.Scheme != "light" && appearance.Scheme != "dark") {
			http.Error(w, "invalid appearance", http.StatusBadRequest)
			return
		}

		applied := application.InvokeSyncWithResult(func() bool {
			hwnd := window.NativeWindow()
			if hwnd == nil {
				return false
			}
			const (
				useImmersiveDarkMode = 20
				captionColor         = 35
				textColor            = 36
			)
			// COLORREF stores bytes in BGR order. Match the workbench top bar.
			enabled, caption, foreground := uint32(0), uint32(0xFFFFFF), uint32(0x362416)
			if appearance.Scheme == "dark" {
				enabled = 1
				caption, foreground = 0x332318, 0xF7EDE5
			}
			set := func(attribute uintptr, value uint32) bool {
				result, _, _ := setDWMWindowAttribute.Call(uintptr(hwnd), attribute,
					uintptr(unsafe.Pointer(&value)), unsafe.Sizeof(value))
				return result == 0
			}
			set(useImmersiveDarkMode, enabled)
			captionApplied := set(captionColor, caption)
			return set(textColor, foreground) && captionApplied
		})
		if !applied {
			http.Error(w, "title bar appearance unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
