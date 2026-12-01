package sqlite

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"errors"
	"strings"
	"time"

	"relayloom/internal/domain/source"
)

type SourceEntryImport struct {
	SourceID       string
	EntryID        string
	Name           string
	Kind           string
	Payload        []byte
	Revision       int64
	ExistingSource bool
	Graph          []byte
	Identity       source.IdentityState
	// Manual marks the dedicated manual-node collection so it can be found
	// without decrypting every source. It is only set on first creation.
	Manual bool
	// ExpectedRevision enables an optimistic revision check for callers that
	// previewed an edit earlier. Zero keeps the unconditional behaviour used
	// by refresh flows, which compare payload digests themselves.
	ExpectedRevision int64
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
	var name []byte
	if !value.ExistingSource {
		var err error
		name, err = w.SealPayload(PayloadIdentity{ObjectID: value.SourceID, Kind: "source-name", Version: 1}, []byte(value.Name))
		if err != nil {
			return 0, err
		}
	}
	payload, err := w.SealPayload(PayloadIdentity{ObjectID: value.EntryID, Kind: "source-entry-input", Version: 1}, value.Payload)
	if err != nil {
		return 0, err
	}
	var revision int64
	err = w.changeTransaction(ctx, func(tx *sql.Tx) error {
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
		if !value.ExistingSource {
			if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind) VALUES (?, 'source')`, value.SourceID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO proxy_source VALUES (?, ?)`, value.SourceID, name); err != nil {
				return err
			}
		}
		if value.Manual {
			if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS manual_source (
				source_id TEXT PRIMARY KEY REFERENCES proxy_source(id)
			) STRICT`); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO manual_source VALUES (?)`, value.SourceID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind,owner_id)
			VALUES (?, 'source_entry', ?)`, value.EntryID, value.SourceID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO source_entry VALUES (?, ?, ?, ?, ?)`,
			value.EntryID, value.SourceID, value.Kind, payload, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		return w.writeSourceGraph(ctx, tx, value.SourceID, value.Graph, value.Identity)
	})
	return revision, err
}

type SourceEntryRef struct {
	ID       string
	SourceID string
	Kind     string
}

func (w *Workspace) SourceEntries(ctx context.Context, sourceID string, urlOnly bool) ([]SourceEntryRef, error) {
	var exists bool
	if err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='source_entry' AND type='table')`).Scan(&exists); err != nil || !exists {
		return nil, err
	}
	rows, err := w.db.QueryContext(ctx, `SELECT id, source_id, input_kind FROM source_entry
		WHERE (?='' OR source_id=?) AND (NOT ? OR input_kind='url') ORDER BY source_id, id`, sourceID, sourceID, urlOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []SourceEntryRef
	for rows.Next() {
		var row SourceEntryRef
		if err := rows.Scan(&row.ID, &row.SourceID, &row.Kind); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func (w *Workspace) SourceEntry(ctx context.Context, entryID string) (SourceEntryRef, error) {
	exists, err := w.HasSourceEntry(ctx, entryID)
	if err != nil {
		return SourceEntryRef{}, err
	}
	if !exists {
		return SourceEntryRef{}, sql.ErrNoRows
	}
	var ref SourceEntryRef
	err = w.db.QueryRowContext(ctx, `SELECT id, source_id, input_kind FROM source_entry WHERE id=?`, entryID).
		Scan(&ref.ID, &ref.SourceID, &ref.Kind)
	return ref, err
}

func (w *Workspace) HasProxySource(ctx context.Context, sourceID string) (bool, error) {
	var exists bool
	if err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='proxy_source' AND type='table')`).Scan(&exists); err != nil || !exists {
		return false, err
	}
	err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM proxy_source WHERE id=?)`, sourceID).Scan(&exists)
	return exists, err
}

// ManualSourceID returns the id of the dedicated manual-node collection. The
// marker table is created on first manual save and removed with the source.
func (w *Workspace) ManualSourceID(ctx context.Context) (string, error) {
	var exists bool
	if err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='manual_source' AND type='table')`).Scan(&exists); err != nil {
		return "", err
	}
	if !exists {
		return "", sql.ErrNoRows
	}
	var id string
	err := w.db.QueryRowContext(ctx, `SELECT source_id FROM manual_source ORDER BY source_id LIMIT 1`).Scan(&id)
	return id, err
}

