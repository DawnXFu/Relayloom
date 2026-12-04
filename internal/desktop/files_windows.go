package desktop

import (
	"errors"
	"io"
	"sync"
	"time"

	"github.com/google/uuid"

	"relayloom/internal/infrastructure/platform"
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
	file, err := platform.OpenSelectedFile(path)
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
