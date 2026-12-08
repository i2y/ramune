//go:build darwin || linux

package ramune

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// net_node_unix.go is the Go half of Ramune's port of libuv 1.52.1's Unix
// streams (deps/uv/src/unix/stream.c, tcp.c and pipe.c), which
// nodebinding/stream_wrap.js, tcp_wrap.js and pipe_wrap.js drive as Node's
// stream_wrap.cc, tcp_wrap.cc and pipe_wrap.cc drive libuv.
//
// A handle's state is libuv's: its flags, its write queue, its connect and
// shutdown requests and its delayed error. Where libuv waits in its poll
// phase for a socket to be readable or writable, a goroutine of the handle
// waits in Go's netpoller, through the syscall.RawConn of an os.File over
// the socket, and makes the system calls libuv makes then: read, accept,
// the writes of the write queue, the check of a connect. What it finds
// waits in the handle, in the order libuv would run the callbacks, and a
// marker for it goes to the binding at the next tick, which runs a task of
// the poll phase for it. The task takes the item: the state changes libuv
// makes right before a callback (a connect request ends, a read error makes
// the stream unwritable, a drained queue shuts the socket's write side)
// happen then, on the engine goroutine, so the callback sees the state
// libuv's would. Bytes the writers write leave the write queue size at the
// next tick, as libuv's writes leave it in its poll phase. Unread data
// waits in the kernel while the handle does not read, as it does for
// libuv.

const (
	nodeNetTCP  = 1
	nodeNetPipe = 2
)

// The flags of libuv's stream handles (uv-common.h) that this port keeps.
// uvHandleListening stands for a listening handle's active state
// (uv__handle_start in uv_listen).
const (
	uvHandleClosing = 1 << iota
	uvHandleReadable
	uvHandleWritable
	uvHandleReading
	uvHandleListening
	uvHandleBound
	uvHandleShut
	uvHandleReadEOF
	uvHandleTCPNoDelay
	uvHandleTCPKeepAlive
	uvHandleIPv6
)

// uv_tcp_flags.
const (
	uvTCPIPv6Only  = 1
	uvTCPReusePort = 2
)

// uvENOBUFS is uv__read's error for an empty buffer (uvEOF is
// stdio_read.go's).
const uvENOBUFS = -int64(syscall.ENOBUFS)

// nodeNetReadSize is the size uv__read asks its alloc callback for, and the
// size of Node's read slab (env.h's StreamReadSlab::kSlabSize).
const nodeNetReadSize = 64 * 1024

// nodeNetSlabCopyBelow: StreamReadSlab::Commit gives a read of less than
// three quarters of its 64 KiB reservation an ArrayBuffer of its own size;
// a longer one is a view at the start of a slab of its own.
const nodeNetSlabCopyBelow = nodeNetReadSize - nodeNetReadSize/4

// nodeNetReadAhead is how much a reader reads before the binding takes it.
// Past it the reader waits and the kernel's buffers fill, as they do while
// libuv's loop is busy.
const nodeNetReadAhead = 4 * nodeNetReadSize

type nodeNetWriteReq struct {
	id int
	// chunks is what is left to write.
	chunks [][]byte
}

func (w *nodeNetWriteReq) size() int64 {
	n := int64(0)
	for _, c := range w.chunks {
		n += int64(len(c))
	}
	return n
}

// nodeNetItem is a completion that waits for its callback: a connect
// ("connect"), a write ("write"), the poll for writability uv__io_feed
// queues ("io"), an accepted connection or an accept's error
// ("connection"), or, once the handle closes, the shutdown cancelled
// ("shutdown").
type nodeNetItem struct {
	kind   string
	req    int
	status int64
	// release is what a write leaves of the write queue size, which libuv
	// takes off when the write's callback runs.
	release int64
	client  *nodeNetHandle
}

// nodeNetRead is what one read(2) returned: n bytes, the end of the stream
// (UV_EOF) or an error.
type nodeNetRead struct {
	n    int64
	data []byte
}

type nodeNetHandle struct {
	id   int
	kind int
	ipc  bool
	mgr  *nodeNetManager

	mu sync.Mutex
	// fd is the descriptor uv_fileno reports, -1 while the handle has none
	// and once it closes. sysfd is the one the handle works on: fd, or a
	// duplicate of a standard descriptor, which libuv never closes. file
	// and rc wrap sysfd for the netpoller.
	fd    int
	sysfd int
	file  *os.File
	rc    syscall.RawConn

	flags          int
	refed          bool
	blocking       bool
	delayedError   int64
	connectReq     int
	shutdownReq    int
	writeQueue     []*nodeNetWriteReq
	writeQueueSize int64
	// written is what the writer wrote that has not yet left
	// writeQueueSize; progress is whether the manager lists the handle for
	// that.
	written  int64
	progress bool
	// pipeName is the name of a bound pipe, which closing unlinks.
	pipeName string

	items []nodeNetItem
	reads []nodeNetRead
	// readBytes is what reads holds; readTerminal is whether reads ends with
	// the end of the stream or the error its reader stopped at.
	readBytes    int
	readTerminal bool
	// acceptPending is whether an accepted connection, or an accept that
	// failed, waits for the binding: uv__server_io accepts one connection
	// per poll.
	acceptPending bool
	// closeItems is what uv__stream_destroy calls back once the handle has
	// closed, in its order.
	closeItems []nodeNetItem

	readLoop, writeLoop, acceptLoop bool
	// room wakes a reader or an acceptor that waits for the binding; done
	// closes when the handle closes.
	room chan struct{}
	done chan struct{}
}

func uvErrno(err error) int64 {
	if err == nil {
		return 0
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return -int64(errno)
	}
	return -int64(syscall.EIO)
}

func (h *nodeNetHandle) closingLocked() bool { return h.flags&uvHandleClosing != 0 }

func (h *nodeNetHandle) wakeRoom() {
	select {
	case h.room <- struct{}{}:
	default:
	}
}

// queueItemLocked appends a completion and its marker.
func (h *nodeNetHandle) queueItemLocked(it nodeNetItem) {
	h.items = append(h.items, it)
	h.mgr.mark(h.id, false)
}

// attachLocked gives the handle fd, as libuv sets io_watcher.fd, and the
// netpoller watches it (a duplicate of a standard descriptor).
func (h *nodeNetHandle) attachLocked(fd int) int64 {
	sysfd := fd
	if fd <= 2 {
		d, err := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 3)
		if err != nil {
			return uvErrno(err)
		}
		sysfd = d
	}
	f := os.NewFile(uintptr(sysfd), "socket")
	rc, err := f.SyscallConn()
	if err != nil {
		f.Close()
		return -int64(syscall.EBADF)
	}
	h.fd, h.sysfd, h.file, h.rc = fd, sysfd, f, rc
	return 0
}

// openLocked is uv__stream_open: the handle takes fd with flags, and the
// socket options it was given before it had one.
func (h *nodeNetHandle) openLocked(fd int, flags int) int64 {
	if h.fd != -1 && h.fd != fd {
		return -int64(syscall.EBUSY)
	}
	h.flags |= flags
	if h.kind == nodeNetTCP {
		if h.flags&uvHandleTCPNoDelay != 0 {
			if err := unix.SetsockoptInt(fd, unix.IPPROTO_TCP, unix.TCP_NODELAY, 1); err != nil {
				return uvErrno(err)
			}
		}
		// libuv's TODO: use the delay the user passed in.
		if h.flags&uvHandleTCPKeepAlive != 0 {
			if e := nodeNetKeepAlive(fd, true, 60, 1, 10); e != 0 {
				return e
			}
		}
	}
	if e := nodeNetStreamOpenOptions(fd); e != 0 {
		return e
	}
	if h.fd == -1 {
		return h.attachLocked(fd)
	}
	return 0
}

// newSocketLocked is tcp.c's new_socket for the flags this port passes.
func (h *nodeNetHandle) newSocketLocked(domain int, flags int) int64 {
	fd, err := nodeNetSocket(domain)
	if err != nil {
		return uvErrno(err)
	}
	if e := h.openLocked(fd, flags); e != 0 {
		if h.fd != fd {
			unix.Close(fd)
		}
		return e
	}
	return 0
}

// maybeNewSocketLocked is tcp.c's maybe_new_socket for the flags this port
// passes, which never include UV_HANDLE_BOUND.
func (h *nodeNetHandle) maybeNewSocketLocked(domain int, flags int) int64 {
	if h.fd == -1 {
		return h.newSocketLocked(domain, flags)
	}
	h.flags |= flags
	return 0
}

