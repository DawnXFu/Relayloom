package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	startMenuShortcutName = "Relayloom.lnk"
	autoStartValueName    = "Relayloom"
	autoStartRunSubkey    = `Software\Microsoft\Windows\CurrentVersion\Run`
	shortcutDescription   = "Relayloom Desktop Workbench"
)

// DesktopIntegrationState reports which Windows desktop lifecycle entries are
// currently registered for Relayloom.
type DesktopIntegrationState struct {
	StartMenuShortcut bool `json:"startMenuShortcut"`
	AutoStart         bool `json:"autoStart"`
}

// RunKeyStore abstracts HKCU\...\Run value access so unit tests never touch
// the real user registry.
type RunKeyStore interface {
	Get(name string) (string, bool, error)
	Set(name, value string) error
	Delete(name string) error
}

type windowsRunKeyStore struct {
	subkey string
}

func (s windowsRunKeyStore) Get(name string) (string, bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, s.subkey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer key.Close()
	val, _, err := key.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

func (s windowsRunKeyStore) Set(name, value string) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, s.subkey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetStringValue(name, value)
}

func (s windowsRunKeyStore) Delete(name string) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, s.subkey, registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer key.Close()
	err = key.DeleteValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}

// DesktopIntegration manages Relayloom's Start Menu shortcut and Windows Run
// autostart entry, including startup path self-healing when the portable binary
// is moved to another folder.
type DesktopIntegration struct {
	shortcutDir string
	runStore    RunKeyStore
	exePathFn   func() (string, error)
}

// DefaultDesktopIntegration returns a DesktopIntegration bound to the current
// Windows user's Start Menu Programs folder and HKCU Run key.
func DefaultDesktopIntegration() *DesktopIntegration {
	programsDir, _ := windows.KnownFolderPath(windows.FOLDERID_Programs, 0)
	return NewDesktopIntegration(programsDir, windowsRunKeyStore{subkey: autoStartRunSubkey}, os.Executable)
}

// NewDesktopIntegration constructs a DesktopIntegration with injected OS
// boundaries for deterministic testing.
func NewDesktopIntegration(shortcutDir string, runStore RunKeyStore, exePathFn func() (string, error)) *DesktopIntegration {
	if exePathFn == nil {
		exePathFn = os.Executable
	}
	if runStore == nil {
		runStore = windowsRunKeyStore{subkey: autoStartRunSubkey}
	}
	return &DesktopIntegration{
		shortcutDir: shortcutDir,
		runStore:    runStore,
		exePathFn:   exePathFn,
	}
}

func (d *DesktopIntegration) shortcutPath() (string, error) {
	dir := strings.TrimSpace(d.shortcutDir)
	if dir == "" {
		return "", errors.New("start menu programs directory unavailable")
	}
	return filepath.Join(dir, startMenuShortcutName), nil
}

func (d *DesktopIntegration) currentExecutable() (string, error) {
	exe, err := d.exePathFn()
	if err != nil {
		return "", err
	}
	exe = strings.TrimSpace(exe)
	if exe == "" {
		return "", errors.New("executable path is empty")
	}
	return canonicalWindowsPath(exe), nil
}

// canonicalWindowsPath expands Windows 8.3 short path components (for example
// RUNNER~1) to their canonical long names when the path exists on disk, and
// falls back to filepath.Clean for non-existent synthetic paths.
func canonicalWindowsPath(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return ""
	}
	cleaned := filepath.Clean(trimmed)
	if cleaned == "." {
		return cleaned
	}
	src, err := windows.UTF16PtrFromString(cleaned)
	if err != nil {
		return cleaned
	}
	buf := make([]uint16, 260)
	n, err := windows.GetLongPathName(src, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 {
		return cleaned
	}
	if int(n) >= len(buf) {
		buf = make([]uint16, n+1)
		n, err = windows.GetLongPathName(src, &buf[0], uint32(len(buf)))
		if err != nil || n == 0 || int(n) >= len(buf) {
			return cleaned
		}
	}
	return filepath.Clean(windows.UTF16ToString(buf[:n]))
}

func sameWindowsPath(a, b string) bool {
	return strings.EqualFold(canonicalWindowsPath(a), canonicalWindowsPath(b))
}

func formatAutoStartCommand(exePath string) string {
	return fmt.Sprintf("\"%s\" --tray", filepath.Clean(exePath))
}

// Status reports whether the Start Menu shortcut and autostart Run entry exist.
func (d *DesktopIntegration) Status() (DesktopIntegrationState, error) {
	var state DesktopIntegrationState
	if lnkPath, err := d.shortcutPath(); err == nil {
		if info, statErr := os.Stat(lnkPath); statErr == nil && !info.IsDir() {
			state.StartMenuShortcut = true
		}
	}
	val, ok, err := d.runStore.Get(autoStartValueName)
	if err != nil {
		return DesktopIntegrationState{}, err
	}
	state.AutoStart = ok && strings.TrimSpace(val) != ""
	return state, nil
}

