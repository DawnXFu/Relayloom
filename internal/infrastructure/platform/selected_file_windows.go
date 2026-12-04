package platform

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// ValidateLocalPath rejects selections that could redirect a read or write
// outside a local volume: relative and non-canonical paths, UNC and device
// paths, network drives and junctions along the way.
func ValidateLocalPath(path string) error {
	volume := filepath.VolumeName(path)
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || len(volume) != 2 || volume[1] != ':' || strings.Contains(path[2:], ":") {
		return errors.New("selection must be a local file")
	}
	root, err := windows.UTF16PtrFromString(volume + `\`)
	if err != nil {
		return err
	}
	drive := windows.GetDriveType(root)
	if drive != windows.DRIVE_FIXED && drive != windows.DRIVE_REMOVABLE {
		return errors.New("selection must be on a local drive")
	}
	parent := volume + `\`
	parts := strings.Split(path[len(parent):], `\`)
	for _, part := range parts[:len(parts)-1] {
		parent = filepath.Join(parent, part)
		name, err := windows.UTF16PtrFromString(parent)
		if err != nil {
			return err
		}
		attributes, err := windows.GetFileAttributes(name)
		if err != nil {
			return err
		}
		if attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return errors.New("selection crosses a redirected directory")
		}
	}
	return nil
}

// OpenSelectedFile opens a user-selected file for reading without following a
// reparse point and rejects anything that is not a regular local file.
func OpenSelectedFile(path string) (*os.File, error) {
	if err := ValidateLocalPath(path); err != nil {
		return nil, err
	}
	filename, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(filename, windows.GENERIC_READ, windows.FILE_SHARE_READ,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		windows.CloseHandle(handle)
		return nil, err
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0 {
		windows.CloseHandle(handle)
		return nil, errors.New("selection must be a regular file")
	}
	return os.NewFile(uintptr(handle), path), nil
}
