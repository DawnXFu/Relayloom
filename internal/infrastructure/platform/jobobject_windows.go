package platform

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Job owns a process tree. The primary process starts suspended via
// CreateProcess so we can assign pi.Process to the job and resume pi.Thread
// directly without enumerating system threads or calling OpenProcess/OpenThread.
type Job struct {
	handle    windows.Handle
	process   windows.Handle
	pid       uint32
	ctx       context.Context
	done      chan struct{}
	doneOnce  sync.Once
	ioWG      sync.WaitGroup
	ioMu      sync.Mutex
	ioErr     error
	waitOnce  sync.Once
	waitErr   error
	closeMu   sync.Mutex
	closed    bool
	closeOnce sync.Once
	closeErr  error
}

func StartJob(ctx context.Context, cmd *exec.Cmd, processLimit uint32) (*Job, error) {
	if cmd == nil || cmd.Path == "" {
		return nil, errors.New("missing command path")
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	handle, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE |
		windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS | windows.JOB_OBJECT_LIMIT_JOB_MEMORY
	limits.BasicLimitInformation.ActiveProcessLimit = processLimit
	limits.JobMemoryLimit = 512 << 20
	if _, err := windows.SetInformationJobObject(handle, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		_ = windows.CloseHandle(handle)
		return nil, err
	}

	args := cmd.Args
	if len(args) == 0 {
		args = []string{cmd.Path}
	}
	appName, err := windows.UTF16PtrFromString(cmd.Path)
	if err != nil {
		_ = windows.CloseHandle(handle)
		return nil, err
	}
	cmdLine, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(args))
	if err != nil {
		_ = windows.CloseHandle(handle)
		return nil, err
	}
	var dir *uint16
	if cmd.Dir != "" {
		dir, err = windows.UTF16PtrFromString(cmd.Dir)
		if err != nil {
			_ = windows.CloseHandle(handle)
			return nil, err
		}
	}

	flags := uint32(windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW)
	var envBlock []uint16
	var envPtr *uint16
	if len(cmd.Env) > 0 {
		envBlock, err = buildEnvBlock(cmd.Env)
		if err != nil {
			_ = windows.CloseHandle(handle)
			return nil, err
		}
		envPtr = &envBlock[0]
		flags |= windows.CREATE_UNICODE_ENVIRONMENT
	}

	siEx := windows.StartupInfoEx{}
	siEx.StartupInfo.Cb = uint32(unsafe.Sizeof(siEx.StartupInfo))
	var (
		inheritHandles bool
		attrList       *windows.ProcThreadAttributeListContainer
		childFiles     []*os.File
		pipeReaders    []pipeCopy
	)
	cleanupPipes := func() {
		for _, f := range childFiles {
			_ = f.Close()
		}
		for _, p := range pipeReaders {
			_ = p.r.Close()
		}
		if attrList != nil {
			attrList.Delete()
		}
	}

	if cmd.Stdout != nil || cmd.Stderr != nil {
		var inherited []windows.Handle
		openDevNull := func(flag int) (*os.File, error) {
			f, err := os.OpenFile(os.DevNull, flag, 0)
			if err != nil {
				return nil, err
			}
			if err := windows.SetHandleInformation(windows.Handle(f.Fd()), windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
				_ = f.Close()
				return nil, err
			}
			childFiles = append(childFiles, f)
			inherited = append(inherited, windows.Handle(f.Fd()))
			return f, nil
		}
		openPipe := func(dst io.Writer) (*os.File, error) {
			r, w, err := os.Pipe()
			if err != nil {
				return nil, err
			}
			if err := windows.SetHandleInformation(windows.Handle(w.Fd()), windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
				_ = r.Close()
				_ = w.Close()
				return nil, err
			}
			childFiles = append(childFiles, w)
			pipeReaders = append(pipeReaders, pipeCopy{r: r, dst: dst})
			inherited = append(inherited, windows.Handle(w.Fd()))
			return w, nil
		}

		inFile, err := openDevNull(os.O_RDONLY)
		if err != nil {
			cleanupPipes()
			_ = windows.CloseHandle(handle)
			return nil, err
		}
		var outFile, errFile *os.File
		if cmd.Stdout != nil {
			outFile, err = openPipe(cmd.Stdout)
		} else {
			outFile, err = openDevNull(os.O_WRONLY)
		}
		if err != nil {
			cleanupPipes()
			_ = windows.CloseHandle(handle)
			return nil, err
		}
		if cmd.Stderr != nil {
			errFile, err = openPipe(cmd.Stderr)
		} else {
			errFile, err = openDevNull(os.O_WRONLY)
		}
		if err != nil {
			cleanupPipes()
			_ = windows.CloseHandle(handle)
			return nil, err
		}

		attrList, err = windows.NewProcThreadAttributeList(1)
		if err != nil {
			cleanupPipes()
			_ = windows.CloseHandle(handle)
			return nil, err
		}
		if err := attrList.Update(
			windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST,
			unsafe.Pointer(&inherited[0]),
			uintptr(len(inherited))*unsafe.Sizeof(inherited[0]),
		); err != nil {
			cleanupPipes()
			_ = windows.CloseHandle(handle)
			return nil, err
		}

		siEx.StartupInfo.Cb = uint32(unsafe.Sizeof(siEx))
		siEx.StartupInfo.Flags = windows.STARTF_USESTDHANDLES
		siEx.StartupInfo.StdInput = windows.Handle(inFile.Fd())
		siEx.StartupInfo.StdOutput = windows.Handle(outFile.Fd())
		siEx.StartupInfo.StdErr = windows.Handle(errFile.Fd())
		siEx.ProcThreadAttributeList = attrList.List()
		flags |= windows.EXTENDED_STARTUPINFO_PRESENT
		inheritHandles = true
	}

	var pi windows.ProcessInformation
	err = windows.CreateProcess(appName, cmdLine, nil, nil, inheritHandles, flags, envPtr, dir, &siEx.StartupInfo, &pi)
	if attrList != nil {
		attrList.Delete()
	}
	for _, f := range childFiles {
		_ = f.Close()
	}
	if err != nil {
		for _, p := range pipeReaders {
			_ = p.r.Close()
		}
		_ = windows.CloseHandle(handle)
		return nil, err
	}
	defer windows.CloseHandle(pi.Thread)

	if err := windows.AssignProcessToJobObject(handle, pi.Process); err != nil {
		_ = windows.TerminateProcess(pi.Process, 1)
		_ = windows.CloseHandle(pi.Process)
		for _, p := range pipeReaders {
			_ = p.r.Close()
		}
		_ = windows.CloseHandle(handle)
		return nil, err
	}
	if _, err := windows.ResumeThread(pi.Thread); err != nil {
		_ = windows.TerminateProcess(pi.Process, 1)
		_ = windows.CloseHandle(pi.Process)
		for _, p := range pipeReaders {
			_ = p.r.Close()
		}
		_ = windows.CloseHandle(handle)
		return nil, err
	}

	job := &Job{
		handle:  handle,
		process: pi.Process,
		pid:     pi.ProcessId,
		ctx:     ctx,
		done:    make(chan struct{}),
	}

	for _, p := range pipeReaders {
		job.ioWG.Add(1)
		go func(pc pipeCopy) {
			defer job.ioWG.Done()
			defer pc.r.Close()
			if _, err := io.Copy(pc.dst, pc.r); err != nil {
				job.ioMu.Lock()
				if job.ioErr == nil {
					job.ioErr = err
				}
				job.ioMu.Unlock()
			}
		}(p)
	}

	if ctx != nil && ctx.Done() != nil {
		go func() {
			select {
			case <-ctx.Done():
				job.closeMu.Lock()
				if !job.closed {
					_ = windows.TerminateJobObject(handle, 1)
				}
				job.closeMu.Unlock()
			case <-job.done:
			}
		}()
	}

	return job, nil
}

