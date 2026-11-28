"""Check that cancelling an isolated Windows job reaps a worker and its descendant."""

import ctypes
from ctypes import wintypes
import subprocess
import sys
import time


def kernel_function(kernel, name, result, *arguments):
    function = getattr(kernel, name)
    function.restype = result
    function.argtypes = arguments
    return function


def run():
    kernel = ctypes.WinDLL("kernel32", use_last_error=True)
    create_job = kernel_function(kernel, "CreateJobObjectW", wintypes.HANDLE, ctypes.c_void_p, wintypes.LPCWSTR)
    assign = kernel_function(kernel, "AssignProcessToJobObject", wintypes.BOOL, wintypes.HANDLE, wintypes.HANDLE)
    terminate = kernel_function(kernel, "TerminateJobObject", wintypes.BOOL, wintypes.HANDLE, wintypes.UINT)
    close = kernel_function(kernel, "CloseHandle", wintypes.BOOL, wintypes.HANDLE)
    open_process = kernel_function(kernel, "OpenProcess", wintypes.HANDLE, wintypes.DWORD, wintypes.BOOL, wintypes.DWORD)
    wait = kernel_function(kernel, "WaitForSingleObject", wintypes.DWORD, wintypes.HANDLE, wintypes.DWORD)

    def check(value):
        if not value:
            raise ctypes.WinError(ctypes.get_last_error())
        return value

    job = check(create_job(None, None))
    child_handle = None
    worker = None
    try:
        worker = subprocess.Popen(
            [sys.executable, __file__, "worker"],
            stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True,
        )
        worker_handle = check(open_process(0x0001 | 0x0100, False, worker.pid))
        try:
            check(assign(job, worker_handle))
        finally:
            check(close(worker_handle))
        # The worker cannot launch its descendant until job assignment succeeds.
        worker.stdin.write("spawn\n")
        worker.stdin.flush()
        child_pid = int(worker.stdout.readline())
        child_handle = check(open_process(0x00100000, False, child_pid))
        start = time.monotonic()
        check(terminate(job, 71))
        assert worker.wait(timeout=5) == 71
        assert wait(child_handle, 5000) == 0
        print(f"job cancellation killed worker and descendant in {(time.monotonic()-start)*1000:.1f} ms")
    finally:
        terminate(job, 71)
        if worker is not None and worker.poll() is None:
            worker.kill()
            worker.wait(timeout=5)
        if child_handle:
            close(child_handle)
        close(job)


if __name__ == "__main__":
    if sys.argv[1:] == ["worker"]:
        if sys.stdin.readline().strip() == "spawn":
            child = subprocess.Popen([sys.executable, "-c", "import time; time.sleep(10)"])
            print(child.pid, flush=True)
            child.wait(timeout=12)
    else:
        run()
