//go:build windows

package main

import (
	"os/exec"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// watchChildJob is libuv's global job object (uv__init_global_job_handle in
// src/win/process.c), which Node's watch mode puts its child in through
// child_process: closing the job kills the processes assigned to it, and
// only this process holds its handle, so the child dies with the watcher
// however the watcher ends. Silent breakaway keeps the child's own
// processes out of the job, as libuv does. It is 0 when Windows refused to
// make it.
var watchChildJob = sync.OnceValue(func() windows.Handle {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK |
		windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK |
		windows.JOB_OBJECT_LIMIT_DIE_ON_UNHANDLED_EXCEPTION |
		windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return 0
	}
	return job
})

// tieChildToWatcher assigns the started child of cmd to watchChildJob. As
// in libuv, a refusal (this process runs in a job that allows no nesting)
// leaves the child without that tie.
func tieChildToWatcher(cmd *exec.Cmd) {
	job := watchChildJob()
	if job == 0 {
		return
	}
	// cmd.Process keeps a handle to the process open, so its pid names it
	// until it is waited for.
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(process)
	windows.AssignProcessToJobObject(job, process)
}
