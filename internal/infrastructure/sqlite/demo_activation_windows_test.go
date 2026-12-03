package sqlite

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func Test0039DemoCandidateRequiresMatchingBackupAndVerifiedHash(t *testing.T) {
	ctx := t.Context()
	paths := t.TempDir()
	active, original, candidate := filepath.Join(paths, "active"), filepath.Join(paths, "original"), filepath.Join(paths, "candidate")
	legacy, err := OpenWorkspace(ctx, active)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.db.ExecContext(ctx, "PRAGMA user_version=1"); err != nil {
		_ = legacy.Close()
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	permissions, err := currentWorkspacePermissions()
	if err != nil {
		t.Fatal(err)
	}
	if err := permissions.createDirectory(original); err != nil {
		t.Fatal(err)
	}
	file := "workspace.sqlite"
	oldPath, activePath, candidatePath := filepath.Join(original, file), filepath.Join(active, file), filepath.Join(candidate, file)
	if err := copyDemoFile(activePath, oldPath); err != nil {
		t.Fatal(err)
	}
	originalHash, err := demoFileHash(oldPath)
	if err != nil {
		t.Fatal(err)
	}
	db, err := OpenWorkspace(ctx, candidate)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	expected, err := demoFileHash(candidatePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := ActivateDemoCandidate(ctx, active, original, candidate, strings.Repeat("0", 64)); err == nil {
		t.Fatal("candidate with incorrect hash replaced the original")
	}
	if err := verifyDemoHash(activePath, originalHash); err != nil {
		t.Fatal("failed activation changed the original file")
	}
	if err := os.WriteFile(activePath+"-wal", []byte("pending writes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ActivateDemoCandidate(ctx, active, original, candidate, expected); err == nil {
		t.Fatal("activation proceeded with a non-empty WAL")
	}
	if err := os.Remove(activePath + "-wal"); err != nil {
		t.Fatal(err)
	}
	// Simulate the observed clean workspace with an empty WAL and stale SHM.
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.WriteFile(activePath+suffix, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := ActivateDemoCandidate(ctx, active, original, candidate, expected); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(verifyDemoHash(activePath, expected), verifyDemoHash(oldPath, originalHash)); err != nil {
		t.Fatal(err)
	}
	activated, err := OpenWorkspace(ctx, active)
	if err != nil {
		t.Fatal(err)
	}
	if err := activated.Close(); err != nil {
		t.Fatal(err)
	}
	if err := copyDemoFile(oldPath, activePath+".restore"); err != nil {
		t.Fatal(err)
	}
	if err := moveDatabase(activePath+".restore", activePath, true); err != nil {
		t.Fatal(err)
	}
	restored, err := openLegacyDemo(ctx, activePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := restored.db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := verifyDemoHash(activePath, originalHash); err != nil {
		t.Fatal(err)
	}
}
