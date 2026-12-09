package ramune

import (
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
)

// The working directory and the file mode creation mask belong to the
// process, as in Node.js, where only the main thread may change them:
// process.chdir and process.umask of any Runtime but a worker's change them
// for every Runtime. process.cwd() keeps the directory it read until a
// chdir, as Node's wrappedCwd does (lib/internal/bootstrap/switches/
// does_own_process_state.js). cwdGeneration counts the chdirs of every
// Runtime, as the counter Node's main thread shares with its workers
// (lib/internal/worker.js) does, so that each Runtime reads the directory
// again after one.
var cwdGeneration atomic.Uint64

// getwd is uv_cwd: the directory getcwd(3) names. os.Getwd returns $PWD
// instead when it names the same directory, maybe through a symbolic link.
func getwd() (string, error) {
	for {
		dir, err := syscall.Getwd()
		if err != syscall.EINTR {
			return dir, err
		}
	}
}

// uvCodeError is an error libuv itself returns, used where no system error
// carries its code.
type uvCodeError int

func (e uvCodeError) Error() string { return "libuv error" }
func (e uvCodeError) UVError() int  { return int(e) }

// uvErrorOf is the libuv error code of err, a system call's error or an
// error libuv itself returns.
func uvErrorOf(err error) int {
	var coded interface{ UVError() int }
	if errors.As(err, &coded) {
		return coded.UVError()
	}
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return uvErrorNumber("EIO")
	}
	return uvErrorCode(errno)
}

// installProcessDirLocked installs the natives of process.cwd, process.chdir
// and process.umask (nodecompat.go).
func (r *Runtime) installProcessDirLocked() error {
	// The directory process.cwd() returned, and the generation it is of. The
	// natives run on the engine goroutine only.
	var cached string
	var cachedGeneration uint64
	natives := map[string]GoFunc{
		// __go_cwd() is the working directory, or the libuv error code of
		// reading it.
		"__go_cwd": func([]any) (any, error) {
			generation := cwdGeneration.Load()
			if cached != "" && cachedGeneration == generation {
				return cached, nil
			}
			dir, err := getwd()
			if err != nil {
				return float64(uvErrorOf(err)), nil
			}
			cached, cachedGeneration = dir, generation
			return dir, nil
		},
		// __go_chdir(directory) changes the working directory, as uv_chdir,
		// once the read permission allows it, as Node's permission model
		// does. It returns null, ['denied', message, directory], or ['uv',
		// code, the working directory, directory].
		"__go_chdir": func(args []any) (any, error) {
			dir, _ := argAt(args, 0).(string)
			return runtimeChdir(r, dir), nil
		},
		// __go_umask(mask) sets the file mode creation mask to mask, a
		// 32-bit unsigned integer, and returns the one it replaced;
		// __go_umask() returns the mask.
		"__go_umask": func(args []any) (any, error) {
			mask, set := argAt(args, 0).(float64)
			return float64(processUmask(uint32(mask), set)), nil
		},
		// __go_owns_process_state() is whether the Runtime may change the
		// process's state, which a worker's may not.
		"__go_owns_process_state": func([]any) (any, error) {
			return r.workerSelf == nil, nil
		},
	}
	for name, fn := range natives {
		if err := r.registerFuncLocked(name, fn); err != nil {
			return err
		}
	}
	return nil
}

// runtimeChdir is the chdir native's operation, shared by the process_methods
// binding. Its result is null, ['denied', message, directory], or ['uv',
// code, the working directory, directory].
func runtimeChdir(r *Runtime, dir string) any {
	// uv_chdir takes a C string, which ends at the first NUL.
	if i := strings.IndexByte(dir, 0); i >= 0 {
		dir = dir[:i]
	}
	if err := r.perms.CheckRead(dir); err != nil {
		return []any{"denied", err.Error(), dir}
	}
	if err := os.Chdir(dir); err != nil {
		cwd, _ := getwd()
		return []any{"uv", float64(uvErrorOf(err)), cwd, dir}
	}
	cwdGeneration.Add(1)
	return nil
}

// argAt is args[i], or nil past its end.
func argAt(args []any, i int) any {
	if i < len(args) {
		return args[i]
	}
	return nil
}