// SetStartMenuShortcut creates or removes Relayloom.lnk in the user's Start Menu.
func (d *DesktopIntegration) SetStartMenuShortcut(enabled bool) (DesktopIntegrationState, error) {
	lnkPath, err := d.shortcutPath()
	if err != nil {
		return DesktopIntegrationState{}, err
	}
	if enabled {
		exe, err := d.currentExecutable()
		if err != nil {
			return DesktopIntegrationState{}, err
		}
		if err := os.MkdirAll(filepath.Dir(lnkPath), 0755); err != nil {
			return DesktopIntegrationState{}, err
		}
		if err := writeShortcut(lnkPath, exe, filepath.Dir(exe), shortcutDescription); err != nil {
			return DesktopIntegrationState{}, err
		}
	} else {
		if err := os.Remove(lnkPath); err != nil && !os.IsNotExist(err) {
			return DesktopIntegrationState{}, err
		}
	}
	return d.Status()
}

// SetAutoStart creates or removes the HKCU Run entry launching Relayloom with --tray.
func (d *DesktopIntegration) SetAutoStart(enabled bool) (DesktopIntegrationState, error) {
	if enabled {
		exe, err := d.currentExecutable()
		if err != nil {
			return DesktopIntegrationState{}, err
		}
		if err := d.runStore.Set(autoStartValueName, formatAutoStartCommand(exe)); err != nil {
			return DesktopIntegrationState{}, err
		}
	} else {
		if err := d.runStore.Delete(autoStartValueName); err != nil {
			return DesktopIntegrationState{}, err
		}
	}
	return d.Status()
}

// Reconcile ensures the Start Menu shortcut exists and points to the current
// executable (auto-creating on first launch and updating if the portable binary
// moved). For login autostart (off by default), it only updates an already
// enabled entry and never creates one when disabled.
func (d *DesktopIntegration) Reconcile() error {
	exe, err := d.currentExecutable()
	if err != nil {
		return err
	}
	var errs []error
	if lnkPath, pathErr := d.shortcutPath(); pathErr != nil {
		errs = append(errs, pathErr)
	} else {
		needsWrite := true
		if info, statErr := os.Stat(lnkPath); statErr == nil && !info.IsDir() {
			if target, readErr := readShortcutTarget(lnkPath); readErr == nil && sameWindowsPath(target, exe) {
				needsWrite = false
			}
		}
		if needsWrite {
			if mkErr := os.MkdirAll(filepath.Dir(lnkPath), 0755); mkErr != nil {
				errs = append(errs, mkErr)
			} else if writeErr := writeShortcut(lnkPath, exe, filepath.Dir(exe), shortcutDescription); writeErr != nil {
				errs = append(errs, writeErr)
			}
		}
	}
	val, ok, getErr := d.runStore.Get(autoStartValueName)
	if getErr != nil {
		errs = append(errs, getErr)
	} else if ok && strings.TrimSpace(val) != "" {
		want := formatAutoStartCommand(exe)
		if !strings.EqualFold(strings.TrimSpace(val), want) {
			if setErr := d.runStore.Set(autoStartValueName, want); setErr != nil {
				errs = append(errs, setErr)
			}
		}
	}
	return errors.Join(errs...)
}

// Cleanup removes both the Start Menu shortcut and the autostart entry.
func (d *DesktopIntegration) Cleanup() (DesktopIntegrationState, error) {
	var errs []error
	if lnkPath, err := d.shortcutPath(); err == nil {
		if rmErr := os.Remove(lnkPath); rmErr != nil && !os.IsNotExist(rmErr) {
			errs = append(errs, rmErr)
		}
	}
	if delErr := d.runStore.Delete(autoStartValueName); delErr != nil {
		errs = append(errs, delErr)
	}
	if len(errs) > 0 {
		return DesktopIntegrationState{}, errors.Join(errs...)
	}
	return d.Status()
}

// --- Windows Shell Link COM helpers (IShellLinkW + IPersistFile) ---

