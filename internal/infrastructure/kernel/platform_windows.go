package kernel

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"unsafe"

	"github.com/google/uuid"
	"golang.org/x/sys/windows"
	"relayloom/internal/infrastructure/platform"
)

func checkLocalPath(path string) error {
	volume := filepath.VolumeName(path)
	if len(volume) != 2 || volume[1] != ':' {
		return errors.New("kernel path is not on a local drive")
	}
	root, err := windows.UTF16PtrFromString(volume + `\`)
	if err != nil || windows.GetDriveType(root) != windows.DRIVE_FIXED {
		return errors.New("kernel path is not on a fixed local drive")
	}
	for current := filepath.Clean(path); current != volume+`\`; current = filepath.Dir(current) {
		name, err := windows.UTF16PtrFromString(current)
		if err != nil {
			return err
		}
		attributes, err := windows.GetFileAttributes(name)
		if err != nil {
			return err
		}
		if attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return errors.New("reparse points cannot host kernel files")
		}
	}
	return nil
}

func privateTempDir(root string) (string, error) {
	if err := checkLocalPath(root); err != nil {
		return "", err
	}
	tokenUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;" + tokenUser.User.Sid.String() + ")")
	if err != nil {
		return "", err
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return "", err
	}
	path := filepath.Join(root, "relayloom-kernel-"+id.String())
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	if err := windows.CreateDirectory(name, &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}); err != nil {
		return "", err
	}
	return path, nil
}

func runIsolated(ctx context.Context, cmd *exec.Cmd) error {
	job, err := StartIsolated(ctx, cmd, 1)
	if err != nil {
		return err
	}
	defer job.Close()
	return job.Wait()
}

func StartIsolated(ctx context.Context, cmd *exec.Cmd, processLimit uint32) (*platform.Job, error) {
	systemRoot, err := windows.GetWindowsDirectory()
	if err != nil {
		return nil, err
	}
	cmd.Env = append(cmd.Env, "SYSTEMROOT="+systemRoot, "WINDIR="+systemRoot, "PATH="+filepath.Join(systemRoot, "System32"))
	return platform.StartJob(ctx, cmd, processLimit)
}
