package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestOpenSelectedFileAcceptsRegularLocalFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pack.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := OpenSelectedFile(path)
	if err != nil {
		t.Fatalf("expected a regular local file to open, got %v", err)
	}
	file.Close()
}

func TestOpenSelectedFileRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.json")
	if err := os.WriteFile(target, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, link); err != nil {
		// Creating a symbolic link needs SeCreateSymbolicLinkPrivilege, which a
		// plain account lacks; a directory junction is the same kind of reparse
		// point and needs no privilege.
		t.Logf("symlink creation unavailable (%v); falling back to a junction", err)
		junction := filepath.Join(dir, "junction")
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, dir).CombinedOutput(); err != nil {
			t.Skipf("neither a symlink nor a junction can be created here: %v: %s", err, out)
		}
		link = filepath.Join(junction, "target.json")
	}
	file, err := OpenSelectedFile(link)
	if err == nil {
		file.Close()
		t.Fatalf("expected a redirected path %q to be rejected", link)
	}
}
