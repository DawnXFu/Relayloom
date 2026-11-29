package desktop

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/windows"
)

const (
	fileHandleTTL  = 5 * time.Minute
	maxImportSize  = 8 << 20
	maxFileHandles = 8
)

type FileHandles struct {
	mu      sync.Mutex
	entries map[string]fileHandle
}

type fileHandle struct {
	data    []byte
	path    string
	purpose string
	expires time.Time
}

func (f *FileHandles) AddSelection(path, purpose string) (string, error) {
	file, err := openSelectedFile(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxImportSize+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxImportSize {
		return "", errors.New("file exceeds import limit")
	}
	return f.add(fileHandle{data: data, purpose: purpose})
}

func (f *FileHandles) add(entry fileHandle) (string, error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	for token, entry := range f.entries {
		if !now.Before(entry.expires) {
			delete(f.entries, token)
			clear(entry.data)
		}
	}
	if len(f.entries) >= maxFileHandles {
		return "", errors.New("too many pending file selections")
	}
	if f.entries == nil {
		f.entries = make(map[string]fileHandle)
	}
	entry.expires = now.Add(fileHandleTTL)
	f.entries[id.String()] = entry
	return id.String(), nil
}

func (f *FileHandles) Consume(id, purpose string) ([]byte, error) {
	entry, err := f.consume(id, purpose)
	return entry.data, err
}

func (f *FileHandles) consume(id, purpose string) (fileHandle, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	entry, ok := f.entries[id]
	if !ok || entry.purpose != purpose {
		return fileHandle{}, errors.New("invalid file selection")
	}
	delete(f.entries, id)
	if !time.Now().Before(entry.expires) {
		clear(entry.data)
		return fileHandle{}, errors.New("file selection expired")
	}
	return entry, nil
}

func localSelectedPath(path string) error {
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

func openSelectedFile(path string) (*os.File, error) {
	if err := localSelectedPath(path); err != nil {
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
