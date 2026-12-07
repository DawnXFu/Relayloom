package sqlite

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

type workspacePermissions struct {
	user   *windows.SID
	system *windows.SID
}

func currentWorkspacePermissions() (workspacePermissions, error) {
	tokenUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return workspacePermissions{}, err
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	return workspacePermissions{user: tokenUser.User.Sid, system: system}, err
}

func (p workspacePermissions) createDirectory(path string) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	descriptor, err := windows.SecurityDescriptorFromString(
		"D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;" + p.user.String() + ")",
	)
	if err != nil {
		return err
	}
	err = windows.CreateDirectory(name, &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: descriptor,
	})
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	return p.check(path, true)
}

func (p workspacePermissions) check(path string, directory bool) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	attributes, err := windows.GetFileAttributes(name)
	if err != nil {
		return err
	}
	if attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		(attributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != directory {
		return errors.New("unexpected workspace file type")
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	if !owner.Equals(p.user) {
		return errors.New("workspace path belongs to another user")
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if directory {
		control, _, err := sd.Control()
		if err != nil {
			return err
		}
		if control&windows.SE_DACL_PROTECTED == 0 {
			return errors.New("workspace directory inherits external permissions")
		}
	}
	if acl == nil || acl.AceCount != 2 {
		return errors.New("unexpected workspace permissions")
	}
	var user, system bool
	const fileAllAccess = 0x001f01ff
	for i := range uint32(acl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return err
		}
		flags := ace.Header.AceFlags &^ windows.INHERITED_ACE
		var expectedFlags uint8
		if directory {
			expectedFlags = windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || flags != expectedFlags ||
			ace.Mask != fileAllAccess {
			return errors.New("unexpected workspace access entry")
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		user = user || sid.Equals(p.user)
		system = system || sid.Equals(p.system)
	}
	if !user || !system {
		return errors.New("workspace access must be limited to the current user and SYSTEM")
	}
	return nil
}

// checkFile exposes the single-file ACL check to platform-independent repository
// code that stages a workspace file.
func (p workspacePermissions) checkFile(path string) error {
	return p.check(path, false)
}

func (p workspacePermissions) checkDatabasePaths(path string) error {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if err := p.check(path+suffix, false); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("unsafe workspace database path: %w", err)
		}
	}
	return nil
}

func (w *Workspace) WebViewProfile() (string, error) {
	host, err := w.windowsHost()
	if err != nil {
		return "", err
	}
	path := filepath.Join(w.directory, "webview")
	if err := host.permissions.createDirectory(path); err != nil {
		return "", err
	}
	return path, nil
}
