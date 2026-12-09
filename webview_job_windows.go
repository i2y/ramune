//go:build windows

package ramune

import (
	"os/exec"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// chromeJob is a job object whose processes are killed when its last
// handle closes. Its handle stays open for the life of the process, which
// closes it however it exits, so every Chrome it started goes with it.
var chromeJob struct {
	once   sync.Once
	handle windows.Handle
}

// chromeProcessStarted puts Chrome in chromeJob. A process can be assigned
// to a job object only once it exists.
func chromeProcessStarted(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	chromeJob.once.Do(func() {
		job, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			return
		}
		info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
		info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		if _, err := windows.SetInformationJobObject(
			job,
			windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)),
			uint32(unsafe.Sizeof(info)),
		); err != nil {
			windows.CloseHandle(job)
			return
		}
		chromeJob.handle = job
	})
	if chromeJob.handle == 0 {
		return
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(process)
	_ = windows.AssignProcessToJobObject(chromeJob.handle, process)
}