// nodeNetSockaddr is uv_ip4_addr and uv_ip6_addr.
func nodeNetSockaddr(address string, port int, family int) (unix.Sockaddr, int64) {
	if family == unix.AF_INET {
		ip, err := netip.ParseAddr(address)
		if err != nil || !ip.Is4() {
			return nil, -int64(syscall.EINVAL)
		}
		return &unix.SockaddrInet4{Port: int(uint16(port)), Addr: ip.As4()}, 0
	}
	sa := &unix.SockaddrInet6{Port: int(uint16(port))}
	if i := strings.IndexByte(address, '%'); i >= 0 {
		zone := address[i+1:]
		address = address[:i]
		if len(address) > 39 {
			address = address[:39]
		}
		// An unknown interface is ignored (if_nametoindex's 0).
		if iface, err := net.InterfaceByName(zone); err == nil {
			sa.ZoneId = uint32(iface.Index)
		}
	}
	ip, err := netip.ParseAddr(address)
	if err != nil || !ip.Is6() || ip.Zone() != "" {
		return nil, -int64(syscall.EINVAL)
	}
	sa.Addr = ip.As16()
	return sa, 0
}

// nodeNetLinkLocalScopeID is tcp.c's uv__ipv6_link_local_scope_id: the
// interface of the first link-local address.
func nodeNetLinkLocalScopeID() uint32 {
	ifaces, err := net.Interfaces()
	if err != nil {
		return 0
	}
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && len(ipn.IP) == net.IPv6len && ipn.IP.To4() == nil && ipn.IP[0] == 0xfe && ipn.IP[1]&0xc0 == 0x80 {
				return uint32(iface.Index)
			}
		}
	}
	return 0
}

// bindTCP is uv_tcp_bind.
func (h *nodeNetHandle) bindTCP(address string, port int, family int, flags int) int64 {
	sa, e := nodeNetSockaddr(address, port, family)
	if e != 0 {
		return e
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if flags&uvTCPIPv6Only != 0 && family != unix.AF_INET6 {
		return -int64(syscall.EINVAL)
	}
	// libuv would make a socket for a closing handle, which nothing would
	// close.
	if h.closingLocked() {
		return -int64(syscall.EINVAL)
	}
	if e := h.maybeNewSocketLocked(family, 0); e != 0 {
		return e
	}
	if err := unix.SetsockoptInt(h.sysfd, unix.SOL_SOCKET, unix.SO_REUSEADDR, 1); err != nil {
		return uvErrno(err)
	}
	if flags&uvTCPReusePort != 0 {
		if err := unix.SetsockoptInt(h.sysfd, unix.SOL_SOCKET, unix.SO_REUSEPORT, 1); err != nil {
			return uvErrno(err)
		}
	}
	if family == unix.AF_INET6 {
		on := 0
		if flags&uvTCPIPv6Only != 0 {
			on = 1
		}
		if err := unix.SetsockoptInt(h.sysfd, unix.IPPROTO_IPV6, unix.IPV6_V6ONLY, on); err != nil {
			return uvErrno(err)
		}
	}
	err := unix.Bind(h.sysfd, sa)
	if err != nil && err != unix.EADDRINUSE {
		// The BSDs fail with EAFNOSUPPORT for an address of another family.
		if err == unix.EAFNOSUPPORT {
			return -int64(syscall.EINVAL)
		}
		return uvErrno(err)
	}
	// EADDRINUSE is reported by listen, connect and getsockname.
	h.delayedError = 0
	if err != nil {
		h.delayedError = -int64(unix.EADDRINUSE)
	}
	h.flags |= uvHandleBound
	if family == unix.AF_INET6 {
		h.flags |= uvHandleIPv6
	}
	return 0
}

// connectTCP is uv_tcp_connect.
func (h *nodeNetHandle) connectTCP(req int, address string, port int, family int) int64 {
	sa, e := nodeNetSockaddr(address, port, family)
	if e != 0 {
		return e
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.connectReq != 0 {
		return -int64(syscall.EALREADY)
	}
	if h.closingLocked() {
		return -int64(syscall.EINVAL)
	}
	if h.delayedError == 0 {
		if e := h.maybeNewSocketLocked(family, uvHandleReadable|uvHandleWritable); e != 0 {
			return e
		}
		if a6, ok := sa.(*unix.SockaddrInet6); ok && a6.Addr[0] == 0xfe && a6.Addr[1]&0xc0 == 0x80 && a6.ZoneId == 0 {
			a6.ZoneId = nodeNetLinkLocalScopeID()
		}
		var err error
		for {
			err = unix.Connect(h.sysfd, sa)
			if err != unix.EINTR {
				break
			}
		}
		switch err {
		case nil, unix.EINPROGRESS:
		case unix.ECONNREFUSED:
			// Reported at the next poll, as on every system.
			h.delayedError = -int64(unix.ECONNREFUSED)
		default:
			return uvErrno(err)
		}
	}
	h.startConnectLocked(req)
	return 0
}

// startConnectLocked makes req the handle's connect request. One that
// failed already completes at the next poll (uv__io_feed); otherwise a
// goroutine waits for the socket to be writable.
func (h *nodeNetHandle) startConnectLocked(req int) {
	h.connectReq = req
	if h.delayedError != 0 {
		h.queueItemLocked(nodeNetItem{kind: "io"})
		return
	}
	h.mgr.wg.Add(1)
	go h.connectWait(h.rc, req)
}

// nodeNetConnectStatus is what uv__stream_connect learns of a connect in
// progress when its POLLOUT watcher fires: whether the connect still runs
// (the socket is not writable yet), and then the socket's error. The error
// is read only once the socket is writable: reading it clears it, and a
// connect still in progress has none.
func nodeNetConnectStatus(fd int) (int64, bool) {
	if !nodeNetPollReady(fd, unix.POLLOUT) {
		return 0, true
	}
	v, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ERROR)
	if err != nil {
		return uvErrno(err), false
	}
	switch e := syscall.Errno(v); e {
	case 0:
		return 0, false
	case unix.EINPROGRESS, unix.EALREADY:
		return 0, true
	default:
		return -int64(e), false
	}
}

// connectWait waits for a connect in progress, as libuv's POLLOUT watcher
// does, and queues its completion.
func (h *nodeNetHandle) connectWait(rc syscall.RawConn, req int) {
	defer h.mgr.wg.Done()
	var status int64
	err := rc.Write(func(fd uintptr) bool {
		var pending bool
		status, pending = nodeNetConnectStatus(int(fd))
		return !pending
	})
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closingLocked() || h.connectReq != req {
		return
	}
	if err != nil {
		status = uvErrno(err)
	}
	h.queueItemLocked(nodeNetItem{kind: "connect", req: req, status: status})
}

// finishConnectLocked is uv__stream_connect once the connect ended: the
// request ends and, when it succeeded, the writes queued behind it start.
// It returns the request and what ConnectionWrap::AfterConnect passes.
func (h *nodeNetHandle) finishConnectLocked(status int64) []any {
	req := h.connectReq
	h.connectReq = 0
	readable, writable := false, false
	if status == 0 {
		readable = h.flags&uvHandleReadable != 0
		writable = h.flags&uvHandleWritable != 0
		if len(h.writeQueue) != 0 {
			h.startWriterLocked()
		}
	}
	return []any{"connect", float64(req), float64(status), readable, writable}
}

// streamIOLocked is uv__stream_io for the POLLOUT a feed delivers: a
// connect ends if it has, the writes go on, and once the write queue is
// empty a pending shutdown shuts the socket's write side (uv__drain).
func (h *nodeNetHandle) streamIOLocked() []any {
	if h.connectReq != 0 {
		// uv__stream_connect: an error the connect had at once is fed
		// here (uv__tcp_connect, uv_pipe_connect2). Any other connect ends
		// when its POLLOUT watcher, connectWait, sees it end: it alone
		// reads the socket's error.
		if h.delayedError == 0 {
			return nil
		}
		status := h.delayedError
		h.delayedError = 0
		return h.finishConnectLocked(status)
	}
	if len(h.writeQueue) != 0 {
		h.startWriterLocked()
		return nil
	}
	if h.shutdownReq == 0 {
		return nil
	}
	req := h.shutdownReq
	h.shutdownReq = 0
	status := uvErrno(unix.Shutdown(h.sysfd, unix.SHUT_WR))
	if status == 0 {
		h.flags |= uvHandleShut
	}
	return []any{"shutdown", float64(req), float64(status)}
}

// listen is uv_listen.
func (h *nodeNetHandle) listen(backlog int) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closingLocked() {
		return -int64(syscall.EINVAL)
	}
	if h.kind == nodeNetTCP {
		if h.delayedError != 0 {
			return h.delayedError
		}
		if e := h.maybeNewSocketLocked(unix.AF_INET, 0); e != 0 {
			return e
		}
	} else if h.fd == -1 || h.ipc {
		return -int64(syscall.EINVAL)
	}
	if err := unix.Listen(h.sysfd, backlog); err != nil {
		return uvErrno(err)
	}
	if h.kind == nodeNetTCP {
		h.flags |= uvHandleBound
	}
	h.flags |= uvHandleListening
	if !h.acceptLoop {
		h.acceptLoop = true
		h.mgr.wg.Add(1)
		go h.acceptLoopRun(h.rc)
	}
	return 0
}