type pipeCopy struct {
	r   *os.File
	dst io.Writer
}

func buildEnvBlock(env []string) ([]uint16, error) {
	var block []uint16
	for _, entry := range env {
		if entry == "" {
			continue
		}
		for i := 0; i < len(entry); i++ {
			if entry[i] == 0 {
				return nil, errors.New("environment entry contains NUL byte")
			}
		}
		block = append(block, utf16.Encode([]rune(entry))...)
		block = append(block, 0)
	}
	if len(block) == 0 {
		block = append(block, 0)
	}
	block = append(block, 0)
	return block, nil
}

func (j *Job) Pid() uint32 { return j.pid }

func (j *Job) Wait() error {
	j.waitOnce.Do(func() {
		_, waitErr := windows.WaitForSingleObject(j.process, windows.INFINITE)
		j.doneOnce.Do(func() { close(j.done) })
		var code uint32
		codeErr := windows.GetExitCodeProcess(j.process, &code)
		_ = windows.CloseHandle(j.process)
		j.ioWG.Wait()

		if waitErr != nil {
			j.waitErr = waitErr
			return
		}
		if codeErr != nil {
			j.waitErr = codeErr
			return
		}
		if code != 0 {
			if j.ctx != nil && j.ctx.Err() != nil {
				j.waitErr = j.ctx.Err()
				return
			}
			j.waitErr = fmt.Errorf("exit status %d", code)
			return
		}
		j.ioMu.Lock()
		j.waitErr = j.ioErr
		j.ioMu.Unlock()
	})
	return j.waitErr
}

func (j *Job) Close() error {
	j.closeOnce.Do(func() {
		j.doneOnce.Do(func() { close(j.done) })
		j.closeMu.Lock()
		j.closed = true
		j.closeErr = windows.CloseHandle(j.handle)
		j.closeMu.Unlock()
	})
	return j.closeErr
}
