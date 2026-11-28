package platform

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--job-grandchild":
			time.Sleep(30 * time.Second)
			os.Exit(0)
		case "--job-child":
			child := exec.Command(os.Args[0], "--job-grandchild")
			if child.Start() != nil {
				os.Exit(1)
			}
			if os.WriteFile(os.Args[2], []byte(fmt.Sprint(child.Process.Pid)), 0600) != nil {
				os.Exit(2)
			}
			_ = child.Wait()
			os.Exit(0)
		}
	}
	os.Exit(m.Run())
}

func TestJobRecoversChildAndGrandchild(t *testing.T) {
	for _, mode := range []string{"cancel", "close"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ready := filepath.Join(t.TempDir(), "ready")
			cmd := exec.CommandContext(ctx, exe, "--job-child", ready)
			job, err := StartJob(cmd, 4)
			if err != nil {
				t.Fatal(err)
			}
			closed := false
			defer func() {
				if !closed {
					_ = job.Close()
				}
			}()
			var grandchild uint32
			for ctx.Err() == nil {
				if raw, err := os.ReadFile(ready); err == nil {
					if n, _ := fmt.Sscan(string(raw), &grandchild); n == 1 {
						break
					}
				}
				time.Sleep(10 * time.Millisecond)
			}
			if grandchild == 0 {
				t.Fatal("grandchild never ran")
			}
			for _, pid := range []uint32{uint32(cmd.Process.Pid), grandchild} {
				handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
				if err != nil {
					t.Fatal(err)
				}
				if code, err := windows.WaitForSingleObject(handle, 0); err != nil || code != uint32(windows.WAIT_TIMEOUT) {
					t.Fatal("fixture process died before cleanup")
				}
				t.Cleanup(func() {
					if code, err := windows.WaitForSingleObject(handle, 2000); err != nil || code != windows.WAIT_OBJECT_0 {
						t.Error("descendant remained running", pid)
					}
					_ = windows.CloseHandle(handle)
				})
			}
			if mode == "cancel" {
				cancel()
			} else {
				if err := job.Close(); err != nil {
					t.Fatal(err)
				}
				closed = true
			}
			_ = job.Wait()
		})
	}
}
