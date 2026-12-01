//go:build windows

package locales

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetUserDefaultLocaleName = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetUserDefaultLocaleName")

// systemLocale reads the Windows display language. Wails hosts the UI in
// WebView2, whose navigator.language derives from the same setting, so the tray
// menu and the rendered page agree on what "follow system" means.
func systemLocale() string {
	buffer := make([]uint16, 85) // LOCALE_NAME_MAX_LENGTH
	length, _, _ := procGetUserDefaultLocaleName.Call(uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	if length == 0 {
		return Default
	}
	return Normalize(windows.UTF16ToString(buffer[:length-1]))
}
