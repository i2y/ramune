//go:build linux

package ramune

import "golang.org/x/sys/unix"

// libuv's linux parts of its Unix streams (net_node_unix.go).

// nodeNetAbstractSockets is whether pipe names may be Linux's abstract
// ones, which begin with a NUL.
const nodeNetAbstractSockets = true

// nodeNetEPROTOTYPEIsReset is macOS's alone.
const nodeNetEPROTOTYPEIsReset = false

// nodeNetTCPKeepIdle is the option of a keepalive's idle time.
const nodeNetTCPKeepIdle = unix.TCP_KEEPIDLE

// nodeNetSocket is uv__socket: a non-blocking, close-on-exec socket.
func nodeNetSocket(domain int) (int, error) {
	return unix.Socket(domain, unix.SOCK_STREAM|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC, 0)
}

// nodeNetAccept is uv__accept over accept4.
func nodeNetAccept(fd int) (int, error) {
	for {
		nfd, _, err := unix.Accept4(fd, unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC)
		if err == unix.EINTR {
			continue
		}
		return nfd, err
	}
}

// nodeNetStreamOpenOptions: uv__stream_open sets no option on linux.
func nodeNetStreamOpenOptions(fd int) int64 { return 0 }
