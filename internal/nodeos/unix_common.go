//go:build darwin || linux

package nodeos

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// Hostname is uv_os_gethostname.
func Hostname() (string, error) { return os.Hostname() }

// SetPriority is uv_os_setpriority.
func SetPriority(pid, priority int) error {
	if pid == 0 {
		pid = os.Getpid()
	}
	return unix.Setpriority(unix.PRIO_PROCESS, pid, priority)
}

func convertRusage(ru *unix.Rusage, maxRSSDivider int64) Rusage {
	if maxRSSDivider == 0 {
		maxRSSDivider = 1
	}
	return Rusage{
		UtimeSec: ru.Utime.Sec, UtimeUsec: int64(ru.Utime.Usec),
		StimeSec: ru.Stime.Sec, StimeUsec: int64(ru.Stime.Usec),
		MaxRSS: ru.Maxrss / maxRSSDivider, IXRSS: ru.Ixrss, IDRSS: ru.Idrss, ISRSS: ru.Isrss,
		MinFlt: ru.Minflt, MajFlt: ru.Majflt, NSwap: ru.Nswap,
		InBlock: ru.Inblock, OuBlock: ru.Oublock, MsgSnd: ru.Msgsnd, MsgRcv: ru.Msgrcv,
		NSignals: ru.Nsignals, Nvcsw: ru.Nvcsw, Nivcsw: ru.Nivcsw,
	}
}

// Rusage is uv_getrusage. Thread is uv_getrusage_thread where the platform
// has RUSAGE_THREAD; elsewhere it is the process's usage, as libuv's fallback.
func RusageInfo(thread bool) (Rusage, error) {
	if thread {
		if ru, ok := rusageThreadInfo(); ok {
			return ru, nil
		}
	}
	who := unix.RUSAGE_SELF
	if thread {
		who = rusageThreadWho()
	}
	var ru unix.Rusage
	if err := unix.Getrusage(who, &ru); err != nil {
		return Rusage{}, err
	}
	return convertRusage(&ru, maxRSSDivider), nil
}

// Credentials are the process's POSIX credentials.
func Credentials() (uid, euid, gid, egid uint32, groups []uint32) {
	uid = uint32(os.Getuid())
	euid = uint32(os.Geteuid())
	gid = uint32(os.Getgid())
	egid = uint32(os.Getegid())
	gs, err := syscall.Getgroups()
	if err == nil {
		groups = make([]uint32, len(gs))
		for i, g := range gs {
			groups[i] = uint32(g)
		}
	}
	present := false
	for _, g := range groups {
		present = present || g == egid
	}
	if !present {
		groups = append(groups, egid)
	}
	return uid, euid, gid, egid, groups
}

// SetUID and the other setters are the POSIX credential system calls.
func SetUID(uid uint32) error  { return syscall.Setuid(int(uid)) }
func SetEUID(uid uint32) error { return syscall.Seteuid(int(uid)) }
func SetGID(gid uint32) error  { return syscall.Setgid(int(gid)) }
func SetEGID(gid uint32) error { return syscall.Setegid(int(gid)) }
func SetGroups(gids []uint32) error {
	gs := make([]int, len(gids))
	for i, g := range gids {
		gs[i] = int(g)
	}
	return syscall.Setgroups(gs)
}
func InitGroups(user string, gid uint32) error { return initGroups(user, gid) }

func errnoOr(err error, fallback syscall.Errno) syscall.Errno {
	if errno, ok := err.(syscall.Errno); ok {
		return errno
	}
	return fallback
}
