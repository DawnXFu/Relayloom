package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

const (
	applicationID = 0x524C4F4D
	schemaVersion = 1
)

var ErrUnsupportedWorkspace = errors.New("unsupported workspace database")

// openDatabase requires the caller to hold the workspace lock. Only a new
// workspace may initialize a schema. Existing files are checked read-only.
type workspaceMetadata struct {
	id         string
	wrappedKey []byte
}

func openDatabase(ctx context.Context, path string, metadata *workspaceMetadata) (*sql.DB, error) {
	if metadata == nil {
		if err := checkVersion(ctx, path); err != nil {
			return nil, err
		}
	}
	mode := "rw"
	if metadata != nil {
		mode = "rwc"
	}
	db, err := sql.Open("sqlite", databaseURL(path, mode))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if metadata != nil {
		if err := inTransaction(ctx, db, func(tx *sql.Tx) error {
			if err := initializeSchema(tx); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO workspace_meta (id,workspace_id,wrapped_key) VALUES (1,?,?)`, metadata.id, metadata.wrappedKey)
			return err
		}); err != nil {
			db.Close()
			return nil, err
		}
	}
	var journalMode string
	err = db.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&journalMode)
	if err != nil || journalMode != "wal" {
		db.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("workspace requires WAL, got %q", journalMode)
	}
	return db, nil
}

func databaseURL(path, mode string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	query := url.Values{
		"mode":    {mode},
		"_pragma": {"foreign_keys(1)", "busy_timeout(5000)", "synchronous(FULL)", "trusted_schema(0)"},
	}
	return (&url.URL{Scheme: "file", Path: path, RawQuery: query.Encode()}).String()
}

func checkVersion(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", databaseURL(path, "ro"))
	if err != nil {
		return err
	}
	defer db.Close()
	var id, version int
	if err := db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); err != nil {
		return err
	}
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if id != applicationID || version != schemaVersion {
		return fmt.Errorf("%w (application ID %d, schema %d)", ErrUnsupportedWorkspace, id, version)
	}
	return nil
}

func inTransaction(ctx context.Context, db *sql.DB, work func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := work(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func initializeSchema(tx *sql.Tx) error {
	_, err := tx.Exec(fmt.Sprintf(`
		CREATE TABLE workspace_meta (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			workspace_id TEXT NOT NULL UNIQUE,
			wrapped_key BLOB NOT NULL,
			change_seq INTEGER NOT NULL DEFAULT 0 CHECK (change_seq >= 0)
		) STRICT;
		CREATE TABLE object_identity (
			id TEXT PRIMARY KEY,
			kind TEXT NOT NULL,
			owner_id TEXT REFERENCES object_identity(id),
			tombstone INTEGER NOT NULL DEFAULT 0 CHECK (tombstone IN (0, 1)),
			name_redacted TEXT
		) STRICT;
		CREATE TABLE tombstone_label (
			id TEXT PRIMARY KEY REFERENCES object_identity(id),
			payload BLOB NOT NULL
		) STRICT;
		PRAGMA application_id = %d;
		PRAGMA user_version = %d;
	`, applicationID, schemaVersion))
	return err
}
