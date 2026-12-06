package platform

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteFileRestrictedWritesExactBytesWithoutOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "artifact.txt")
	want := []byte("c3ludGhldGlj")
	if err := WriteFileRestricted(path, want); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileRestricted(path, []byte("other")); err == nil {
		t.Fatal("replaced existing file")
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("export bytes mismatched: %v", err)
	}
}

func TestWriteFileRestrictedReplaceOverwritesExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "artifact.yaml")
	if err := WriteFileRestricted(path, []byte("first")); err != nil {
		t.Fatal(err)
	}
	want := []byte("second-version")
	if err := WriteFileRestrictedReplace(path, want); err != nil {
		t.Fatalf("replace existing file failed: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("replaced bytes mismatched: %v", err)
	}
}
