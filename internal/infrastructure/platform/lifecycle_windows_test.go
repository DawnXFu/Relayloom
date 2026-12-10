package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type memoryRunStore struct {
	values map[string]string
	writes int
}

func newMemoryRunStore() *memoryRunStore {
	return &memoryRunStore{values: map[string]string{}}
}

func (m *memoryRunStore) Get(name string) (string, bool, error) {
	v, ok := m.values[name]
	return v, ok, nil
}

func (m *memoryRunStore) Set(name, value string) error {
	m.values[name] = value
	m.writes++
	return nil
}

func (m *memoryRunStore) Delete(name string) error {
	delete(m.values, name)
	return nil
}

func TestDesktopIntegrationStartMenuShortcutLifecycle(t *testing.T) {
	dir := t.TempDir()
	exeDir := filepath.Join(t.TempDir(), "Tools With Spaces")
	if err := os.MkdirAll(exeDir, 0755); err != nil {
		t.Fatal(err)
	}
	exePath := filepath.Join(exeDir, "relayloom.exe")
	if err := os.WriteFile(exePath, []byte("stub"), 0600); err != nil {
		t.Fatal(err)
	}

	store := newMemoryRunStore()
	di := NewDesktopIntegration(dir, store, func() (string, error) { return exePath, nil })

	status, err := di.Status()
	if err != nil {
		t.Fatal(err)
	}
	if status.StartMenuShortcut || status.AutoStart {
		t.Fatalf("expected both disabled initially, got %+v", status)
	}

	status, err = di.SetStartMenuShortcut(true)
	if err != nil {
		t.Fatal(err)
	}
	if !status.StartMenuShortcut {
		t.Fatalf("expected shortcut enabled, got %+v", status)
	}

	lnkPath := filepath.Join(dir, startMenuShortcutName)
	target, err := readShortcutTarget(lnkPath)
	if err != nil {
		t.Fatalf("read shortcut target failed: %v", err)
	}
	if !strings.EqualFold(filepath.Clean(target), filepath.Clean(exePath)) {
		t.Fatalf("expected shortcut target %q, got %q", exePath, target)
	}

	status, err = di.SetStartMenuShortcut(false)
	if err != nil {
		t.Fatal(err)
	}
	if status.StartMenuShortcut {
		t.Fatalf("expected shortcut disabled, got %+v", status)
	}
	if _, err := os.Stat(lnkPath); !os.IsNotExist(err) {
		t.Fatalf("shortcut file still exists after removal: %v", err)
	}
}

func TestDesktopIntegrationAutoStartLifecycle(t *testing.T) {
	dir := t.TempDir()
	exePath := `D:\My Tools\Relayloom\relayloom.exe`
	store := newMemoryRunStore()
	di := NewDesktopIntegration(dir, store, func() (string, error) { return exePath, nil })

	status, err := di.SetAutoStart(true)
	if err != nil {
		t.Fatal(err)
	}
	if !status.AutoStart {
		t.Fatalf("expected autostart enabled, got %+v", status)
	}
	got, ok, _ := store.Get(autoStartValueName)
	want := `"D:\My Tools\Relayloom\relayloom.exe" --tray`
	if !ok || got != want {
		t.Fatalf("expected run value %q, got %q (ok=%v)", want, got, ok)
	}

	status, err = di.SetAutoStart(false)
	if err != nil {
		t.Fatal(err)
	}
	if status.AutoStart {
		t.Fatalf("expected autostart disabled, got %+v", status)
	}
	if _, ok, _ := store.Get(autoStartValueName); ok {
		t.Fatal("autostart registry value was not deleted")
	}
}

func TestDesktopIntegrationReconcileAutoCreatesStartMenuAndRespectsAutoStart(t *testing.T) {
	dir := t.TempDir()
	oldDir := filepath.Join(t.TempDir(), "old")
	newDir := filepath.Join(t.TempDir(), "new")
	if err := os.MkdirAll(oldDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(newDir, 0755); err != nil {
		t.Fatal(err)
	}
	oldExe := filepath.Join(oldDir, "relayloom.exe")
	newExe := filepath.Join(newDir, "relayloom.exe")
	if err := os.WriteFile(oldExe, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newExe, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}

	store := newMemoryRunStore()

	// 1. Fresh launch: Reconcile auto-creates Start Menu shortcut, but keeps AutoStart off.
	diOld := NewDesktopIntegration(dir, store, func() (string, error) { return oldExe, nil })
	if err := diOld.Reconcile(); err != nil {
		t.Fatal(err)
	}
	status, err := diOld.Status()
	if err != nil {
		t.Fatal(err)
	}
	if !status.StartMenuShortcut || status.AutoStart {
		t.Fatalf("expected StartMenuShortcut=true, AutoStart=false on fresh launch, got %+v", status)
	}
	target, err := readShortcutTarget(filepath.Join(dir, startMenuShortcutName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(filepath.Clean(target), filepath.Clean(oldExe)) {
		t.Fatalf("unexpected initial shortcut target: got %q, want %q", target, oldExe)
	}

	// 2. Enable autostart at oldExe, then move binary to newExe and Reconcile.
	if _, err := diOld.SetAutoStart(true); err != nil {
		t.Fatal(err)
	}
	diNew := NewDesktopIntegration(dir, store, func() (string, error) { return newExe, nil })
	if err := diNew.Reconcile(); err != nil {
		t.Fatal(err)
	}
	target, err = readShortcutTarget(filepath.Join(dir, startMenuShortcutName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(filepath.Clean(target), filepath.Clean(newExe)) {
		t.Fatalf("reconcile did not update shortcut target: got %q, want %q", target, newExe)
	}
	gotRun, ok, _ := store.Get(autoStartValueName)
	wantRun := formatAutoStartCommand(newExe)
	if !ok || gotRun != wantRun {
		t.Fatalf("reconcile did not update autostart: got %q, want %q", gotRun, wantRun)
	}

	// 3. Second Reconcile at same path should not rewrite autostart.
	writesBefore := store.writes
	if err := diNew.Reconcile(); err != nil {
		t.Fatal(err)
	}
	if store.writes != writesBefore {
		t.Fatalf("reconcile rewrote matching autostart entry (%d -> %d)", writesBefore, store.writes)
	}
}

func TestDesktopIntegrationCleanupIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	exePath := filepath.Join(t.TempDir(), "relayloom.exe")
	if err := os.WriteFile(exePath, []byte("stub"), 0600); err != nil {
		t.Fatal(err)
	}
	store := newMemoryRunStore()
	di := NewDesktopIntegration(dir, store, func() (string, error) { return exePath, nil })

	if _, err := di.SetStartMenuShortcut(true); err != nil {
		t.Fatal(err)
	}
	if _, err := di.SetAutoStart(true); err != nil {
		t.Fatal(err)
	}

	status, err := di.Cleanup()
	if err != nil {
		t.Fatal(err)
	}
	if status.StartMenuShortcut || status.AutoStart {
		t.Fatalf("cleanup left entries behind: %+v", status)
	}
	// Second cleanup must succeed without error.
	status, err = di.Cleanup()
	if err != nil {
		t.Fatal(err)
	}
	if status.StartMenuShortcut || status.AutoStart {
		t.Fatalf("idempotent cleanup returned unexpected status: %+v", status)
	}
}