var (
	ole32              = windows.NewLazySystemDLL("ole32.dll")
	procCoInitializeEx = ole32.NewProc("CoInitializeEx")
	procCoUninitialize = ole32.NewProc("CoUninitialize")
	procCoCreateInst   = ole32.NewProc("CoCreateInstance")

	clsidShellLink = windows.GUID{Data1: 0x00021401, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIShellLinkW = windows.GUID{Data1: 0x000214F9, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIPersistFil = windows.GUID{Data1: 0x0000010B, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
)

type comObject struct {
	vtbl *uintptr
}

func (o *comObject) method(index uintptr) uintptr {
	return *(*uintptr)(unsafe.Add(unsafe.Pointer(o.vtbl), index*unsafe.Sizeof(uintptr(0))))
}

func (o *comObject) release() {
	if o != nil {
		_, _, _ = syscall.SyscallN(o.method(2), uintptr(unsafe.Pointer(o)))
	}
}

func (o *comObject) queryInterface(iid *windows.GUID) (*comObject, error) {
	var out *comObject
	hr, _, _ := syscall.SyscallN(o.method(0), uintptr(unsafe.Pointer(o)), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 {
		return nil, fmt.Errorf("QueryInterface failed: 0x%08x", uint32(hr))
	}
	return out, nil
}

func withShellLink(fn func(link, persist *comObject) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const (
		coinitApartmentThreaded = 0x2
		clsctxInprocServer      = 0x1
		rpcEChangedMode         = 0x80010106
	)
	hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	if int32(hr) >= 0 {
		defer procCoUninitialize.Call()
	} else if uint32(hr) != rpcEChangedMode {
		return fmt.Errorf("CoInitializeEx failed: 0x%08x", uint32(hr))
	}

	var link *comObject
	hr, _, _ = procCoCreateInst.Call(
		uintptr(unsafe.Pointer(&clsidShellLink)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIShellLinkW)),
		uintptr(unsafe.Pointer(&link)),
	)
	if int32(hr) < 0 {
		return fmt.Errorf("CoCreateInstance(ShellLink) failed: 0x%08x", uint32(hr))
	}
	defer link.release()

	persist, err := link.queryInterface(&iidIPersistFil)
	if err != nil {
		return err
	}
	defer persist.release()

	return fn(link, persist)
}

func writeShortcut(lnkPath, targetPath, workDir, description string) error {
	lnkPtr, err := windows.UTF16PtrFromString(lnkPath)
	if err != nil {
		return err
	}
	targetPtr, err := windows.UTF16PtrFromString(targetPath)
	if err != nil {
		return err
	}
	workDirPtr, err := windows.UTF16PtrFromString(workDir)
	if err != nil {
		return err
	}
	descPtr, err := windows.UTF16PtrFromString(description)
	if err != nil {
		return err
	}

	return withShellLink(func(link, persist *comObject) error {
		// IShellLinkW::SetPath (vtable 20)
		if hr, _, _ := syscall.SyscallN(link.method(20), uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(targetPtr))); int32(hr) < 0 {
			return fmt.Errorf("IShellLinkW::SetPath failed: 0x%08x", uint32(hr))
		}
		// IShellLinkW::SetWorkingDirectory (vtable 9)
		if hr, _, _ := syscall.SyscallN(link.method(9), uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(workDirPtr))); int32(hr) < 0 {
			return fmt.Errorf("IShellLinkW::SetWorkingDirectory failed: 0x%08x", uint32(hr))
		}
		// IShellLinkW::SetDescription (vtable 7)
		if hr, _, _ := syscall.SyscallN(link.method(7), uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(descPtr))); int32(hr) < 0 {
			return fmt.Errorf("IShellLinkW::SetDescription failed: 0x%08x", uint32(hr))
		}
		// IShellLinkW::SetIconLocation (vtable 17)
		if hr, _, _ := syscall.SyscallN(link.method(17), uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(targetPtr)), 0); int32(hr) < 0 {
			return fmt.Errorf("IShellLinkW::SetIconLocation failed: 0x%08x", uint32(hr))
		}
		// IPersistFile::Save (vtable 6)
		if hr, _, _ := syscall.SyscallN(persist.method(6), uintptr(unsafe.Pointer(persist)), uintptr(unsafe.Pointer(lnkPtr)), 1); int32(hr) < 0 {
			return fmt.Errorf("IPersistFile::Save failed: 0x%08x", uint32(hr))
		}
		return nil
	})
}

func readShortcutTarget(lnkPath string) (string, error) {
	lnkPtr, err := windows.UTF16PtrFromString(lnkPath)
	if err != nil {
		return "", err
	}
	var target string
	err = withShellLink(func(link, persist *comObject) error {
		// IPersistFile::Load (vtable 5), STGM_READ = 0
		if hr, _, _ := syscall.SyscallN(persist.method(5), uintptr(unsafe.Pointer(persist)), uintptr(unsafe.Pointer(lnkPtr)), 0); int32(hr) < 0 {
			return fmt.Errorf("IPersistFile::Load failed: 0x%08x", uint32(hr))
		}
		buf := make([]uint16, 4096)
		const slgpRawPath = 0x4
		// IShellLinkW::GetPath (vtable 3)
		if hr, _, _ := syscall.SyscallN(link.method(3), uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, slgpRawPath); int32(hr) < 0 {
			return fmt.Errorf("IShellLinkW::GetPath failed: 0x%08x", uint32(hr))
		}
		target = windows.UTF16ToString(buf)
		return nil
	})
	return target, err
}
