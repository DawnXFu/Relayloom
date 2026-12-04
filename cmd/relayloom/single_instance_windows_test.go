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
	}, func(err error) { reported <- err })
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
	}, func(err error) { reported <- err })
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
