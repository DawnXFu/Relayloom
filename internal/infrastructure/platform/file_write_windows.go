package platform

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"unsafe"

	"github.com/google/uuid"
	"golang.org/x/sys/windows"
)

// WriteFileRestricted writes a credential-bearing file with an ACL restricted
// to the current user and the system account, then replaces the destination
// atomically. The temporary file is created in the destination directory so the
// final move never crosses a volume.
func WriteFileRestricted(path string, content []byte) error {
	return writeFileAtomic(path, ".relayloom-export-", false, func(w io.Writer) error {
		_, err := w.Write(content)
		return err
	})
}

// WriteFileRestrictedReplace writes a credential-bearing file with a restricted
// ACL and atomically replaces an existing destination file after explicit user
// overwrite confirmation.
func WriteFileRestrictedReplace(path string, content []byte) error {
	return writeFileAtomic(path, ".relayloom-export-", true, func(w io.Writer) error {
		_, err := w.Write(content)
		return err
	})
}

// WriteFileAtomic calls fill on a fresh temporary file that already carries the
// restricted ACL, syncs it and moves it onto path. Nothing is visible at the
// destination until the whole payload has been written.
func WriteFileAtomic(path, prefix string, fill func(io.Writer) error) error {
	return writeFileAtomic(path, prefix, false, fill)
}

func writeFileAtomic(path, prefix string, replace bool, fill func(io.Writer) error) error {
	id, err := uuid.NewRandom()
	if err != nil {
		return err
	}
	temporary := filepath.Join(filepath.Dir(path), prefix+id.String())
	from, err := windows.UTF16PtrFromString(temporary)
	if err != nil {
		return err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;SY)(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return err
	}
	attributes := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: descriptor}
	handle, err := windows.CreateFile(from, windows.GENERIC_WRITE, 0, &attributes, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err
	}
	defer os.Remove(temporary)
	file := os.NewFile(uintptr(handle), temporary)
	err = fill(file)
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	flags := uint32(windows.MOVEFILE_WRITE_THROUGH)
	if replace {
		flags |= windows.MOVEFILE_REPLACE_EXISTING
	}
	return windows.MoveFileEx(from, to, flags)
}