func (w *Workspace) ReadSourceGraph(ctx context.Context, sourceID string) ([]byte, error) {
	var exists bool
	if err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='source_graph' AND type='table')`).Scan(&exists); err != nil || !exists {
		return nil, err
	}
	var payload []byte
	err := w.db.QueryRowContext(ctx, `SELECT graph_payload FROM source_graph WHERE source_id=?`, sourceID).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return w.OpenPayload(PayloadIdentity{ObjectID: sourceID, Kind: "source-graph", Version: 1}, payload)
}

func (w *Workspace) CommitSourceRefresh(ctx context.Context, value SourceEntryImport) (int64, error) {
	payload, err := w.SealPayload(PayloadIdentity{ObjectID: value.EntryID, Kind: "source-entry-input", Version: 1}, value.Payload)
	if err != nil {
		return 0, err
	}
	var revision int64
	err = w.changeTransaction(ctx, func(tx *sql.Tx) error {
		if value.ExpectedRevision > 0 {
			if err := advanceConfirmedChange(ctx, tx, value.ExpectedRevision, &revision); err != nil {
				return err
			}
		} else if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 RETURNING change_seq`).Scan(&revision); err != nil {
			return err
		}
		write, err := tx.ExecContext(ctx, `UPDATE source_entry SET input_payload=? WHERE id=? AND source_id=?`,
			payload, value.EntryID, value.SourceID)
		if err != nil {
			return err
		}
		if count, err := write.RowsAffected(); err != nil || count != 1 {
			return errors.Join(err, ErrRevisionConflict)
		}
		return w.writeSourceGraph(ctx, tx, value.SourceID, value.Graph, value.Identity)
	})
	return revision, err
}

func (w *Workspace) RemoveSourceEntry(ctx context.Context, value SourceEntryImport) (int64, error) {
	var revision int64
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		if err := advanceConfirmedChange(ctx, tx, value.Revision, &revision); err != nil {
			return err
		}
		if err := w.deleteOwnership(ctx, tx, value.EntryID, "source_entry"); err != nil {
			return err
		}
		return w.writeSourceGraph(ctx, tx, value.SourceID, value.Graph, value.Identity)
	})
	return revision, err
}

func (w *Workspace) writeSourceGraph(ctx context.Context, tx *sql.Tx, sourceID string, graph []byte, identity source.IdentityState) error {
	if graph == nil {
		return nil
	}
	sealed, err := w.SealPayload(PayloadIdentity{ObjectID: sourceID, Kind: "source-graph", Version: 1}, graph)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS source_graph (
		source_id TEXT PRIMARY KEY REFERENCES proxy_source(id), graph_payload BLOB NOT NULL
	) STRICT`); err != nil {
		return err
	}
	for _, row := range identity.Nodes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind,owner_id,tombstone)
			VALUES (?, 'proxy_node', ?, ?) ON CONFLICT(id) DO UPDATE SET tombstone=excluded.tombstone`, row.ID, sourceID, !row.Present); err != nil {
			return err
		}
		if !row.Present {
			name := ""
			for _, candidate := range row.Names {
				if name = strings.TrimSpace(candidate); name != "" {
					break
				}
			}
			if err := w.recordTombstoneLabel(ctx, tx, row.ID, "proxy_node", name); err != nil {
				return err
			}
		}
	}
	for _, row := range identity.Definitions {
		if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind,owner_id,tombstone)
			VALUES (?, 'connection_definition', ?, ?) ON CONFLICT(id) DO UPDATE SET tombstone=excluded.tombstone`, row.ID, row.NodeID, !row.Present); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO source_graph VALUES (?, ?)
		ON CONFLICT(source_id) DO UPDATE SET graph_payload=excluded.graph_payload`, sourceID, sealed)
	return err
}

func (w *Workspace) ImportedSources(ctx context.Context, after string, limit int) ([]ImportedSource, error) {
	var exists bool
	if err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='proxy_source' AND type='table')`).Scan(&exists); err != nil || !exists {
		return nil, err
	}
	return w.importedSourceRows(ctx, "p.id > ?", after, limit)
}

func (w *Workspace) ImportedSource(ctx context.Context, id string) (ImportedSource, error) {
	exists, err := w.HasProxySource(ctx, id)
	if err != nil {
		return ImportedSource{}, err
	}
	if !exists {
		return ImportedSource{}, sql.ErrNoRows
	}
	rows, err := w.importedSourceRows(ctx, "p.id = ?", id, 1)
	if err != nil {
		return ImportedSource{}, err
	}
	if len(rows) == 0 {
		return ImportedSource{}, sql.ErrNoRows
	}
	return rows[0], nil
}

func (w *Workspace) importedSourceRows(ctx context.Context, condition, id string, limit int) ([]ImportedSource, error) {
	var sources []ImportedSource
	rows, err := w.db.QueryContext(ctx, `SELECT p.id, p.name_payload, COALESCE(e.id,''), COALESCE(e.input_kind,''), COALESCE(e.imported_at,'')
		FROM proxy_source p LEFT JOIN source_entry e ON e.id=(
			SELECT id FROM source_entry WHERE source_id=p.id ORDER BY imported_at,id LIMIT 1
		)
		WHERE `+condition+` ORDER BY p.id LIMIT ?`, id, limit)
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

func (w *Workspace) RenameSource(ctx context.Context, id, name string, expectedSeq int64) (int64, error) {
	sealed, err := w.SealPayload(PayloadIdentity{ObjectID: id, Kind: "source-name", Version: 1}, []byte(name))
	if err != nil {
		return 0, err
	}
	var seq int64
	err = w.changeTransaction(ctx, func(tx *sql.Tx) error {
		if err := advanceConfirmedChange(ctx, tx, expectedSeq, &seq); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE proxy_source SET name_payload=? WHERE id=?`, sealed, id)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if count != 1 {
			return errors.Join(err, sql.ErrNoRows)
		}
		return err
	})
	return seq, err
}
