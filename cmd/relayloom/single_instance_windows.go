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
	return claimDesktopInstanceWithWake(name, allowFocus, true)
}

func claimDesktopInstanceWithWake(name string, allowFocus func(), wakeExisting bool) (windows.Handle, bool, error) {
	eventName, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, false, err
	}
	handle, err := windows.CreateEvent(nil, 0, 0, eventName)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		defer windows.CloseHandle(handle)
		if !wakeExisting {
			return 0, false, nil
		}
		allowFocus()
		return 0, false, windows.SetEvent(handle)
	}
	return handle, err == nil, err
}

func newStartupVisibilitySignal(startInTray bool) (<-chan struct{}, func()) {
	firstShow := make(chan struct{})
	signal := sync.OnceFunc(func() { close(firstShow) })
	if startInTray {
		signal()
	}
	return firstShow, signal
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

// activationWait performs one blocking wait on the stop and activation events.
// It is injectable so a test can force the failure branch without provoking a
// real Win32 error.
type activationWait func(handles []windows.Handle) (uint32, error)

func waitForActivation(handles []windows.Handle) (uint32, error) {
	return windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
}

// reportActivationFailure surfaces a lost activation watcher. Production logs
// it; a test can capture it to assert the failure is reported rather than
// silently ending the goroutine.
func reportActivationFailure(err error) {
	log.Printf("%v", err)
}

func watchDesktopActivation(activation windows.Handle, firstShow <-chan struct{}, restore func()) (func(), error) {
	return watchActivation(activation, firstShow, restore, waitForActivation, reportActivationFailure, application.InvokeAsync)
}

func watchActivation(activation windows.Handle, firstShow <-chan struct{}, restore func(), wait activationWait, report func(error), dispatch func(func())) (func(), error) {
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
			result, err := wait([]windows.Handle{stop, activation})
			if err != nil {
				report(fmt.Errorf("wait for desktop activation: %w", err))
				return
			}
			switch result {
			case windows.WAIT_OBJECT_0:
				return
			case windows.WAIT_OBJECT_0 + 1:
				dispatch(restore)
			default:
				report(fmt.Errorf("wait for desktop activation: unexpected status %#x", result))
				return
			}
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