// acceptLoopRun accepts connections while the handle listens, one per poll
// as uv__server_io does: the next waits until the binding has taken the
// last. With the process out of descriptors, the pending connections are
// shed (uv__emfile_trick); another error is tried again at the next poll.
func (h *nodeNetHandle) acceptLoopRun(rc syscall.RawConn) {
	defer h.mgr.wg.Done()
	for {
		h.mu.Lock()
		for !h.closingLocked() && h.acceptPending {
			h.mu.Unlock()
			select {
			case <-h.room:
			case <-h.done:
			}
			h.mu.Lock()
		}
		if h.closingLocked() {
			h.acceptLoop = false
			h.mu.Unlock()
			return
		}
		blocking := h.blocking
		h.mu.Unlock()

		nfd := -1
		var aerr error
		err := rc.Read(func(fd uintptr) bool {
			if blocking && !nodeNetPollReady(int(fd), unix.POLLIN) {
				return false
			}
			nfd, aerr = nodeNetAccept(int(fd))
			if aerr == unix.EMFILE || aerr == unix.ENFILE {
				aerr = h.mgr.emfileTrick(int(fd))
			}
			return aerr != unix.EAGAIN
		})
		if err != nil {
			aerr = err
		}

		h.mu.Lock()
		if h.closingLocked() {
			h.acceptLoop = false
			h.mu.Unlock()
			if nfd >= 0 {
				unix.Close(nfd)
			}
			return
		}
		if aerr == unix.ECONNABORTED {
			// uv__server_io ignores it.
			h.mu.Unlock()
			continue
		}
		if aerr != nil {
			// uv__server_io calls the connection callback with the error,
			// then accepts again.
			h.acceptPending = true
			h.queueItemLocked(nodeNetItem{kind: "connection", status: uvErrno(aerr)})
			h.mu.Unlock()
			continue
		}
		client := h.mgr.newHandle(h.kind, false)
		client.mu.Lock()
		e := client.openLocked(nfd, uvHandleReadable|uvHandleWritable)
		client.flags |= uvHandleBound
		client.mu.Unlock()
		if e != 0 {
			// uv_accept closes the connection, and ConnectionWrap's
			// OnConnection calls nothing back; uv__server_io's watcher
			// stays on.
			if client.fd != nfd {
				unix.Close(nfd)
			}
			client.close(false)
			h.mgr.deleteHandle(client.id)
			h.mu.Unlock()
			continue
		}
		h.acceptPending = true
		h.queueItemLocked(nodeNetItem{kind: "connection", client: client})
		h.mu.Unlock()
	}
}

// readStart is uv_read_start: the reads a reader holds go to the binding,
// and a reader reads, unless the last one stopped at the end of the stream
// or at an error the binding has not taken.
func (h *nodeNetHandle) readStart() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closingLocked() {
		return -int64(syscall.EINVAL)
	}
	if h.flags&uvHandleReading != 0 {
		return -int64(syscall.EALREADY)
	}
	if h.flags&uvHandleReadable == 0 {
		return -int64(syscall.ENOTCONN)
	}
	h.flags |= uvHandleReading
	h.flags &^= uvHandleReadEOF
	for range h.reads {
		h.mgr.mark(h.id, true)
	}
	if h.file != nil {
		h.file.SetReadDeadline(time.Time{})
	}
	if !h.readLoop && !h.readTerminal {
		h.readLoop = true
		h.mgr.wg.Add(1)
		go h.readLoopRun(h.rc)
	}
	return 0
}

// readStop is uv_read_stop. The deadline ends a reader's wait.
func (h *nodeNetHandle) readStop() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.flags&uvHandleReading == 0 {
		return 0
	}
	h.flags &^= uvHandleReading
	if h.file != nil {
		h.file.SetReadDeadline(time.Now())
	}
	h.wakeRoom()
	return 0
}

// readLoopRun reads while the handle reads, as uv__read does when the
// socket is readable, up to nodeNetReadAhead ahead of the binding. It stops
// at the end of the stream and at an error.
func (h *nodeNetHandle) readLoopRun(rc syscall.RawConn) {
	defer h.mgr.wg.Done()
	buf := make([]byte, nodeNetReadSize)
	for {
		h.mu.Lock()
		for !h.closingLocked() && h.flags&uvHandleReading != 0 && h.readBytes >= nodeNetReadAhead {
			h.mu.Unlock()
			select {
			case <-h.room:
			case <-h.done:
			}
			h.mu.Lock()
		}
		if h.closingLocked() || h.flags&uvHandleReading == 0 {
			h.readLoop = false
			h.mu.Unlock()
			return
		}
		blocking := h.blocking
		h.mu.Unlock()

		n := 0
		var rerr error
		err := rc.Read(func(fd uintptr) bool {
			if blocking && !nodeNetPollReady(int(fd), unix.POLLIN) {
				return false
			}
			for {
				n, rerr = unix.Read(int(fd), buf)
				if rerr != unix.EINTR {
					break
				}
			}
			return rerr != unix.EAGAIN
		})
		if err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) {
				continue
			}
			rerr = err
		}

		h.mu.Lock()
		if h.closingLocked() {
			h.readLoop = false
			h.mu.Unlock()
			return
		}
		terminal := true
		var rd nodeNetRead
		switch {
		case rerr == nil && n > 0:
			terminal = false
			if n >= nodeNetSlabCopyBelow {
				clear(buf[n:])
				rd = nodeNetRead{n: int64(n), data: buf}
				buf = make([]byte, nodeNetReadSize)
			} else {
				rd = nodeNetRead{n: int64(n), data: append([]byte(nil), buf[:n]...)}
			}
			h.readBytes += n
		case rerr == nil:
			rd = nodeNetRead{n: uvEOF}
		default:
			rd = nodeNetRead{n: uvErrno(rerr)}
		}
		h.reads = append(h.reads, rd)
		if h.flags&uvHandleReading != 0 {
			h.mgr.mark(h.id, true)
		}
		if terminal {
			h.readTerminal = true
			h.readLoop = false
			h.mu.Unlock()
			return
		}
		h.mu.Unlock()
	}
}

// takeRead hands the binding the next read while the handle reads, as
// uv__read's callback gets it: limit is the length of the user's buffer
// (CustomBufferJSListener), whose reads are no longer than it, or -1 for
// Node's slab. The end of the stream stops the reading first
// (uv__stream_eof); an error makes the stream neither readable nor
// writable.
func (h *nodeNetHandle) takeRead(limit int) []any {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closingLocked() || h.flags&uvHandleReading == 0 || len(h.reads) == 0 {
		return nil
	}
	if limit == 0 {
		// uv__read: the user's buffer is empty.
		h.mgr.mark(h.id, true)
		return []any{float64(uvENOBUFS)}
	}
	rd := h.reads[0]
	if rd.n > 0 && limit > 0 && rd.n > int64(limit) {
		h.reads[0] = nodeNetRead{n: rd.n - int64(limit), data: rd.data[limit:rd.n]}
		rd = nodeNetRead{n: int64(limit), data: rd.data[:limit]}
		h.mgr.mark(h.id, true)
	} else {
		h.reads[0] = nodeNetRead{}
		h.reads = h.reads[1:]
	}
	if rd.n > 0 {
		h.readBytes -= int(rd.n)
		h.wakeRoom()
		data := rd.data
		if limit >= 0 || rd.n < nodeNetSlabCopyBelow {
			data = data[:rd.n]
		}
		return []any{float64(rd.n), data}
	}
	h.readTerminal = false
	if rd.n == uvEOF {
		h.flags |= uvHandleReadEOF
		h.flags &^= uvHandleReading
	} else {
		h.flags &^= uvHandleReadable | uvHandleWritable
	}
	return []any{float64(rd.n)}
}

