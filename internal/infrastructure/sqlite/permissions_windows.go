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
	owner  *windows.SID
	admins *windows.SID
	system *windows.SID
}

func currentWorkspacePermissions() (workspacePermissions, error) {
	token := windows.GetCurrentProcessToken()
	tokenUser, err := token.GetTokenUser()
	if err != nil {
		return workspacePermissions{}, err
	}
	tokenOwner, err := tokenOwnerSID(token)
	if err != nil {
		return workspacePermissions{}, err
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return workspacePermissions{}, err
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return workspacePermissions{}, err
	}
	return workspacePermissions{
		user:   tokenUser.User.Sid,
		owner:  tokenOwner,
		admins: admins,
		system: system,
	}, nil
}

func tokenOwnerSID(token windows.Token) (*windows.SID, error) {
	var needed uint32
	err := windows.GetTokenInformation(token, windows.TokenOwner, nil, 0, &needed)
	if err != nil && !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) {
		return nil, err
	}
	if needed < uint32(unsafe.Sizeof((*windows.SID)(nil))) {
		return nil, errors.New("empty token owner information")
	}
	buf := make([]byte, needed)
	if err := windows.GetTokenInformation(token, windows.TokenOwner, &buf[0], needed, &needed); err != nil {
		return nil, err
	}
	owner := *(**windows.SID)(unsafe.Pointer(&buf[0]))
	if owner == nil {
		return nil, errors.New("missing token owner SID")
	}
	return owner.Copy()
}

// isAllowedOwner checks whether a workspace file or directory owner is trusted
// for the current account. Under Windows UAC elevation, newly created objects
// default to TokenOwner (BUILTIN\Administrators) rather than TokenUser; allowing
// BUILTIN\Administrators also keeps workspaces usable when the same user
// switches between elevated and non-elevated launches, while the strict 2-ACE
// DACL check below still restricts actual access to the current user and SYSTEM.
func (p workspacePermissions) isAllowedOwner(owner *windows.SID) bool {
	if owner == nil {
		return false
	}
	if p.user != nil && owner.Equals(p.user) {
		return true
	}
	if p.owner != nil && owner.Equals(p.owner) {
		return true
	}
	if p.admins != nil && owner.Equals(p.admins) {
		return true
	}
	return false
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
	if !p.isAllowedOwner(owner) {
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
