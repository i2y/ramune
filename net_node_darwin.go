//go:build darwin

package ramune

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// libuv's darwin parts of its Unix streams (net_node_unix.go).

// nodeNetAbstractSockets is whether pipe names may be Linux's abstract
// ones, which begin with a NUL.
const nodeNetAbstractSockets = false

// nodeNetEPROTOTYPEIsReset: uv__try_write reports macOS's EPROTOTYPE, the
// error of a write racing the peer's close, as ECONNRESET.
const nodeNetEPROTOTYPEIsReset = true

// nodeNetTCPKeepIdle is the option of a keepalive's idle time:
// TCP_KEEPALIVE on darwin.
const nodeNetTCPKeepIdle = unix.TCP_KEEPALIVE

// nodeNetSocket is uv__socket without SOCK_NONBLOCK and SOCK_CLOEXEC: the
// socket is made non-blocking and close-on-exec after it is made, under
// the lock os/exec forks under, and does not raise SIGPIPE.
func nodeNetSocket(domain int) (int, error) {
	syscall.ForkLock.RLock()
	fd, err := unix.Socket(domain, unix.SOCK_STREAM, 0)
	if err == nil {
		unix.CloseOnExec(fd)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return -1, err
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		unix.Close(fd)
		return -1, err
	}
	unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_NOSIGPIPE, 1)
	return fd, nil
}

// nodeNetAccept is uv__accept without accept4.
func nodeNetAccept(fd int) (int, error) {
	for {
		syscall.ForkLock.RLock()
		nfd, _, err := unix.Accept(fd)
		if err == nil {
			unix.CloseOnExec(nfd)
		}
		syscall.ForkLock.RUnlock()
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return -1, err
		}
		if err := unix.SetNonblock(nfd, true); err != nil {
			unix.Close(nfd)
			return -1, err
		}
		return nfd, nil
	}
}

// nodeNetStreamOpenOptions is uv__stream_open's darwin part: out-of-band
// data comes inline (SO_OOBINLINE), which a descriptor that is not a
// socket ignores.
func nodeNetStreamOpenOptions(fd int) int64 {
	if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_OOBINLINE, 1); err != nil && err != unix.ENOTSOCK && err != unix.EINVAL {
		return uvErrno(err)
	}
	return 0
}