// afterReadError is the end of uv__read's error: the reading stops once
// the callback has run, unless the callback stopped it.
func (h *nodeNetHandle) afterReadError() {
	h.mu.Lock()
	h.flags &^= uvHandleReading
	h.mu.Unlock()
}

// nodeNetWritev is uv__try_write without a handle to send: at most IOV_MAX
// buffers, ENOBUFS is EAGAIN, and on macOS EPROTOTYPE is ECONNRESET.
func nodeNetWritev(fd int, chunks [][]byte) (int, error) {
	if len(chunks) > 1024 {
		chunks = chunks[:1024]
	}
	var n int
	var err error
	if len(chunks) == 1 {
		n, err = unix.Write(fd, chunks[0])
	} else {
		n, err = unix.Writev(fd, chunks)
	}
	if err == unix.ENOBUFS {
		err = unix.EAGAIN
	}
	if err == unix.EPROTOTYPE && nodeNetEPROTOTYPEIsReset {
		err = unix.ECONNRESET
	}
	return n, err
}

// nodeNetAdvance drops n written bytes off chunks, and the empty chunks
// that are left at its start.
func nodeNetAdvance(chunks [][]byte, n int) [][]byte {
	for len(chunks) > 0 && n >= len(chunks[0]) {
		n -= len(chunks[0])
		chunks = chunks[1:]
	}
	if n > 0 {
		chunks[0] = chunks[0][n:]
	}
	return chunks
}

// checkBeforeWriteLocked is uv__check_before_write.
func (h *nodeNetHandle) checkBeforeWriteLocked(nbufs int) int64 {
	if nbufs < 1 || nbufs > 1024*1024 {
		return -int64(syscall.EINVAL)
	}
	if h.fd < 0 {
		return -int64(syscall.EBADF)
	}
	if h.flags&uvHandleWritable == 0 {
		return -int64(syscall.EPIPE)
	}
	return 0
}

// write is LibuvStreamWrap's part of StreamBase::Write: DoTryWrite
// (uv_try_write, whose EAGAIN is no error) unless skipTry, then DoWrite
// (uv_write2) for what is left. count is the number of buffers the write
// has, which chunks may carry joined. It reports whether a write request
// was made, whether uv_write2 ran, and the error.
func (h *nodeNetHandle) write(req int, chunks [][]byte, count int, skipTry bool) (bool, bool, int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !skipTry {
		done, e := h.tryWriteLocked(&chunks, &count)
		if e != 0 || done {
			return false, false, e
		}
	}
	if e := h.checkBeforeWriteLocked(count); e != 0 {
		return false, true, e
	}
	emptyQueue := h.writeQueueSize == 0
	w := &nodeNetWriteReq{id: req, chunks: chunks}
	h.writeQueue = append(h.writeQueue, w)
	h.writeQueueSize += w.size()
	switch {
	case h.connectReq != 0:
	case emptyQueue && !h.writeLoop:
		h.writeOnceLocked()
	default:
		h.startWriterLocked()
	}
	return true, true, 0
}

// tryWrite is LibuvStreamWrap::DoTryWrite for WriteString's first attempt:
// how many bytes it wrote, whether that was all of them, and the error.
func (h *nodeNetHandle) tryWrite(chunk []byte) (int, bool, int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	chunks := [][]byte{chunk}
	count := 1
	done, e := h.tryWriteLocked(&chunks, &count)
	if e != 0 {
		return 0, false, e
	}
	left := 0
	for _, c := range chunks {
		left += len(c)
	}
	return len(chunk) - left, done, 0
}

// tryWriteLocked is DoTryWrite: uv_try_write, then the written buffers
// sliced off, which leaves count at the number of buffers left. A stream
// that is connecting or has writes queued, and EAGAIN, write nothing, which
// is no error. It reports whether no buffer is left.
func (h *nodeNetHandle) tryWriteLocked(chunks *[][]byte, count *int) (bool, int64) {
	if h.connectReq != 0 || h.writeQueueSize != 0 {
		return *count == 0, 0
	}
	if e := h.checkBeforeWriteLocked(*count); e != 0 {
		return false, e
	}
	n, err := nodeNetWritev(h.sysfd, *chunks)
	if err == unix.EAGAIN {
		return false, 0
	}
	if err != nil {
		return false, uvErrno(err)
	}
	*chunks = nodeNetAdvance(*chunks, n)
	if len(*chunks) == 0 {
		*count = 0
		return true, 0
	}
	if n > 0 {
		// The buffers left: what the joined chunks carry of them is no
		// matter, as no check can refuse it.
		*count = len(*chunks)
	}
	return false, 0
}

// writeOnceLocked is uv__write run from uv_write2: the head of the write
// queue is written as far as the socket takes it now. A request written
// whole or failed completes at the next poll; one the socket did not take
// whole waits for writability.
func (h *nodeNetHandle) writeOnceLocked() {
	w := h.writeQueue[0]
	n, err := nodeNetWritev(h.sysfd, w.chunks)
	switch {
	case err == nil:
		w.chunks = nodeNetAdvance(w.chunks, n)
		h.writeQueueSize -= int64(n)
		if len(w.chunks) == 0 {
			h.writeQueue = h.writeQueue[1:]
			h.queueItemLocked(nodeNetItem{kind: "write", req: w.id})
			return
		}
	case err != unix.EAGAIN:
		h.writeQueue = h.writeQueue[1:]
		h.queueItemLocked(nodeNetItem{kind: "write", req: w.id, status: uvErrno(err), release: w.size()})
		return
	}
	h.startWriterLocked()
}

func (h *nodeNetHandle) startWriterLocked() {
	if h.writeLoop {
		return
	}
	h.writeLoop = true
	h.mgr.wg.Add(1)
	go h.writeLoopRun(h.rc)
}

// wroteLocked records n bytes the writer wrote, which leave the write
// queue size at the next tick.
func (h *nodeNetHandle) wroteLocked(n int) {
	if n <= 0 {
		return
	}
	h.written += int64(n)
	if !h.progress {
		h.progress = true
		h.mgr.noteProgress(h)
	}
}

// writeLoopRun writes the write queue as uv__write does when the socket is
// writable. A write that fails completes with its error and the writing
// stops until the next poll, as libuv stops watching for writability. Once
// the queue is empty, a pending shutdown drains at the next poll.
func (h *nodeNetHandle) writeLoopRun(rc syscall.RawConn) {
	defer h.mgr.wg.Done()
	for {
		h.mu.Lock()
		if h.closingLocked() || len(h.writeQueue) == 0 {
			h.writeLoop = false
			if !h.closingLocked() && h.shutdownReq != 0 {
				h.queueItemLocked(nodeNetItem{kind: "io"})
			}
			h.mu.Unlock()
			return
		}
		w := h.writeQueue[0]
		chunks := append([][]byte(nil), w.chunks...)
		blocking := h.blocking
		h.mu.Unlock()

		n := 0
		var werr error
		err := rc.Write(func(fd uintptr) bool {
			if blocking && !nodeNetPollReady(int(fd), unix.POLLOUT) {
				return false
			}
			n, werr = nodeNetWritev(int(fd), chunks)
			return werr != unix.EAGAIN
		})
		if err != nil {
			werr = err
		}

		h.mu.Lock()
		if h.closingLocked() {
			h.writeLoop = false
			h.mu.Unlock()
			return
		}
		if werr != nil {
			// uv__write: the request fails and the writing stops; the feed
			// of uv__write_req_finish writes the rest of the queue, or
			// drains it, at the next poll.
			h.writeQueue = h.writeQueue[1:]
			h.queueItemLocked(nodeNetItem{kind: "write", req: w.id, status: uvErrno(werr), release: w.size()})
			h.queueItemLocked(nodeNetItem{kind: "io"})
			h.writeLoop = false
			h.mu.Unlock()
			return
		}
		w.chunks = nodeNetAdvance(w.chunks, n)
		h.wroteLocked(n)
		if len(w.chunks) == 0 {
			h.writeQueue = h.writeQueue[1:]
			h.queueItemLocked(nodeNetItem{kind: "write", req: w.id})
		}
		h.mu.Unlock()
	}
}

