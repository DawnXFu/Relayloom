package main

import (
	"errors"
	"fmt"
	"log"
	"sync"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"
)

const mainWindowClass = "Relayloom.Desktop.Window"

var (
	procFindWindowW              = user32.NewProc("FindWindowW")
	procAllowSetForegroundWindow = user32.NewProc("AllowSetForegroundWindow")
)

func desktopInstanceName() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return `Local\Relayloom.Desktop.Activate.` + user.User.Sid.String(), nil
}

// The first process owns the named auto-reset event until shutdown. A second
// process signals it and exits without reaching workspace or WebView2 setup.
// Windows retains a pending signal while the main window is still starting.
func claimDesktopInstance(name string, allowFocus func()) (windows.Handle, bool, error) {
	eventName, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, false, err
	}
	handle, err := windows.CreateEvent(nil, 0, 0, eventName)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		defer windows.CloseHandle(handle)
		allowFocus()
		return 0, false, windows.SetEvent(handle)
	}
	return handle, err == nil, err
}

func allowMainWindowFocus() {
	class, err := windows.UTF16PtrFromString(mainWindowClass)
	if err != nil {
		return
	}
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(class)), 0)
	if hwnd == 0 {
		return
	}
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(windows.HWND(hwnd), &pid); err == nil && pid != 0 {
		procAllowSetForegroundWindow.Call(uintptr(pid))
	}
}

func watchDesktopActivation(activation windows.Handle, firstShow <-chan struct{}, restore func()) (func(), error) {
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, fmt.Errorf("create desktop activation stop event: %w", err)
	}
	done := make(chan struct{})
	cancelled := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-cancelled:
			return
		case <-firstShow:
		}
		for {
			result, err := windows.WaitForMultipleObjects([]windows.Handle{stop, activation}, false, windows.INFINITE)
			if err != nil {
				log.Printf("wait for desktop activation: %v", err)
				return
			}
			if result != windows.WAIT_OBJECT_0+1 {
				return
			}
			application.InvokeAsync(restore)
		}
	}()
	return sync.OnceFunc(func() {
		close(cancelled)
		_ = windows.SetEvent(stop)
		<-done
		_ = windows.CloseHandle(stop)
	}), nil
}

type restorableWindow interface {
	Show() application.Window
	Restore()
	Focus()
}

func restoreMainWindow(window restorableWindow) {
	window.Show()
	window.Restore()
	window.Focus()
}
