package sqlite

import (
	"context"
	"crypto/cipher"
	"database/sql"
	"encoding/json"
	"errors"
)

// Workspace holds the host-independent state of an open workspace: the SQLite
// handle, the workspace identity, the payload cipher and the change
// notification channel. Directory access, key protection and exclusive
// locking belong to the host implementation bound at open time.
type Workspace struct {
	db        *sql.DB
	id        string
	aead      cipher.AEAD
	directory string
	changes   chan struct{}
	host      workspaceHost
}

// workspaceHost is the platform side of an open workspace. Windows backs it
// with an exclusive directory lock, ACL checks and DPAPI; another host supplies
// its own equivalents. release runs once the database handle is closed.
type workspaceHost interface {
	release() error
	unwrapKey(wrapped []byte, workspaceID string) ([]byte, error)
}

// workspaceFileGuard verifies that a workspace file still satisfies the host's
// protection policy before repository code adds it to the workspace. Windows
// backs it with its owner and ACL checks.
type workspaceFileGuard interface {
	checkFile(path string) error
}

func newWorkspace(db *sql.DB, id string, aead cipher.AEAD, directory string, host workspaceHost) *Workspace {
	return &Workspace{
		db:        db,
		id:        id,
		aead:      aead,
		directory: directory,
		changes:   make(chan struct{}, 1),
		host:      host,
	}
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

// unwrapKey hands the sealed workspace key to the host protection mechanism.
// Payload sealing itself stays platform independent: only the key hierarchy is
// host owned.
func (w *Workspace) unwrapKey(wrapped []byte) ([]byte, error) {
	if w.host == nil {
		return nil, errors.New("workspace key protection is unavailable")
	}
	return w.host.unwrapKey(wrapped, w.id)
}

// Close closes the database before releasing the host lock, so a second open
// cannot observe an unreleased journal next to a closed handle.
func (w *Workspace) Close() error {
	dbErr := w.db.Close()
	var hostErr error
	if w.host != nil {
		hostErr = w.host.release()
	}
	return errors.Join(dbErr, hostErr)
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
