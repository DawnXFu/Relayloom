package main

import (
	"os"
	"os/exec"
	"slices"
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
