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
	schemaVersion = 5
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
			if err := ensureSchema(ctx, tx); err != nil {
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
	if metadata == nil {
		// Existing workspaces may predate a table added by a later build; the
		// idempotent schema keeps reads probe-free from here on.
		if err := inTransaction(ctx, db, func(tx *sql.Tx) error { return applySchema(ctx, tx) }); err != nil {
			db.Close()
			return nil, err
		}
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

func readWorkspaceVersion(ctx context.Context, path string) (int, error) {
	db, err := sql.Open("sqlite", databaseURL(path, "ro"))
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var id, version int
	if err := db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); err != nil {
		return 0, err
	}
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return 0, err
	}
	if id != applicationID || (version != 3 && version != 4 && version != 5) {
		return 0, fmt.Errorf("%w (application ID %d, schema %d)", ErrUnsupportedWorkspace, id, version)
	}
	return version, nil
}

func checkVersion(ctx context.Context, path string) error {
	version, err := readWorkspaceVersion(ctx, path)
	if err != nil {
		return err
	}
	if version != schemaVersion {
		return fmt.Errorf("%w (schema %d)", ErrUnsupportedWorkspace, version)
	}
	return nil
}

// checkpoint folds the write-ahead log back into the main file. Callers must
// hold the workspace lock.
func checkpoint(ctx context.Context, db *sql.DB) error {
	var busy, frames, checkpointed int
	if err := db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &frames, &checkpointed); err != nil {
		return err
	}
	if busy != 0 || frames != checkpointed {
		return errors.New("current workspace could not be checkpointed")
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
