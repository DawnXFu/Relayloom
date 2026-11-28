package sqlite

import (
	"bytes"
	"testing"
)

func TestWorkspaceLockAndKeySurviveReopen(t *testing.T) {
	directory := t.TempDir()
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
	aad := []byte(first.id)
	sealed := first.aead.Seal(nil, nil, plaintext, aad)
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
	decoded, err := second.aead.Open(nil, nil, sealed, aad)
	if err != nil || !bytes.Equal(decoded, plaintext) {
		t.Fatalf("workspace key did not survive reopen: %v", err)
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := second.aead.Open(nil, nil, sealed, aad); err == nil {
		t.Fatal("tampered payload accepted")
	}
}
