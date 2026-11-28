package sqlite

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestWorkspaceLockAndKeySurviveReopen(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "workspace")
	first, err := OpenWorkspace(t.Context(), directory)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := OpenWorkspace(t.Context(), directory); err == nil {
		other.Close()
		first.Close()
		t.Fatal("concurrent workspace open succeeded")
	}
	plaintext := []byte("synthetic workspace payload")
	identity := PayloadIdentity{ObjectID: "fixture", Kind: "artifact", Version: 1}
	sealed, err := first.SealPayload(identity, plaintext)
	if err != nil {
		first.Close()
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := OpenWorkspace(t.Context(), directory)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if second.id != first.id {
		t.Fatal("workspace identity changed")
	}
	decoded, err := second.OpenPayload(identity, sealed)
	if err != nil || !bytes.Equal(decoded, plaintext) {
		t.Fatalf("workspace key did not survive reopen: %v", err)
	}
	if _, err := second.OpenPayload(PayloadIdentity{ObjectID: "fixture", Kind: "artifact", Version: 2}, sealed); err == nil {
		t.Fatal("payload accepted under another version")
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := second.OpenPayload(identity, sealed); err == nil {
		t.Fatal("tampered payload accepted")
	}
}

func TestWorkspaceRefusesInheritedPermissions(t *testing.T) {
	directory := t.TempDir()
	workspace, err := OpenWorkspace(t.Context(), directory)
	if err == nil {
		workspace.Close()
		t.Fatal("opened an unprotected workspace directory")
	}
	if _, err := os.Stat(filepath.Join(directory, "workspace.lock")); !os.IsNotExist(err) {
		t.Fatalf("preflight modified unsafe directory: %v", err)
	}
}

func TestWorkspaceRefusesUnknownSchemaWithoutWritingDatabase(t *testing.T) {
	ctx := t.Context()
	directory := filepath.Join(t.TempDir(), "workspace")
	workspace, err := OpenWorkspace(ctx, directory)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.db.ExecContext(ctx, `PRAGMA user_version=99`); err != nil {
		workspace.Close()
		t.Fatal(err)
	}
	if err := workspace.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "workspace.sqlite")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err = OpenWorkspace(ctx, directory)
	if workspace != nil {
		workspace.Close()
	}
	if !errors.Is(err, ErrUnsupportedWorkspace) {
		t.Fatalf("unexpected startup result: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("unsupported workspace changed: %v", err)
	}
}

func TestWorkspaceRecoveryAfterProcessKill(t *testing.T) {
	if directory := os.Getenv("RELAYLOOM_CRASH_FIXTURE"); directory != "" {
		ctx := t.Context()
		workspace, err := OpenWorkspace(ctx, directory)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := workspace.db.ExecContext(ctx, `INSERT INTO object_identity (id,kind) VALUES ('committed','group')`); err != nil {
			t.Fatal(err)
		}
		transaction, err := workspace.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := transaction.ExecContext(ctx, `INSERT INTO object_identity (id,kind) VALUES ('pending','group')`); err != nil {
			t.Fatal(err)
		}
		os.Stdout.WriteString("crash fixture ready\n")
		time.Sleep(time.Minute)
		t.Fatal("fixture was not terminated")
	}
	directory := filepath.Join(t.TempDir(), "workspace")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	process := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorkspaceRecoveryAfterProcessKill$")
	process.Env = append(os.Environ(), "RELAYLOOM_CRASH_FIXTURE="+directory)
	output, err := process.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	line, readErr := bufio.NewReader(output).ReadString('\n')
	killErr := process.Process.Kill()
	_ = process.Wait()
	if readErr != nil || line != "crash fixture ready\n" || killErr != nil {
		t.Fatalf("child did not reach the crash point: %q, %v, %v", line, readErr, killErr)
	}
	workspace, err := OpenWorkspace(t.Context(), directory)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	var ids string
	if err := workspace.db.QueryRowContext(t.Context(), `SELECT group_concat(id) FROM object_identity`).Scan(&ids); err != nil || ids != "committed" {
		t.Fatalf("recovered IDs %q: %v", ids, err)
	}
}