// shutdown is uv_shutdown: shutdown(2) runs once the write queue has
// drained (uv__drain).
func (h *nodeNetHandle) shutdown(req int) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.flags&uvHandleWritable == 0 || h.flags&uvHandleShut != 0 || h.shutdownReq != 0 || h.closingLocked() {
		return -int64(syscall.ENOTCONN)
	}
	h.shutdownReq = req
	h.flags &^= uvHandleWritable
	if len(h.writeQueue) == 0 {
		h.queueItemLocked(nodeNetItem{kind: "io"})
	}
	return 0
}

// take hands the binding the handle's next completion, with the state
// changes libuv makes before its callback.
func (h *nodeNetHandle) take() []any {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closingLocked() || len(h.items) == 0 {
		return nil
	}
	it := h.items[0]
	h.items[0] = nodeNetItem{}
	h.items = h.items[1:]
	switch it.kind {
	case "connect":
		if h.connectReq != it.req {
			return nil
		}
		status := it.status
		if h.delayedError != 0 {
			status = h.delayedError
			h.delayedError = 0
		}
		return h.finishConnectLocked(status)
	case "io":
		return h.streamIOLocked()
	case "write":
		h.writeQueueSize -= it.release
		return []any{"write", float64(it.req), float64(it.status)}
	case "connection":
		h.acceptPending = false
		h.wakeRoom()
		if it.client == nil {
			return []any{"connection", float64(0), float64(it.status)}
		}
		return []any{"connection", float64(it.client.id), float64(0)}
	}
	return nil
}

// afterConnect is the end of uv__stream_connect: once the callback of a
// connect that failed has run, the writes queued behind it are cancelled,
// unless the callback closed the handle. Their callbacks come next, before
// the handle's other completions: it returns how many there are.
func (h *nodeNetHandle) afterConnect(status int64) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	if status >= 0 || h.closingLocked() || len(h.writeQueue) == 0 {
		return 0
	}
	cancelled := make([]nodeNetItem, 0, len(h.writeQueue)+len(h.items))
	for _, w := range h.writeQueue {
		cancelled = append(cancelled, nodeNetItem{kind: "write", req: w.id, status: -int64(syscall.ECANCELED), release: w.size()})
	}
	h.writeQueue = nil
	h.items = append(cancelled, h.items...)
	return len(cancelled)
}

// close is uv_close for a stream (uv__stream_close and, for a pipe,
// uv__pipe_close): the handle stops reading, accepting and writing, and its
// descriptor closes, a bound pipe's name unlinked first. What
// uv__stream_destroy calls back in the close phase waits in closeItems, in
// its order: the connect cancelled, the writes that completed and those
// cancelled, and the shutdown cancelled. It returns how many there are.
func (h *nodeNetHandle) close(reset bool) (int, int64) {
	h.mu.Lock()
	if h.closingLocked() {
		h.mu.Unlock()
		return 0, 0
	}
	if reset {
		// uv_tcp_close_reset.
		if h.shutdownReq != 0 {
			h.mu.Unlock()
			return 0, -int64(syscall.EINVAL)
		}
		if h.fd == -1 {
			h.mu.Unlock()
			return 0, -int64(syscall.EBADF)
		}
		if err := unix.SetsockoptLinger(h.sysfd, unix.SOL_SOCKET, unix.SO_LINGER, &unix.Linger{Onoff: 1, Linger: 0}); err != nil && err != unix.EINVAL {
			h.mu.Unlock()
			return 0, uvErrno(err)
		}
	}
	h.flags |= uvHandleClosing
	h.flags &^= uvHandleReading | uvHandleReadable | uvHandleWritable | uvHandleListening
	var out []nodeNetItem
	var clients []*nodeNetHandle
	if h.connectReq != 0 {
		out = append(out, nodeNetItem{kind: "connect", req: h.connectReq, status: -int64(syscall.ECANCELED)})
		h.connectReq = 0
	}
	for _, it := range h.items {
		switch it.kind {
		case "write":
			out = append(out, it)
		case "connection":
			if it.client != nil {
				clients = append(clients, it.client)
			}
		}
	}
	for _, w := range h.writeQueue {
		out = append(out, nodeNetItem{kind: "write", req: w.id, status: -int64(syscall.ECANCELED), release: w.size()})
	}
	if h.shutdownReq != 0 {
		out = append(out, nodeNetItem{kind: "shutdown", req: h.shutdownReq, status: -int64(syscall.ECANCELED)})
		h.shutdownReq = 0
	}
	h.closeItems = out
	h.items, h.reads, h.writeQueue = nil, nil, nil
	h.readBytes = 0
	file, pipeName := h.file, h.pipeName
	h.file, h.rc, h.pipeName = nil, nil, ""
	h.fd, h.sysfd = -1, -1
	close(h.done)
	h.mu.Unlock()

	if pipeName != "" {
		unix.Unlink(pipeName)
	}
	if file != nil {
		file.Close()
	}
	for _, c := range clients {
		c.close(false)
		h.mgr.deleteHandle(c.id)
	}
	return len(out), 0
}

// takeClose hands the binding the next callback of a closed handle, as
// uv__write_callbacks takes each write's size off the write queue size
// before its callback.
func (h *nodeNetHandle) takeClose() []any {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.closeItems) == 0 {
		return nil
	}
	it := h.closeItems[0]
	h.closeItems = h.closeItems[1:]
	if it.kind == "write" {
		h.writeQueueSize -= it.release
		// Bytes written before the close are no longer queued either.
		if len(h.closeItems) == 0 {
			h.writeQueueSize -= h.written
			h.written = 0
		}
	}
	return []any{it.kind, float64(it.req), float64(it.status)}
}

// nodeNetPipeSockaddr is the sockaddr_un pipe.c's uv_pipe_bind2 and
// uv_pipe_connect2 pass for name, and its length: the whole structure for a
// path, which may fill sun_path with no terminating NUL, and the name's own
// length for a Linux abstract name, which begins with a NUL.
func nodeNetPipeSockaddr(name string) (*unix.RawSockaddrUnix, uintptr) {
	var sa unix.RawSockaddrUnix
	sa.Family = unix.AF_UNIX
	for i := 0; i < len(name); i++ {
		sa.Path[i] = int8(name[i])
	}
	if name == "" || name[0] == 0 {
		return &sa, unsafe.Offsetof(sa.Path) + uintptr(len(name))
	}
	return &sa, unsafe.Sizeof(sa)
}

// nodeNetPipeNameError is pipe.c's checks of a name with
// UV_PIPE_NO_TRUNCATE: it fits sun_path, and holds a NUL only at the start
// of a Linux abstract name. An empty name binds to an abstract name of the
// kernel's choice on Linux, and fails elsewhere and in a connect.
func nodeNetPipeNameError(name string, bind bool) int64 {
	if name == "" && (!bind || !nodeNetAbstractSockets) {
		return -int64(syscall.EINVAL)
	}
	rest := name
	if nodeNetAbstractSockets && rest != "" {
		rest = rest[1:]
	}
	if strings.IndexByte(rest, 0) >= 0 {
		return -int64(syscall.EINVAL)
	}
	if len(name) > len(unix.RawSockaddrUnix{}.Path) {
		return -int64(syscall.EINVAL)
	}
	return 0
}

