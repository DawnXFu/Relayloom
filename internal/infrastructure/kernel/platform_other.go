//go:build !windows

package kernel

import (
	"context"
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

func runIsolated(_ context.Context, cmd *exec.Cmd) error {
	return cmd.Run()
}
