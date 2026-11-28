package sqlite

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"github.com/google/uuid"
	"golang.org/x/sys/windows"
)

type Workspace struct {
	db   *sql.DB
	lock windows.Handle
	id   string
	aead cipher.AEAD
}

func OpenWorkspace(ctx context.Context, directory string) (*Workspace, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	lockPath, err := windows.UTF16PtrFromString(filepath.Join(directory, "workspace.lock"))
	if err != nil {
		return nil, err
	}
	lock, err := windows.CreateFile(lockPath, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, fmt.Errorf("acquire workspace lock: %w", err)
	}
	workspace, err := openLockedWorkspace(ctx, filepath.Join(directory, "workspace.sqlite"), lock)
	if err != nil {
		windows.CloseHandle(lock)
	}
	return workspace, err
}

func openLockedWorkspace(ctx context.Context, path string, lock windows.Handle) (*Workspace, error) {
	_, err := os.Stat(path)
	initialize := errors.Is(err, os.ErrNotExist)
	if err != nil && !initialize {
		return nil, err
	}
	var metadata *workspaceMetadata
	if initialize {
		generated, err := uuid.NewRandom()
		if err != nil {
			return nil, err
		}
		id := generated.String()
		key := make([]byte, 32)
		defer clear(key)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		wrapped, err := protectKey(key, id, true)
		if err != nil {
			return nil, fmt.Errorf("protect workspace key: %w", err)
		}
		metadata = &workspaceMetadata{id: id, wrappedKey: wrapped}
	}
	db, err := openDatabase(ctx, path, metadata)
	if err != nil {
		return nil, err
	}
	var id string
	var wrapped []byte
	err = db.QueryRowContext(ctx, `SELECT workspace_id, wrapped_key FROM workspace_meta WHERE id = 1`).Scan(&id, &wrapped)
	if err != nil {
		db.Close()
		return nil, err
	}
	key, err := protectKey(wrapped, id, false)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("unlock workspace key: %w", err)
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		db.Close()
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Workspace{db: db, lock: lock, id: id, aead: aead}, nil
}

func protectKey(value []byte, workspaceID string, wrap bool) ([]byte, error) {
	if len(value) == 0 {
		return nil, errors.New("empty workspace key")
	}
	entropy := []byte("relayloom:workspace-key:v1:" + workspaceID)
	input := windows.DataBlob{Size: uint32(len(value)), Data: &value[0]}
	context := windows.DataBlob{Size: uint32(len(entropy)), Data: &entropy[0]}
	var output windows.DataBlob
	const forbidUI = 1
	var err error
	if wrap {
		err = windows.CryptProtectData(&input, nil, &context, 0, nil, forbidUI, &output)
	} else {
		err = windows.CryptUnprotectData(&input, nil, &context, 0, nil, forbidUI, &output)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(output.Data))))
	data := unsafe.Slice(output.Data, output.Size)
	defer clear(data)
	return append([]byte(nil), data...), nil
}

func (w *Workspace) Close() error {
	return errors.Join(w.db.Close(), windows.CloseHandle(w.lock))
}
