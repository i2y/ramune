package ramune

import (
	"errors"
	goruntime "runtime"
	"strconv"
	"syscall"
	"unsafe"

	"github.com/i2y/ramune/internal/nodeos"
)

// installOSProcessLocked registers the natives of nodebinding/os.js and
// nodebinding/process_methods.js. Their operations are translations of the
// libuv functions of internal/nodeos; the JavaScript bindings give them
// node_os.cc's and node_process_methods.cc's shapes.
func (r *Runtime) installOSProcessLocked() error {
	if err := r.registerFuncLocked("__go_os", func(args []any) (any, error) {
		return r.osNativeCall(goFuncStringArg(args, 0), args[1:])
	}); err != nil {
		return err
	}
	return r.registerFuncLocked("__go_process_methods", func(args []any) (any, error) {
		return r.processNativeCall(goFuncStringArg(args, 0), args[1:])
	})
}

// installProcessStateSwitchLocked runs Node's bootstrap switch after the
// startup globals capture has made the lazy module graph usable. The switch
// attaches chdir/cwd/umask/abort and the POSIX credential setters to the
// process object; a worker gets does_not_own_process_state's unavailable
// operations.
func (r *Runtime) installProcessStateSwitchLocked() error {
	module := "internal/bootstrap/switches/does_own_process_state"
	if r.workerSelf != nil {
		module = "internal/bootstrap/switches/does_not_own_process_state"
	}
	return r.execLocked("globalThis.__ramuneUtil.requireNode(" + strconv.Quote(module) + ")")
}

func uvFailure(err error, syscallName string) []any {
	code := uvErrorOf(err)
	return []any{"error", float64(code), syscallName}
}

func errnoErrno(err error) syscall.Errno {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno
	}
	return syscall.EIO
}

func (r *Runtime) osNativeCall(op string, args []any) (any, error) {
	switch op {
	case "hostname":
		v, err := nodeos.Hostname()
		if err != nil {
			return uvFailure(err, "uv_os_gethostname"), nil
		}
		return v, nil
	case "home":
		// uv_os_homedir reads HOME with uv_os_getenv's rule on Unix: a set
		// but empty HOME is the answer; only an unset one falls back to
		// passwd. On Windows it reads USERPROFILE instead, whose value must
		// be long enough to be an absolute path, then the profile directory
		// of the process token.
		homeVar := "HOME"
		if goruntime.GOOS == "windows" {
			homeVar = "USERPROFILE"
		}
		if err := r.perms.CheckEnv(homeVar); err != nil {
			return "\x00ramune-permission:" + err.Error(), nil
		}
		if v, ok := r.procEnv.get(homeVar); ok {
			if goruntime.GOOS == "windows" && len(v) < 3 {
				return uvFailure(uvCodeError(uvErrorNumber("ENOENT")), "uv_os_homedir"), nil
			}
			return v, nil
		}
		_, euid, _, _, _ := nodeos.Credentials()
		p, err := nodeos.PasswdEntry(euid)
		if err != nil {
			return uvFailure(err, "uv_os_homedir"), nil
		}
		return p.HomeDir, nil
	case "osInfo":
		v, err := nodeos.Uname()
		if err != nil {
			return uvFailure(err, "uv_os_uname"), nil
		}
		return []any{v.Sysname, v.Version, v.Release, v.Machine}, nil
	case "uptime":
		v, err := nodeos.UptimeSeconds()
		if err != nil {
			return uvFailure(err, "uv_uptime"), nil
		}
		return v, nil
	case "totalmem":
		return float64(nodeos.TotalMemory()), nil
	case "freemem":
		return float64(nodeos.FreeMemory()), nil
	case "cpus":
		cpus, err := nodeos.CPUInfos()
		if err != nil {
			return nil, nil
		}
		out := make([]any, 0, len(cpus)*7)
		for _, c := range cpus {
			out = append(out, c.Model, float64(c.Speed), float64(c.Times.User), float64(c.Times.Nice), float64(c.Times.Sys), float64(c.Times.Idle), float64(c.Times.IRQ))
		}
		return out, nil
	case "interfaces":
		addrs, err := nodeos.InterfaceAddresses()
		if err != nil {
			if errnoErrno(err) == syscall.ENOSYS {
				return nil, nil
			}
			return uvFailure(err, "uv_interface_addresses"), nil
		}
		out := make([]any, 0, len(addrs)*7)
		for _, a := range addrs {
			scope := float64(-1)
			if a.HasScope {
				scope = float64(a.ScopeID)
			}
			out = append(out, a.Name, a.Address, a.Netmask, a.Family, a.MAC, a.Internal, scope)
		}
		return out, nil
	case "loadavg":
		v := nodeos.Loadavg()
		return []any{v[0], v[1], v[2]}, nil
	case "passwd":
		_, euid, _, _, _ := nodeos.Credentials()
		p, err := nodeos.PasswdEntry(euid)
		if err != nil {
			return uvFailure(err, "uv_os_get_passwd"), nil
		}
		return []any{float64(p.UID), float64(p.GID), p.Username, p.HomeDir, p.Shell, p.ShellValid}, nil
	case "priority":
		p, err := nodeos.Priority(goFuncIntArg(args, 0))
		if err != nil {
			return uvFailure(err, "uv_os_getpriority"), nil
		}
		return float64(p), nil
	case "setPriority":
		if err := nodeos.SetPriority(goFuncIntArg(args, 0), goFuncIntArg(args, 1)); err != nil {
			return uvFailure(err, "uv_os_setpriority"), nil
		}
		return float64(0), nil
	case "parallelism":
		return float64(nodeos.AvailableParallelism()), nil
	case "isBigEndian":
		return nativeEndiannessBig(), nil
	}
	return nil, errors.New("os native: unknown operation " + op)
}

func nativeEndiannessBig() bool {
	var x uint16 = 0x0102
	return *(*byte)(unsafePointerOfUint16(&x)) == 1
}

// unsafePointerOfUint16 keeps the endianness check in one place without
// exporting anything.
func unsafePointerOfUint16(x *uint16) *byte { return (*byte)(unsafe.Pointer(x)) }
