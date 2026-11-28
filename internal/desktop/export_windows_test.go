package desktop

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestArtifactExportWritesExactBytesWithoutOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "artifact.txt")
	want := []byte("c3ludGhldGlj")
	if err := writeArtifact(path, want); err != nil {
		t.Fatal(err)
	}
	if err := writeArtifact(path, []byte("other")); err == nil {
		t.Fatal("replaced existing file")
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("export bytes mismatched: %v", err)
	}
}