// bindPipe is uv_pipe_bind2 with UV_PIPE_NO_TRUNCATE.
func (h *nodeNetHandle) bindPipe(name string) int64 {
	if e := nodeNetPipeNameError(name, true); e != 0 {
		return e
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fd >= 0 || h.closingLocked() {
		return -int64(syscall.EINVAL)
	}
	fd, err := nodeNetSocket(unix.AF_UNIX)
	if err != nil {
		return uvErrno(err)
	}
	sa, size := nodeNetPipeSockaddr(name)
	if _, _, errno := unix.Syscall(unix.SYS_BIND, uintptr(fd), uintptr(unsafe.Pointer(sa)), size); errno != 0 {
		unix.Close(fd)
		// ENOENT becomes EACCES, as on Windows.
		if errno == unix.ENOENT {
			return -int64(syscall.EACCES)
		}
		return -int64(errno)
	}
	if e := h.attachLocked(fd); e != 0 {
		unix.Close(fd)
		return e
	}
	h.flags |= uvHandleBound
	if name != "" && name[0] != 0 {
		h.pipeName = name
	}
	return 0
}

// connectPipe is uv_pipe_connect2 with UV_PIPE_NO_TRUNCATE: a connect that
// fails completes at the next poll.
func (h *nodeNetHandle) connectPipe(req int, name string) int64 {
	if e := nodeNetPipeNameError(name, false); e != 0 {
		return e
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closingLocked() {
		return -int64(syscall.EINVAL)
	}
	var status int64
	newSock := h.fd == -1
	if newSock {
		fd, err := nodeNetSocket(unix.AF_UNIX)
		if err != nil {
			status = uvErrno(err)
		} else if e := h.attachLocked(fd); e != 0 {
			unix.Close(fd)
			status = e
		}
	}
	if status == 0 {
		sa, size := nodeNetPipeSockaddr(name)
		var errno syscall.Errno
		for {
			_, _, errno = unix.Syscall(unix.SYS_CONNECT, uintptr(h.sysfd), uintptr(unsafe.Pointer(sa)), size)
			if errno != unix.EINTR {
				break
			}
		}
		if errno != 0 && errno != unix.EINPROGRESS {
			status = -int64(errno)
		} else if newSock {
			status = h.openLocked(h.fd, uvHandleReadable|uvHandleWritable)
		}
	}
	h.delayedError = status
	h.startConnectLocked(req)
	return 0
}

// openFD is uv_tcp_open and uv_pipe_open.
func (h *nodeNetHandle) openFD(fd int) int64 {
	if h.mgr.fdExists(fd) {
		return -int64(syscall.EEXIST)
	}
	flags := uvHandleReadable | uvHandleWritable
	if h.kind == nodeNetPipe {
		mode, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
		if err != nil {
			return uvErrno(err)
		}
		flags = 0
		if mode&unix.O_ACCMODE != unix.O_WRONLY {
			flags |= uvHandleReadable
		}
		if mode&unix.O_ACCMODE != unix.O_RDONLY {
			flags |= uvHandleWritable
		}
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		return uvErrno(err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closingLocked() {
		return -int64(syscall.EINVAL)
	}
	return h.openLocked(fd, flags)
}

// sockname is uv_tcp_getsockname and uv_tcp_getpeername.
func (h *nodeNetHandle) sockname(peer bool) (unix.Sockaddr, int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.delayedError != 0 {
		return nil, h.delayedError
	}
	if h.fd == -1 || h.closingLocked() {
		return nil, -int64(syscall.EBADF)
	}
	var sa unix.Sockaddr
	var err error
	if peer {
		sa, err = unix.Getpeername(h.sysfd)
	} else {
		sa, err = unix.Getsockname(h.sysfd)
	}
	if err != nil {
		return nil, uvErrno(err)
	}
	return sa, 0
}

// nodeNetAddress is Node's AddressToJS: address, family and port, the
// address as uv_inet_ntop writes it, with the interface of a link-local
// IPv6 address (uv_if_indextoiid), whose failure it returns; an address of
// another family is the empty string, alone.
func nodeNetAddress(sa unix.Sockaddr) ([]any, int64) {
	switch a := sa.(type) {
	case *unix.SockaddrInet4:
		return []any{netip.AddrFrom4(a.Addr).String(), "IPv4", float64(a.Port)}, 0
	case *unix.SockaddrInet6:
		address := uvInetNtop6(a.Addr)
		if a.Addr[0] == 0xfe && a.Addr[1]&0xc0 == 0x80 && a.ZoneId > 0 {
			iface, err := net.InterfaceByIndex(int(a.ZoneId))
			if err != nil {
				return nil, -int64(syscall.ENXIO)
			}
			address += "%" + iface.Name
		}
		return []any{address, "IPv6", float64(a.Port)}, 0
	}
	return []any{""}, 0
}

// uvInetNtop6 is libuv's inet_ntop6 (src/inet.c): the longest run of zero
// words, the first of equal ones, becomes "::", and IPv4-compatible and
// IPv4-mapped addresses end in dotted decimal.
func uvInetNtop6(src [16]byte) string {
	var words [8]int
	for i := 0; i < 16; i++ {
		words[i/2] |= int(src[i]) << ((1 - i%2) * 8)
	}
	bestBase, bestLen, curBase, curLen := -1, 0, -1, 0
	for i := 0; i < 8; i++ {
		if words[i] == 0 {
			if curBase == -1 {
				curBase, curLen = i, 1
			} else {
				curLen++
			}
		} else if curBase != -1 {
			if bestBase == -1 || curLen > bestLen {
				bestBase, bestLen = curBase, curLen
			}
			curBase = -1
		}
	}
	if curBase != -1 && (bestBase == -1 || curLen > bestLen) {
		bestBase, bestLen = curBase, curLen
	}
	if bestBase != -1 && bestLen < 2 {
		bestBase = -1
	}
	var b strings.Builder
	for i := 0; i < 8; i++ {
		if bestBase != -1 && i >= bestBase && i < bestBase+bestLen {
			if i == bestBase {
				b.WriteByte(':')
			}
			continue
		}
		if i != 0 {
			b.WriteByte(':')
		}
		if i == 6 && bestBase == 0 && (bestLen == 6 || (bestLen == 7 && words[7] != 0x0001) || (bestLen == 5 && words[5] == 0xffff)) {
			b.WriteString(netip.AddrFrom4([4]byte{src[12], src[13], src[14], src[15]}).String())
			return b.String()
		}
		b.WriteString(strconv.FormatInt(int64(words[i]), 16))
	}
	if bestBase != -1 && bestBase+bestLen == 8 {
		b.WriteByte(':')
	}
	return b.String()
}

// nodeNetKeepAlive is tcp.c's uv__tcp_keepalive.
func nodeNetKeepAlive(fd int, on bool, idle, intvl, cnt int) int64 {
	v := 0
	if on {
		v = 1
	}
	if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_KEEPALIVE, v); err != nil {
		return uvErrno(err)
	}
	if !on {
		return 0
	}
	if idle < 1 || intvl < 1 || cnt < 1 {
		return -int64(syscall.EINVAL)
	}
	if err := unix.SetsockoptInt(fd, unix.IPPROTO_TCP, nodeNetTCPKeepIdle, idle); err != nil {
		return uvErrno(err)
	}
	if err := unix.SetsockoptInt(fd, unix.IPPROTO_TCP, unix.TCP_KEEPINTVL, intvl); err != nil {
		return uvErrno(err)
	}
	if err := unix.SetsockoptInt(fd, unix.IPPROTO_TCP, unix.TCP_KEEPCNT, cnt); err != nil {
		return uvErrno(err)
	}
	return 0
}

// setNoDelay is uv_tcp_nodelay.
func (h *nodeNetHandle) setNoDelay(on bool) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fd != -1 {
		v := 0
		if on {
			v = 1
		}
		if err := unix.SetsockoptInt(h.sysfd, unix.IPPROTO_TCP, unix.TCP_NODELAY, v); err != nil {
			return uvErrno(err)
		}
	}
	if on {
		h.flags |= uvHandleTCPNoDelay
	} else {
		h.flags &^= uvHandleTCPNoDelay
	}
	return 0
}

// setKeepAlive is uv_tcp_keepalive_ex.
func (h *nodeNetHandle) setKeepAlive(on bool, idle, intvl, cnt int) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fd != -1 {
		if e := nodeNetKeepAlive(h.sysfd, on, idle, intvl, cnt); e != 0 {
			return e
		}
	}
	if on {
		h.flags |= uvHandleTCPKeepAlive
	} else {
		h.flags &^= uvHandleTCPKeepAlive
	}
	return 0
}

// typeOfService is TCPWrap's SetTypeOfService and GetTypeOfService: IP_TOS
// on an IPv4 socket, IPV6_TCLASS on an IPv6 one, as the socket's address
// family says (uv_tcp_getsockname).
func (h *nodeNetHandle) typeOfService(set bool, tos int) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	// uv_fileno.
	if h.fd == -1 || h.closingLocked() {
		return -int64(syscall.EBADF)
	}
	if h.delayedError != 0 {
		return h.delayedError
	}
	sa, err := unix.Getsockname(h.sysfd)
	if err != nil {
		return uvErrno(err)
	}
	level, option := unix.IPPROTO_IP, unix.IP_TOS
	switch sa.(type) {
	case *unix.SockaddrInet4:
	case *unix.SockaddrInet6:
		level, option = unix.IPPROTO_IPV6, unix.IPV6_TCLASS
	default:
		return -int64(syscall.EINVAL)
	}
	if set {
		return uvErrno(unix.SetsockoptInt(h.sysfd, level, option, tos))
	}
	v, err := unix.GetsockoptInt(h.sysfd, level, option)
	if err != nil {
		return uvErrno(err)
	}
	return int64(v)
}

