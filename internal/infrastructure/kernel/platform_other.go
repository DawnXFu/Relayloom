//go:build !windows

package kernel

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
)

func checkLocalPath(path string) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if resolved != filepath.Clean(path) {
		return errors.New("symbolic links cannot host kernel files")
	}
	return nil
}

func privateTempDir(root string) (string, error) {
	return os.MkdirTemp(root, "relayloom-kernel-")
}

func runIsolated(cmd *exec.Cmd) error {
	return cmd.Run()
}
