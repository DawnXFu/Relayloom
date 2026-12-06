package sqlite

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"github.com/google/uuid"
	"golang.org/x/sys/windows"
)

type Workspace struct {
	db          *sql.DB
	lock        windows.Handle
	id          string
	aead        cipher.AEAD
	directory   string
	permissions workspacePermissions
	changes     chan struct{}
}

func OpenWorkspace(ctx context.Context, directory string) (*Workspace, error) {
	permissions, lock, err := lockDirectory(directory)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(directory, "workspace.sqlite")
	db, id, aead, err := openLockedWorkspace(ctx, path, permissions)
	if err != nil {
		windows.CloseHandle(lock)
		return nil, err
	}
	return &Workspace{db: db, id: id, aead: aead, lock: lock, directory: directory, permissions: permissions, changes: make(chan struct{}, 1)}, nil
}

// Changes only wakes readers. The durable outbox is workspace_meta.change_seq
// together with each target's last observed sequence.
func (w *Workspace) Changes() <-chan struct{} { return w.changes }

func (w *Workspace) signalChange() {
	select {
	case w.changes <- struct{}{}:
	default:
	}
}

func (w *Workspace) changeTransaction(ctx context.Context, work func(*sql.Tx) error) error {
	if err := inTransaction(ctx, w.db, work); err != nil {
		return err
	}
	w.signalChange()
	return nil
}

func lockDirectory(directory string) (workspacePermissions, windows.Handle, error) {
	permissions, err := currentWorkspacePermissions()
	if err != nil {
		return permissions, 0, err
	}
	if err := permissions.createDirectory(directory); err != nil {
		return permissions, 0, err
	}
	path := filepath.Join(directory, "workspace.lock")
	if err := permissions.check(path, false); err != nil && !errors.Is(err, os.ErrNotExist) {
		return permissions, 0, err
	}
	lockPath, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return permissions, 0, err
	}
	lock, err := windows.CreateFile(lockPath, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return permissions, 0, fmt.Errorf("acquire workspace lock: %w", err)
	}
	return permissions, lock, nil
}

func openLockedWorkspace(ctx context.Context, path string, permissions workspacePermissions) (*sql.DB, string, cipher.AEAD, error) {
	if err := permissions.checkDatabasePaths(path); err != nil {
		return nil, "", nil, err
	}
	_, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := requireNoSidecars(path); err != nil {
			return nil, "", nil, err
		}
		err = initializeWorkspace(ctx, path)
	}
	if err != nil {
		return nil, "", nil, err
	}
	version, err := readWorkspaceVersion(ctx, path)
	if err != nil {
		return nil, "", nil, err
	}
	read, err := sql.Open("sqlite", databaseURL(path, "ro"))
	if err != nil {
		return nil, "", nil, err
	}
	id, aead, err := readWorkspaceKey(ctx, read)
	read.Close()
	if err != nil {
		return nil, "", nil, err
	}
	if version == 3 {
		if err := migrateV3ToV4(ctx, path, id, aead, permissions); err != nil {
			return nil, "", nil, err
		}
		version = 4
	}
	if version == 4 {
		if err := migrateV4ToV5(ctx, path, id, aead, permissions); err != nil {
			return nil, "", nil, err
		}
	}
	db, err := openDatabase(ctx, path, nil)
	return db, id, aead, err
}

func initializeWorkspace(ctx context.Context, path string) error {
	generated, err := uuid.NewRandom()
	if err != nil {
		return err
	}
	id := generated.String()
	key := make([]byte, 32)
	defer clear(key)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	wrapped, err := protectKey(key, id, true)
	if err != nil {
		return fmt.Errorf("protect workspace key: %w", err)
	}
	staging, err := os.CreateTemp(filepath.Dir(path), "initialize-*.sqlite")
	if err != nil {
		return err
	}
	name := staging.Name()
	defer removeStagingDatabase(name)
	if err := staging.Close(); err != nil {
		return err
	}
	db, err := openDatabase(ctx, name, &workspaceMetadata{id: id, wrappedKey: wrapped})
	if err != nil {
		return err
	}
	if err := db.Close(); err != nil {
		return err
	}
	if err := requireNoSidecars(name); err != nil {
		return err
	}
	return moveDatabase(name, path, false)
}

func readWorkspaceKey(ctx context.Context, db *sql.DB) (string, cipher.AEAD, error) {
	var id string
	var wrapped []byte
	if err := db.QueryRowContext(ctx, `SELECT workspace_id, wrapped_key FROM workspace_meta WHERE id = 1`).Scan(&id, &wrapped); err != nil {
		return "", nil, err
	}
	if _, err := uuid.Parse(id); err != nil {
		return "", nil, errors.New("invalid workspace identity")
	}
	key, err := protectKey(wrapped, id, false)
	if err != nil {
		return "", nil, fmt.Errorf("unlock workspace key: %w", err)
	}
	defer clear(key)
	if len(key) != 32 {
		return "", nil, errors.New("invalid workspace key length")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	return id, aead, err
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

type PayloadIdentity struct {
	ObjectID string
	Kind     string
	Version  uint64
}

func (w *Workspace) SealPayload(identity PayloadIdentity, plaintext []byte) ([]byte, error) {
	aad, err := w.payloadAAD(identity)
	if err != nil {
		return nil, err
	}
	return w.aead.Seal(nil, nil, plaintext, aad), nil
}

func (w *Workspace) OpenPayload(identity PayloadIdentity, ciphertext []byte) ([]byte, error) {
	aad, err := w.payloadAAD(identity)
	if err != nil {
		return nil, err
	}
	return w.aead.Open(nil, nil, ciphertext, aad)
}

func (w *Workspace) payloadAAD(identity PayloadIdentity) ([]byte, error) {
	if identity.ObjectID == "" || identity.Kind == "" || identity.Version == 0 {
		return nil, errors.New("incomplete workspace payload identity")
	}
	return json.Marshal(struct {
		WorkspaceID string
		PayloadIdentity
	}{w.id, identity})
}