// chmod is uv_pipe_chmod: the name the socket is bound to gets read or
// write permission, or both, for its owner, its group and everyone.
func (h *nodeNetHandle) chmod(mode int) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fd == -1 {
		return -int64(syscall.EBADF)
	}
	const uvReadable, uvWritable = 1, 2
	if mode != uvReadable && mode != uvWritable && mode != uvReadable|uvWritable {
		return -int64(syscall.EINVAL)
	}
	sa, err := unix.Getsockname(h.sysfd)
	if err != nil {
		return uvErrno(err)
	}
	name := ""
	if su, ok := sa.(*unix.SockaddrUnix); ok && !strings.HasPrefix(su.Name, "@") {
		name = su.Name
	}
	var st unix.Stat_t
	if err := unix.Stat(name, &st); err != nil {
		return uvErrno(err)
	}
	desired := uint32(0)
	if mode&uvReadable != 0 {
		desired |= unix.S_IRUSR | unix.S_IRGRP | unix.S_IROTH
	}
	if mode&uvWritable != 0 {
		desired |= unix.S_IWUSR | unix.S_IWGRP | unix.S_IWOTH
	}
	if uint32(st.Mode)&desired == desired {
		return 0
	}
	return uvErrno(unix.Chmod(name, uint32(st.Mode)|desired))
}

// setBlocking is uv_stream_set_blocking.
func (h *nodeNetHandle) setBlocking(blocking bool) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fd == -1 {
		return -int64(syscall.EBADF)
	}
	if err := unix.SetNonblock(h.sysfd, !blocking); err != nil {
		return uvErrno(err)
	}
	h.blocking = blocking
	return 0
}

// hasPendingRead is LibuvStreamWrap::HasPendingRead: whether a read would
// complete now, with bytes, the end of the stream or an error. Reads the
// reader holds are pending for the binding, as unread data is in the
// kernel for libuv.
func (h *nodeNetHandle) hasPendingRead() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fd == -1 || h.closingLocked() {
		return false
	}
	if len(h.reads) != 0 {
		return true
	}
	var one [1]byte
	var err error
	for {
		_, _, err = unix.Recvfrom(h.sysfd, one[:], unix.MSG_PEEK|unix.MSG_DONTWAIT)
		if err != unix.EINTR {
			break
		}
	}
	switch err {
	case unix.EAGAIN, unix.ENOTCONN, unix.ENOTSOCK:
		return false
	}
	return true
}

// nodeNetPollReady reports whether fd is ready for events now, for a handle
// in blocking mode, whose system calls would otherwise wait.
func nodeNetPollReady(fd int, events int16) bool {
	fds := []unix.PollFd{{Fd: int32(fd), Events: events}}
	for {
		n, err := unix.Poll(fds, 0)
		if err == unix.EINTR {
			continue
		}
		return err != nil || n > 0
	}
}

type nodeNetManager struct {
	r *Runtime

	mu      sync.Mutex
	nextID  int
	handles map[int]*nodeNetHandle
	// markers lists the handles with a completion (id*2) or a read
	// (id*2+1) for the binding, in the order they came.
	markers []any
	// progress lists the handles whose writers wrote since the last tick.
	progress []*nodeNetHandle
	onEvent  *JSFunc
	closed   bool
	wg       sync.WaitGroup

	// emfileFD is libuv's loop->emfile_fd, the descriptor kept for
	// uv__emfile_trick.
	emfileMu sync.Mutex
	emfileFD int
}

