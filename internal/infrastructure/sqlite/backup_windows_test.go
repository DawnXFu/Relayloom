package sqlite

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestBackupRestoreCommitsTogetherAndRejectsCorruption(t *testing.T) {
	ctx := t.Context()
	directory := filepath.Join(t.TempDir(), "workspace")
	workspace, err := OpenWorkspace(ctx, directory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if workspace != nil {
			workspace.Close()
		}
	}()
	id := workspace.id
	identity := PayloadIdentity{ObjectID: "target", Kind: "artifact", Version: 1}
	plaintext := []byte("synthetic effective artifact")
	sealed, err := workspace.SealPayload(identity, plaintext)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.db.ExecContext(ctx, `CREATE TABLE fixture_artifact(bytes BLOB NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.db.ExecContext(ctx, `INSERT INTO fixture_artifact VALUES (?)`, sealed); err != nil {
		t.Fatal(err)
	}
	var backup bytes.Buffer
	if err := workspace.Backup(ctx, &backup); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(backup.Bytes(), plaintext) {
		t.Fatal("backup contains plaintext artifact")
	}
	if err := RestoreWorkspace(ctx, directory, bytes.NewReader(backup.Bytes())); err == nil {
		t.Fatal("restore bypassed the active workspace lock")
	}
	if _, err := workspace.db.ExecContext(ctx, `DELETE FROM fixture_artifact`); err != nil {
		t.Fatal(err)
	}
	if err := workspace.Close(); err != nil {
		t.Fatal(err)
	}
	workspace = nil
	corrupt := bytes.Clone(backup.Bytes())
	corrupt[len(corrupt)-1] ^= 1
	if err := RestoreWorkspace(ctx, directory, bytes.NewReader(corrupt)); err == nil {
		t.Fatal("corrupt backup was accepted")
	}
	workspace, err = OpenWorkspace(ctx, directory)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := workspace.db.QueryRowContext(ctx, `SELECT count(*) FROM fixture_artifact`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("invalid restore changed current workspace: %d, %v", count, err)
	}
	if err := workspace.Close(); err != nil {
		t.Fatal(err)
	}
	workspace = nil
	if err := RestoreWorkspace(ctx, directory, bytes.NewReader(backup.Bytes())); err != nil {
		t.Fatal(err)
	}
	workspace, err = OpenWorkspace(ctx, directory)
	if err != nil {
		t.Fatal(err)
	}
	if workspace.id != id {
		t.Fatal("workspace identity changed during restore")
	}
	var restored []byte
	if err := workspace.db.QueryRowContext(ctx, `SELECT bytes FROM fixture_artifact`).Scan(&restored); err != nil {
		t.Fatal(err)
	}
	decoded, err := workspace.OpenPayload(identity, restored)
	if err != nil || !bytes.Equal(decoded, plaintext) {
		t.Fatalf("restored artifact did not match: %v", err)
	}
}
