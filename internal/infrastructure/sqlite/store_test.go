package sqlite

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDatabaseTransactionAndReopen(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "workspace #1.sqlite")
	db, err := openDatabase(ctx, path, &workspaceMetadata{id: "synthetic", wrappedKey: []byte("fixture")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.ExecContext(ctx, `INSERT INTO object_identity (id,kind,owner_id) VALUES ('draft','group','missing')`); err == nil {
		t.Fatal("missing owner accepted")
	}
	abort := errors.New("abort write")
	err = inTransaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity (id,kind) VALUES ('draft','group')`); err != nil {
			return err
		}
		return abort
	})
	if !errors.Is(err, abort) {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO object_identity (id,kind) VALUES ('draft','group')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openDatabase(ctx, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var id string
	if err := reopened.QueryRowContext(ctx, `SELECT id FROM object_identity`).Scan(&id); err != nil || id != "draft" {
		t.Fatalf("reopen = %q, %v", id, err)
	}
}

func TestUnsupportedWorkspacePreservesDatabase(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "future.sqlite")
	db, err := sql.Open("sqlite", databaseURL(path, "rwc"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `PRAGMA application_id = 1380732749; PRAGMA user_version = 99`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := openDatabase(ctx, path, nil)
	if opened != nil {
		opened.Close()
	}
	if !errors.Is(err, ErrUnsupportedWorkspace) {
		t.Fatalf("unexpected error: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("unsupported database changed: %v", err)
	}
}
