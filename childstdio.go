package ramune

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"syscall"
)

// childStdioSpec is one entry of options.stdio after the JavaScript of
// getValidStdio has translated it: a pipe (overlapped is a pipe on Unix),
// the null device, or a descriptor of the parent. Readable means the child
// reads the pipe and the parent writes it; writable means the child writes
// it and the parent reads it, as libuv names the pipe's ends.
type childStdioSpec struct {
	Type         string `json:"type"`
	FD           int    `json:"fd"`
	Readable     bool   `json:"readable"`
	Writable     bool   `json:"writable"`
	InputPayload int    `json:"inputPayload"`
}

// childSpawnError is a spawn preparation failure, with the libuv error
// uv_spawn returns for it, which spawn throws and spawnSync returns as
// Node's do. It is not a failure to make a pipe, for which the asynchronous
// backend keeps its deferred-spawn fallback.
type childSpawnError struct {
	errno int
	what  string
}

func (e *childSpawnError) Error() string {
	return e.what
}

// childPipeEnd is a parent's end of a socket-pair pipe. Shutdown before
// close wakes a reader blocked on the same end when a descendant still holds
// the child's end open, as closing a libuv stream does. Close alone does not
// reliably interrupt a blocking read on another goroutine.
type childPipeEnd struct {
	*os.File
}

func (e *childPipeEnd) Close() error {
	return closeChildPipeEnd(e.File)
}

func (e *childPipeEnd) ShutdownWrite() error {
	return shutdownChildPipeWrite(e.File)
}

// childStdioSetup are the parent's ends of the pipes of a command, and the
// duplicated or opened files whose descriptors the child inherits. The
// latter close as soon as Start has handed them to the child; the parent's
// own descriptors are never wrapped in an os.File that could close them.
type childStdioSetup struct {
	stdin      io.WriteCloser
	inputs     map[int]io.WriteCloser
	outputs    map[int]io.ReadCloser
	afterStart []*os.File
	afterSeen  map[*os.File]bool
}

func (s *childStdioSetup) rememberAfterStart(file *os.File) {
	if file == nil || s.afterSeen[file] {
		return
	}
	s.afterSeen[file] = true
	s.afterStart = append(s.afterStart, file)
}

// closeAfterStart closes the duplicates and null-device files once Start
// has duplicated them into the child. Closing one earlier could close the
// descriptor the child is meant to inherit; closing none would leak it.
func (s *childStdioSetup) closeAfterStart() {
	for _, file := range s.afterStart {
		_ = file.Close()
	}
	s.afterStart = nil
	s.afterSeen = make(map[*os.File]bool)
}

// closeParentPipes closes the parent's pipe ends, as destroying a child's
// streams or killing a synchronous child does.
func (s *childStdioSetup) closeParentPipes() {
	for _, in := range s.inputs {
		_ = in.Close()
	}
	for _, out := range s.outputs {
		_ = out.Close()
	}
}

func childErrnoOf(err error) int {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return uvErrorCode(errno)
	}
	return uvErrorCode(syscall.EINVAL)
}

// parentStdioFile is the file a child inherits for fd, which is not
// negative. Descriptors 0, 1 and 2 use the process's own os.Files. Any
// other descriptor is duplicated: an os.File closes its descriptor when it
// is collected, and that must never happen to a descriptor the parent still
// owns.
func parentStdioFile(fd int) (*os.File, bool, error) {
	switch fd {
	case 0:
		return os.Stdin, false, nil
	case 1:
		return os.Stdout, false, nil
	case 2:
		return os.Stderr, false, nil
	}
	dup, err := dupChildStdioFD(fd)
	if err != nil {
		return nil, false, &childSpawnError{errno: childErrnoOf(err), what: fmt.Sprintf("dup fd %d: %v", fd, err)}
	}
	return os.NewFile(uintptr(dup), fmt.Sprintf("child-fd-%d", fd)), true, nil
}

