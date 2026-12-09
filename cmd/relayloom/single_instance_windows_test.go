package main

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"
)

func TestDesktopInstanceSignalsBeforeWindowExists(t *testing.T) {
	const childName = "RELAYLOOM_TEST_ACTIVATION_EVENT"
	if name := os.Getenv(childName); name != "" {
		allowed := false
		handle, first, err := claimDesktopInstance(name, func() { allowed = true })
		if err != nil || first || handle != 0 || !allowed {
			t.Fatalf("secondary claim: %v, %v, %v, %v", handle, first, err, allowed)
		}
		return
	}
	name := `Local\Relayloom.Test.` + uuid.NewString()
	owner, first, err := claimDesktopInstance(name, func() { t.Fatal("first claim called secondary hook") })
	if err != nil || !first {
		t.Fatalf("primary claim: %v, %v", first, err)
	}
	defer windows.CloseHandle(owner)
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestDesktopInstanceSignalsBeforeWindowExists$")
	cmd.Env = append(os.Environ(), childName+"="+name)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("secondary failed: %v\n%s", err, output)
	}
	status, err := windows.WaitForSingleObject(owner, uint32(time.Second/time.Millisecond))
	if err != nil || status != windows.WAIT_OBJECT_0 {
		t.Fatalf("startup activation was lost: %v, %v", status, err)
	}
	status, err = windows.WaitForSingleObject(owner, 0)
	if err != nil || status != uint32(windows.WAIT_TIMEOUT) {
		t.Fatalf("activation did not reset: %v, %v", status, err)
	}
}

// TestWatchActivationReportsWaitFailure drives the WaitForMultipleObjects error
// branch through the injected wait function and asserts it is reported instead
// of ending the watcher silently.
func TestWatchActivationReportsWaitFailure(t *testing.T) {
	reported := make(chan error, 1)
	stop, err := watchActivation(0, closedSignal(), func() {
		t.Fatal("restore ran after the wait failed")
	}, func([]windows.Handle) (uint32, error) {
		return 0, errors.New("wait failed")
	}, func(err error) { reported <- err }, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("start activation watcher: %v", err)
	}
	defer stop()
	select {
	case failure := <-reported:
		if !strings.Contains(failure.Error(), "wait for desktop activation") || !strings.Contains(failure.Error(), "wait failed") {
			t.Fatalf("unexpected report: %v", failure)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("activation wait failure was not reported")
	}
}

// TestWatchActivationReportsUnexpectedStatus covers a successful wait that
// returns an index the watcher does not recognise.
func TestWatchActivationReportsUnexpectedStatus(t *testing.T) {
	reported := make(chan error, 1)
	stop, err := watchActivation(0, closedSignal(), func() {
		t.Fatal("restore ran on an unexpected wait status")
	}, func([]windows.Handle) (uint32, error) {
		return windows.WAIT_OBJECT_0 + 2, nil
	}, func(err error) { reported <- err }, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("start activation watcher: %v", err)
	}
	defer stop()
	select {
	case failure := <-reported:
		if !strings.Contains(failure.Error(), "unexpected status") {
			t.Fatalf("unexpected report: %v", failure)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("unexpected activation wait status was not reported")
	}
}

func closedSignal() <-chan struct{} {
	signal := make(chan struct{})
	close(signal)
	return signal
}

type windowCalls []string

func (w *windowCalls) Show() application.Window { *w = append(*w, "show"); return nil }
func (w *windowCalls) Restore()                 { *w = append(*w, "restore") }
func (w *windowCalls) Focus()                   { *w = append(*w, "focus") }

func TestRestoreMainWindowShowsBeforeFocusing(t *testing.T) {
	var window windowCalls
	restoreMainWindow(&window)
	if !slices.Equal(window, []string{"show", "restore", "focus"}) {
		t.Fatalf("window operations: %v", window)
	}
}

func TestParseLaunchOptions(t *testing.T) {
	cases := []struct {
		name string
		args []string
		tray bool
	}{
		{name: "default", args: nil, tray: false},
		{name: "double-dash tray", args: []string{"--tray"}, tray: true},
		{name: "single-dash tray", args: []string{"-tray"}, tray: true},
		{name: "mixed args", args: []string{"--other", "--tray"}, tray: true},
		{name: "unrelated args", args: []string{"--version"}, tray: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseLaunchOptions(tc.args); got.startInTray != tc.tray {
				t.Fatalf("parseLaunchOptions(%v).startInTray = %v, want %v", tc.args, got.startInTray, tc.tray)
			}
		})
	}
}

func TestSecondaryTrayLaunchDoesNotWakePrimary(t *testing.T) {
	const childName = "RELAYLOOM_TEST_TRAY_NO_WAKE"
	if name := os.Getenv(childName); name != "" {
		handle, first, err := claimDesktopInstanceWithWake(name, func() {
			t.Fatal("secondary tray launch called allowFocus")
		}, false)
		if err != nil || first || handle != 0 {
			t.Fatalf("secondary tray claim: %v, %v, %v", handle, first, err)
		}
		return
	}
	name := `Local\Relayloom.Test.` + uuid.NewString()
	owner, first, err := claimDesktopInstanceWithWake(name, func() { t.Fatal("first claim called secondary hook") }, true)
	if err != nil || !first {
		t.Fatalf("primary claim: %v, %v", first, err)
	}
	defer windows.CloseHandle(owner)
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSecondaryTrayLaunchDoesNotWakePrimary$")
	cmd.Env = append(os.Environ(), childName+"="+name)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("secondary failed: %v\n%s", err, output)
	}
	status, err := windows.WaitForSingleObject(owner, 0)
	if err != nil || status != uint32(windows.WAIT_TIMEOUT) {
		t.Fatalf("secondary tray launch unexpectedly signaled primary: %v, %v", status, err)
	}
}

func TestWatchActivationReadyImmediatelyWhenStartedInTray(t *testing.T) {
	firstShow, signalFirstShow := newStartupVisibilitySignal(true)
	defer signalFirstShow()
	restored := make(chan struct{}, 1)
	event, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(event)
	stop, err := watchActivation(event, firstShow, func() {
		restored <- struct{}{}
	}, waitForActivation, reportActivationFailure, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("start activation watcher: %v", err)
	}
	defer stop()
	if err := windows.SetEvent(event); err != nil {
		t.Fatal(err)
	}
	select {
	case <-restored:
	case <-time.After(5 * time.Second):
		t.Fatal("activation did not trigger when started hidden in tray")
	}
}

func TestStartupVisibilitySignalWaitsUntilSignaledWhenWindowed(t *testing.T) {
	firstShow, signalFirstShow := newStartupVisibilitySignal(false)
	select {
	case <-firstShow:
		t.Fatal("windowed startup signal closed before first show")
	default:
	}
	signalFirstShow()
	signalFirstShow()
	select {
	case <-firstShow:
	default:
		t.Fatal("windowed startup signal did not close after signalFirstShow")
	}
}
