package sqlite

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"errors"
	"time"
)

type SourceEntryImport struct {
	SourceID string
	EntryID  string
	Name     string
	Kind     string
	Payload  []byte
	Revision int64
}

type ImportedSource struct {
	ID         string
	Name       string
	EntryID    string
	Kind       string
	ImportedAt string
}

func (w *Workspace) SourceRequestKey(ctx context.Context) ([]byte, error) {
	var wrapped []byte
	if err := w.db.QueryRowContext(ctx, `SELECT wrapped_key FROM workspace_meta WHERE id=1`).Scan(&wrapped); err != nil {
		return nil, err
	}
	key, err := protectKey(wrapped, w.id, false)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("relayloom:source-request-key:v1"))
	return mac.Sum(nil), nil
}

func (w *Workspace) CommitSourceInput(ctx context.Context, value SourceEntryImport) (int64, error) {
	name, err := w.SealPayload(PayloadIdentity{ObjectID: value.SourceID, Kind: "source-name", Version: 1}, []byte(value.Name))
	if err != nil {
		return 0, err
	}
	payload, err := w.SealPayload(PayloadIdentity{ObjectID: value.EntryID, Kind: "source-entry-input", Version: 1}, value.Payload)
	if err != nil {
		return 0, err
	}
	var revision int64
	err = inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1
			WHERE id=1 AND change_seq=? RETURNING change_seq`, value.Revision).Scan(&revision)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrRevisionConflict
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			CREATE TABLE IF NOT EXISTS proxy_source (
				id TEXT PRIMARY KEY REFERENCES object_identity(id),
				name_payload BLOB NOT NULL
			) STRICT;
			CREATE TABLE IF NOT EXISTS source_entry (
				id TEXT PRIMARY KEY REFERENCES object_identity(id),
				source_id TEXT NOT NULL REFERENCES proxy_source(id),
				input_kind TEXT NOT NULL CHECK(input_kind IN ('url','file','text')),
				input_payload BLOB NOT NULL,
				imported_at TEXT NOT NULL
			) STRICT;
			CREATE INDEX IF NOT EXISTS source_entry_source ON source_entry(source_id);`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind,owner_id)
			VALUES (?, 'source', NULL), (?, 'source_entry', ?)`, value.SourceID, value.EntryID, value.SourceID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO proxy_source VALUES (?, ?)`, value.SourceID, name); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO source_entry VALUES (?, ?, ?, ?, ?)`,
			value.EntryID, value.SourceID, value.Kind, payload, time.Now().UTC().Format(time.RFC3339Nano))
		return err
	})
	return revision, err
}

func (w *Workspace) ImportedSources(ctx context.Context, after string, limit int) ([]ImportedSource, error) {
	sources := make([]ImportedSource, 0)
	var exists bool
	if err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='proxy_source' AND type='table')`).Scan(&exists); err != nil || !exists {
		return sources, err
	}
	rows, err := w.db.QueryContext(ctx, `SELECT p.id, p.name_payload, e.id, e.input_kind, e.imported_at
		FROM proxy_source p JOIN source_entry e ON e.source_id=p.id WHERE e.id > ? ORDER BY e.id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item ImportedSource
		var sealed []byte
		if err := rows.Scan(&item.ID, &sealed, &item.EntryID, &item.Kind, &item.ImportedAt); err != nil {
			return nil, err
		}
		name, err := w.OpenPayload(PayloadIdentity{ObjectID: item.ID, Kind: "source-name", Version: 1}, sealed)
		if err != nil {
			return nil, err
		}
		item.Name = string(name)
		clear(name)
		sources = append(sources, item)
	}
	return sources, rows.Err()
}

func (w *Workspace) ReadSourceInput(ctx context.Context, entryID string) ([]byte, error) {
	var exists bool
	if err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='source_entry' AND type='table')`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, sql.ErrNoRows
	}
	var sealed []byte
	if err := w.db.QueryRowContext(ctx, `SELECT input_payload FROM source_entry WHERE id=?`, entryID).Scan(&sealed); err != nil {
		return nil, err
	}
	return w.OpenPayload(PayloadIdentity{ObjectID: entryID, Kind: "source-entry-input", Version: 1}, sealed)
}

func (w *Workspace) HasSourceEntry(ctx context.Context, entryID string) (bool, error) {
	var exists bool
	if err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='source_entry' AND type='table')`).Scan(&exists); err != nil || !exists {
		return false, err
	}
	err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM source_entry WHERE id=?)`, entryID).Scan(&exists)
	return exists, err
}