// setupChildStdio prepares cmd's stdio as libuv's uv_spawn options prepare
// it; each slice index is the child descriptor of that number. A pipe past
// index 2 is a one-way pipe the parent reads, which is what the synchronous
// runner needs; the asynchronous JavaScript refuses it because it cannot
// expose Node's full-duplex stream.
func setupChildStdio(cmd *exec.Cmd, stdio []childStdioSpec) (*childStdioSetup, error) {
	setup := &childStdioSetup{
		inputs:    make(map[int]io.WriteCloser),
		outputs:   make(map[int]io.ReadCloser),
		afterSeen: make(map[*os.File]bool),
	}
	nullFiles := make(map[int]*os.File)
	nullDev := func(childFD int) (*os.File, error) {
		// libuv's child opens the null device read-only for descriptor 0
		// and for reading and writing for 1 and 2 (uv__process_child_init,
		// and the posix_spawn flow on macOS).
		mode := os.O_RDWR
		if childFD == 0 {
			mode = os.O_RDONLY
		}
		if nullFiles[mode] != nil {
			return nullFiles[mode], nil
		}
		file, err := os.OpenFile(os.DevNull, mode, 0)
		if err != nil {
			return nil, err
		}
		nullFiles[mode] = file
		setup.rememberAfterStart(file)
		return file, nil
	}
	// The parent descriptors libuv makes blocking (blockingParentFD).
	blocking := make(map[int]bool)

	fail := func(err error) (*childStdioSetup, error) {
		setup.closeParentPipes()
		setup.closeAfterStart()
		return nil, err
	}

	for i, spec := range stdio {
		if spec.Type == "" {
			spec.Type = "pipe"
			spec.Readable = i == 0
			spec.Writable = i != 0
		}

		isPipe := spec.Type == "pipe" || spec.Type == "overlapped"
		if isPipe {
			// libuv's pipes are socket pairs on Unix, so a descriptor remains
			// connected even when the flags use it in the unusual direction
			// (which can happen after getValidStdio skips a direct input
			// entry of a synchronous spawn). childPipePair is a plain pipe
			// where a socket pair is unavailable; the usual directions are
			// the same either way.
			readEnd, writeEnd, err := childPipePair()
			if err != nil {
				return fail(err)
			}
			if !spec.Readable && !spec.Writable {
				_ = readEnd.Close()
				_ = writeEnd.Close()
				return fail(&childSpawnError{errno: uvErrorCode(syscall.EINVAL), what: "child stdio pipe is neither readable nor writable"})
			}
			var childEnd, parentEnd *os.File
			if spec.Readable && !spec.Writable {
				childEnd = readEnd
				parentEnd = writeEnd
			} else {
				childEnd = writeEnd
				parentEnd = readEnd
			}
			parentEndIO := &childPipeEnd{parentEnd}
			if spec.Readable {
				setup.inputs[i] = parentEndIO
				if i == 0 {
					setup.stdin = parentEndIO
				}
			}
			if spec.Writable {
				setup.outputs[i] = parentEndIO
			}
			setup.rememberAfterStart(childEnd)
			switch i {
			case 0:
				cmd.Stdin = childEnd
			case 1:
				cmd.Stdout = childEnd
			case 2:
				cmd.Stderr = childEnd
			default:
				cmd.ExtraFiles = append(cmd.ExtraFiles, childEnd)
			}
			continue
		}

		fd := spec.FD
		if spec.Type == "inherit" {
			fd = i
		}
		if spec.Type == "fd" && fd == -1 {
			// uv__process_init_stdio refuses the descriptor -1.
			return fail(&childSpawnError{errno: uvErrorCode(syscall.EINVAL), what: "child stdio fd -1: invalid argument"})
		}
		var file *os.File
		switch {
		case spec.Type == "ignore" || ((spec.Type == "inherit" || spec.Type == "fd") && fd < 0):
			// An ignored entry, or a descriptor below -1, has no descriptor
			// in libuv's child setup: the child gets the null device as its
			// descriptor 0, 1 or 2, and a later descriptor stays closed (a
			// nil ExtraFiles entry closes it).
			if i <= 2 {
				var err error
				file, err = nullDev(i)
				if err != nil {
					return fail(err)
				}
			}
		case spec.Type == "inherit" || spec.Type == "fd":
			var closeAfter bool
			var err error
			file, closeAfter, err = parentStdioFile(fd)
			if err != nil {
				return fail(err)
			}
			if blockingParentFD(i) {
				blocking[fd] = true
			}
			if closeAfter {
				setup.rememberAfterStart(file)
			}
		default:
			return fail(&childSpawnError{errno: uvErrorCode(syscall.EINVAL), what: "child stdio: unknown type " + spec.Type})
		}

		switch i {
		case 0:
			cmd.Stdin = file
		case 1:
			cmd.Stdout = file
		case 2:
			cmd.Stderr = file
		default:
			cmd.ExtraFiles = append(cmd.ExtraFiles, file)
		}
	}

	// The mode belongs to the open file description the parent shares, so
	// clearing it before Start has the effect of clearing it in the child.
	// Ramune's stdin handle tolerates a descriptor that has become blocking.
	for fd := range blocking {
		clearChildStdioNonblock(fd)
	}
	return setup, nil
}

// blockingParentFD reports whether libuv clears O_NONBLOCK on the parent
// descriptor a child inherits as its descriptor childFD. On macOS uv_spawn
// prepares the child with posix_spawn, which makes every inherited
// descriptor blocking; elsewhere the forked child makes its descriptors 0,
// 1 and 2 blocking, and leaves the others as they are.
func blockingParentFD(childFD int) bool {
	return childFD <= 2 || runtime.GOOS == "darwin"
}