func (m *nodeNetManager) mark(id int, read bool) {
	v := id * 2
	if read {
		v++
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.markers = append(m.markers, float64(v))
	m.mu.Unlock()
	m.r.Wake()
}

func (m *nodeNetManager) noteProgress(h *nodeNetHandle) {
	m.mu.Lock()
	m.progress = append(m.progress, h)
	m.mu.Unlock()
	m.r.Wake()
}

// emfileTrick is stream.c's uv__emfile_trick: with the process out of
// descriptors, the kept one closes so that the pending connections can be
// accepted and closed, as they cannot be served. It returns the error of
// the last accept.
func (m *nodeNetManager) emfileTrick(fd int) error {
	m.emfileMu.Lock()
	defer m.emfileMu.Unlock()
	if m.emfileFD == -1 {
		return unix.EMFILE
	}
	unix.Close(m.emfileFD)
	m.emfileFD = -1
	var err error
	for {
		nfd, aerr := nodeNetAccept(fd)
		if aerr == nil {
			unix.Close(nfd)
			continue
		}
		if aerr == unix.EINTR {
			continue
		}
		err = aerr
		break
	}
	if efd, oerr := unix.Open("/", unix.O_RDONLY|unix.O_CLOEXEC, 0); oerr == nil {
		m.emfileFD = efd
	}
	return err
}

// newHandle is uv__stream_init, which keeps a descriptor for
// uv__emfile_trick when the loop has none.
func (m *nodeNetManager) newHandle(kind int, ipc bool) *nodeNetHandle {
	m.emfileMu.Lock()
	if m.emfileFD == -1 {
		if fd, err := unix.Open("/dev/null", unix.O_RDONLY|unix.O_CLOEXEC, 0); err == nil {
			m.emfileFD = fd
		} else if fd, err := unix.Open("/", unix.O_RDONLY|unix.O_CLOEXEC, 0); err == nil {
			m.emfileFD = fd
		}
	}
	m.emfileMu.Unlock()
	m.mu.Lock()
	m.nextID++
	h := &nodeNetHandle{id: m.nextID, kind: kind, ipc: ipc, mgr: m, refed: true, fd: -1, sysfd: -1,
		room: make(chan struct{}, 1), done: make(chan struct{})}
	m.handles[h.id] = h
	m.mu.Unlock()
	return h
}

func (m *nodeNetManager) handle(id int) *nodeNetHandle {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.handles[id]
}

func (m *nodeNetManager) deleteHandle(id int) {
	m.mu.Lock()
	delete(m.handles, id)
	m.mu.Unlock()
}

func (m *nodeNetManager) allHandles() []*nodeNetHandle {
	m.mu.Lock()
	defer m.mu.Unlock()
	handles := make([]*nodeNetHandle, 0, len(m.handles))
	for _, h := range m.handles {
		handles = append(handles, h)
	}
	return handles
}

// fdExists is uv__fd_exists: whether a handle of the loop has fd.
func (m *nodeNetManager) fdExists(fd int) bool {
	for _, h := range m.allHandles() {
		h.mu.Lock()
		exists := h.fd == fd
		h.mu.Unlock()
		if exists {
			return true
		}
	}
	return false
}

// ProcessEvents is the binding's part of the poll phase: the bytes the
// writers wrote leave the write queue sizes, and the binding queues a task
// for each marker.
func (m *nodeNetManager) ProcessEvents(r *Runtime) {
	m.mu.Lock()
	markers, progress := m.markers, m.progress
	m.markers, m.progress = nil, nil
	onEvent := m.onEvent
	m.mu.Unlock()
	for _, h := range progress {
		h.mu.Lock()
		h.writeQueueSize -= h.written
		h.written = 0
		h.progress = false
		h.mu.Unlock()
	}
	if len(markers) == 0 || onEvent == nil {
		return
	}
	_, _ = onEvent.callLocked(jsArray(markers))
}

// HasActive is uv__loop_alive's part for streams: a referenced handle that
// reads or listens, and every pending connect, write and shutdown request,
// which libuv counts whatever the handle's reference.
// HasActive is whether a handle keeps the event loop running, as
// uv__loop_alive counts them: a referenced handle that reads or listens,
// and every request (a connect, a write, a shutdown) until its callback
// has run. Reads and connections that wait for a handle that does not keep
// the loop running do not, as libuv's poll would not run for them; a
// closing handle's callbacks are the event loop's close phase's.
func (m *nodeNetManager) HasActive() bool {
	for _, h := range m.allHandles() {
		h.mu.Lock()
		active := h.activeLocked()
		h.mu.Unlock()
		if active {
			return true
		}
	}
	return false
}

func (h *nodeNetHandle) activeLocked() bool {
	if h.closingLocked() {
		return false
	}
	if h.refed && h.flags&(uvHandleReading|uvHandleListening) != 0 {
		return true
	}
	if h.connectReq != 0 || len(h.writeQueue) != 0 || h.shutdownReq != 0 {
		return true
	}
	for _, it := range h.items {
		if it.kind != "connection" {
			return true
		}
	}
	return false
}

func (m *nodeNetManager) Close() {
	m.mu.Lock()
	m.closed = true
	onEvent := m.onEvent
	m.onEvent = nil
	m.markers, m.progress = nil, nil
	m.mu.Unlock()
	for _, h := range m.allHandles() {
		h.close(false)
	}
	m.wg.Wait()
	m.emfileMu.Lock()
	if m.emfileFD >= 0 {
		unix.Close(m.emfileFD)
		m.emfileFD = -1
	}
	m.emfileMu.Unlock()
	if onEvent != nil {
		onEvent.Close()
	}
}

// nodeNetSockaddrAddress is a socket's address as the runtime's
// permission check reads it.
func nodeNetSockaddrAddress(sa unix.Sockaddr) string {
	switch a := sa.(type) {
	case *unix.SockaddrInet4:
		return netAddress(netip.AddrFrom4(a.Addr).String(), a.Port)
	case *unix.SockaddrInet6:
		return netAddress(netip.AddrFrom16(a.Addr).String(), a.Port)
	case *unix.SockaddrUnix:
		return a.Name
	}
	return ""
}

// permissionAddress is what the runtime's permission check reads for an
// operation Node checks with the network permission alone: the address a
// handle is bound to (for a TCP handle that is not, one of the kernel's
// choice on every address), and a descriptor's peer or own address for
// open, or the empty address, which only a grant of all network access
// covers.
func (h *nodeNetHandle) permissionAddress(op string, fd int) string {
	if op == "open" {
		if sa, err := unix.Getpeername(fd); err == nil {
			return nodeNetSockaddrAddress(sa)
		}
		if sa, err := unix.Getsockname(fd); err == nil {
			return nodeNetSockaddrAddress(sa)
		}
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fd == -1 || h.closingLocked() {
		if h.kind == nodeNetTCP {
			return netAddress("0.0.0.0", 0)
		}
		return ""
	}
	sa, err := unix.Getsockname(h.sysfd)
	if err != nil {
		return ""
	}
	return nodeNetSockaddrAddress(sa)
}

func (m *nodeNetManager) native(args []any) (any, error) {
	op := goFuncStringArg(args, 0)
	switch op {
	case "onEvent":
		fn, _ := goFuncArg(args, 1).(*JSFunc)
		m.mu.Lock()
		old := m.onEvent
		m.onEvent = fn
		m.mu.Unlock()
		if old != nil {
			old.Close()
		}
		return nil, nil
	case "new":
		return float64(m.newHandle(goFuncIntArg(args, 1), goFuncBoolArg(args, 2)).id), nil
	case "restrictsNet":
		return m.r.perms.CheckNet("") != nil, nil
	case "checkNet":
		// The runtime's check of host, and port when it is given: "" when
		// the access is granted, else the runtime's message.
		address := goFuncStringArg(args, 1)
		if p, ok := goFuncArg(args, 2).(float64); ok {
			address = netAddress(address, int(p))
		}
		if err := m.r.perms.CheckNet(address); err != nil {
			return err.Error(), nil
		}
		return "", nil
	}

	h := m.handle(goFuncIntArg(args, 1))
	if h == nil {
		return float64(-int64(syscall.EBADF)), nil
	}
	switch op {
	case "delete":
		h.close(false)
		m.deleteHandle(h.id)
		return nil, nil
	case "close", "reset":
		n, e := h.close(op == "reset")
		if e != 0 {
			return float64(e), nil
		}
		return jsArray{float64(n)}, nil
	case "takeClose":
		if out := h.takeClose(); out != nil {
			return jsArray(out), nil
		}
		return nil, nil
	case "ref", "unref":
		h.mu.Lock()
		h.refed = op == "ref"
		h.mu.Unlock()
		return nil, nil
	case "fd":
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.closingLocked() {
			return float64(-1), nil
		}
		return float64(h.fd), nil
	case "permission":
		address := h.permissionAddress(goFuncStringArg(args, 2), goFuncIntArg(args, 3))
		if err := m.r.perms.CheckNet(address); err != nil {
			return err.Error(), nil
		}
		return "", nil
	case "open":
		return float64(h.openFD(goFuncIntArg(args, 2))), nil
	case "bind", "bind6":
		family := unix.AF_INET
		if op == "bind6" {
			family = unix.AF_INET6
		}
		return float64(h.bindTCP(goFuncStringArg(args, 2), goFuncIntArg(args, 3), family, goFuncIntArg(args, 4))), nil
	case "pipeBind":
		return float64(h.bindPipe(goFuncStringArg(args, 2))), nil
	case "listen":
		return float64(h.listen(goFuncIntArg(args, 2))), nil
	case "connect", "connect6":
		family := unix.AF_INET
		if op == "connect6" {
			family = unix.AF_INET6
		}
		return float64(h.connectTCP(goFuncIntArg(args, 2), goFuncStringArg(args, 3), goFuncIntArg(args, 4), family)), nil
	case "pipeConnect":
		return float64(h.connectPipe(goFuncIntArg(args, 2), goFuncStringArg(args, 3))), nil
	case "fchmod":
		return float64(h.chmod(goFuncIntArg(args, 2))), nil
	case "readStart":
		return float64(h.readStart()), nil
	case "readStop":
		return float64(h.readStop()), nil
	case "take":
		if out := h.take(); out != nil {
			return jsArray(out), nil
		}
		return nil, nil
	case "takeRead":
		if out := h.takeRead(goFuncIntArg(args, 2)); out != nil {
			return jsArray(out), nil
		}
		return nil, nil
	case "afterConnect":
		return float64(h.afterConnect(int64(goFuncIntArg(args, 2)))), nil
	case "afterReadError":
		h.afterReadError()
		return nil, nil
	case "write":
		// write(id, req, skipTry, count, ...chunks): the chunks are
		// arguments of their own, as an array of Uint8Arrays would reach Go
		// as JSON; count is the number of buffers they carry.
		chunks := make([][]byte, 0, len(args))
		for i := 5; i < len(args); i++ {
			chunks = append(chunks, goFuncBytesArg(args, i))
		}
		async, reached, e := h.write(goFuncIntArg(args, 2), chunks, goFuncIntArg(args, 4), goFuncBoolArg(args, 3))
		return jsArray{async, float64(e), reached}, nil
	case "tryWrite":
		// WriteString's DoTryWrite: [error, written whole, bytes written].
		written, done, e := h.tryWrite(goFuncBytesArg(args, 2))
		return jsArray{float64(e), done, float64(written)}, nil
	case "shutdown":
		return float64(h.shutdown(goFuncIntArg(args, 2))), nil
	case "writeQueueSize":
		h.mu.Lock()
		defer h.mu.Unlock()
		return float64(uint32(h.writeQueueSize)), nil
	case "getsockname", "getpeername":
		sa, e := h.sockname(op == "getpeername")
		if e != 0 {
			return float64(e), nil
		}
		address, e := nodeNetAddress(sa)
		if e != 0 {
			// AddressToJS throws uv_if_indextoiid's error.
			return jsArray{float64(e)}, nil
		}
		return jsArray(address), nil
	case "setNoDelay":
		return float64(h.setNoDelay(goFuncBoolArg(args, 2))), nil
	case "setKeepAlive":
		return float64(h.setKeepAlive(goFuncBoolArg(args, 2), goFuncIntArg(args, 3), goFuncIntArg(args, 4), goFuncIntArg(args, 5))), nil
	case "setTypeOfService":
		return float64(h.typeOfService(true, goFuncIntArg(args, 2))), nil
	case "getTypeOfService":
		return float64(h.typeOfService(false, 0)), nil
	case "setBlocking":
		return float64(h.setBlocking(goFuncBoolArg(args, 2))), nil
	case "hasPendingRead":
		return h.hasPendingRead(), nil
	}
	return nil, errors.New("unknown net native op " + op)
}

// installNodeNetLocked registers the native of the stream, TCP and pipe
// bindings.
func (r *Runtime) installNodeNetLocked() error {
	m := &nodeNetManager{r: r, handles: map[int]*nodeNetHandle{}, emfileFD: -1}
	r.nodeNetMgr = m
	r.customTickMgrs = append(r.customTickMgrs, m)
	return r.registerFuncLocked("__go_node_net", m.native)
}

// nodeNetPorted is true where the Unix stream translation is built.
const nodeNetPorted = true
