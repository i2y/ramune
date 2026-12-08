package ramune

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// socketsTestRootCAs, when non-nil, is the root CA pool of the TLS clients
// the sockets module makes. Only tests set it; production uses the system
// roots.
var socketsTestRootCAs *x509.CertPool

// winterSocketManager manages the connections of the WinterTC Sockets API,
// one goroutine per asynchronous operation, whose results reach JavaScript
// as events of the event loop's tick.
type winterSocketManager struct {
	mu         sync.Mutex
	sockets    map[int]*winterSocketEntry
	nextID     int
	wake       func()
	wg         sync.WaitGroup
	closed     bool
	events     []map[string]any
	activeOps  int
	connecting int
}

// winterSocketEntry is one Socket object's connection state.
type winterSocketEntry struct {
	id       int
	streamID int
	cs       *winterConnState
	relay    *winterSockRelay
	cancel   context.CancelFunc
	host     string
	sni      string
	alpn     []string
	secure   string
	halfOpen bool
	upgraded bool
	closed   bool
	ops      int
	released bool
}

// winterConnState is the connection a socket owns, shared with the socket
// startTls upgrades it to, whose writes and TLS handshake it serializes.
type winterConnState struct {
	mu       sync.Mutex
	conn     net.Conn
	raw      net.Conn // the dialed connection before its TLS wrap, to close
	err      error
	readyCh  chan struct{}
	ready    bool
	closeCh  chan struct{}
	closeOne sync.Once
	writeMu  sync.Mutex
}

func newWinterConnState() *winterConnState {
	return &winterConnState{
		readyCh: make(chan struct{}),
		closeCh: make(chan struct{}),
	}
}

// setRaw remembers the dialed connection so close cancels its TLS handshake.
func (cs *winterConnState) setRaw(conn net.Conn) {
	cs.mu.Lock()
	cs.raw = conn
	cs.mu.Unlock()
}

// setConn makes the connection ready for reads and writes.
func (cs *winterConnState) setConn(conn net.Conn) {
	cs.mu.Lock()
	cs.conn = conn
	if cs.raw == nil {
		cs.raw = conn
	}
	if !cs.ready {
		cs.ready = true
		close(cs.readyCh)
	}
	cs.mu.Unlock()
}

// failReady wakes the waiters of a connection that never came up.
func (cs *winterConnState) failReady(err error) {
	cs.mu.Lock()
	if !cs.ready {
		cs.ready = true
		cs.err = err
		close(cs.readyCh)
	}
	cs.mu.Unlock()
}

// waitConn returns the connection once it is ready, or the failure.
func (cs *winterConnState) waitConn() (net.Conn, error) {
	select {
	case <-cs.readyCh:
	case <-cs.closeCh:
		return nil, errors.New("socket is closed")
	}
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if cs.conn == nil {
		if cs.err != nil {
			return nil, cs.err
		}
		return nil, errors.New("socket is closed")
	}
	return cs.conn, nil
}

// close closes the connection and wakes every waiter, once.
func (cs *winterConnState) close() {
	cs.closeOne.Do(func() {
		close(cs.closeCh)
		cs.mu.Lock()
		conn := cs.conn
		raw := cs.raw
		cs.mu.Unlock()
		if conn != nil {
			conn.Close()
		} else if raw != nil {
			raw.Close()
		}
	})
}

// winterSockRelay is the io.Reader of a socket's readable stream: it reads
// the connection once it exists, and startTls stops it without closing the
// connection by expiring its read deadline.
type winterSockRelay struct {
	mu       sync.Mutex
	conn     net.Conn
	err      error
	stopping bool
	readyCh  chan struct{}
	ready    bool
	stopCh   chan struct{}
	stopOnce sync.Once
	readMu   sync.Mutex
	exited   chan struct{}
	exitOnce sync.Once
	mgr      *winterSocketManager
	sockID   int
	eofNoted bool
}

func newWinterSockRelay(mgr *winterSocketManager, sockID int) *winterSockRelay {
	return &winterSockRelay{
		readyCh: make(chan struct{}),
		stopCh:  make(chan struct{}),
		exited:  make(chan struct{}),
		mgr:     mgr,
		sockID:  sockID,
	}
}

// assign gives the relay its connection; fail ends it with err.
func (ry *winterSockRelay) assign(conn net.Conn) {
	ry.mu.Lock()
	if !ry.ready {
		ry.ready = true
		ry.conn = conn
		close(ry.readyCh)
	}
	ry.mu.Unlock()
}

func (ry *winterSockRelay) fail(err error) {
	ry.mu.Lock()
	if !ry.ready {
		ry.ready = true
		ry.err = err
		close(ry.readyCh)
	}
	ry.mu.Unlock()
}

// interrupt stops the relay's read, as a cancellation or startTls does. The
// connection stays open: its read deadline, which the interrupt expires, is
// cleared before the TLS handshake reads it.
func (ry *winterSockRelay) interrupt() {
	ry.stopOnce.Do(func() {
		ry.mu.Lock()
		ry.stopping = true
		conn := ry.conn
		ry.mu.Unlock()
		close(ry.stopCh)
		if conn != nil {
			conn.SetReadDeadline(time.Now())
		}
	})
}

func (ry *winterSockRelay) isStopping() bool {
	ry.mu.Lock()
	defer ry.mu.Unlock()
	return ry.stopping
}

// Read implements io.Reader for streambridge's reader goroutine.
func (ry *winterSockRelay) Read(p []byte) (int, error) {
	select {
	case <-ry.readyCh:
	case <-ry.stopCh:
		return 0, io.EOF
	}
	ry.mu.Lock()
	if ry.stopping {
		ry.mu.Unlock()
		return 0, io.EOF
	}
	conn := ry.conn
	err := ry.err
	ry.mu.Unlock()
	if err != nil {
		return 0, err
	}
	if conn == nil {
		return 0, io.EOF
	}
	// readMu serializes with the TLS handshake of startTls, which must not
	// read the connection while a socket read is in it.
	ry.readMu.Lock()
	ry.mu.Lock()
	stopping := ry.stopping
	ry.mu.Unlock()
	if stopping {
		ry.readMu.Unlock()
		return 0, io.EOF
	}
	n, rerr := conn.Read(p)
	ry.readMu.Unlock()
	if rerr != nil {
		if ry.isStopping() {
			return n, io.EOF
		}
		if rerr == io.EOF {
			ry.mgr.noteReadEOF(ry.sockID)
			return n, io.EOF
		}
		return n, errors.New(winterNetErrorMessage(rerr))
	}
	return n, nil
}

// Close marks the streambridge reader goroutine's exit: it is the deferred
// close of the reader it reads.
func (ry *winterSockRelay) Close() error {
	ry.exitOnce.Do(func() { close(ry.exited) })
	return nil
}

func newWinterSocketManager() *winterSocketManager {
	return &winterSocketManager{
		sockets: make(map[int]*winterSocketEntry),
		nextID:  1,
	}
}

func (m *winterSocketManager) queueEvent(ev map[string]any) {
	m.mu.Lock()
	m.events = append(m.events, ev)
	m.mu.Unlock()
	if m.wake != nil {
		m.wake()
	}
}

func (m *winterSocketManager) opStart(e *winterSocketEntry) {
	m.mu.Lock()
	m.activeOps++
	e.ops++
	m.mu.Unlock()
}

// opDone ends one operation of the socket, releasing it when it is closed
// and nothing of it is still running.
func (m *winterSocketManager) opDone(e *winterSocketEntry) {
	m.mu.Lock()
	m.activeOps--
	e.ops--
	rel := m.maybeReleaseLocked(e)
	m.mu.Unlock()
	if rel && m.wake != nil {
		m.wake()
	}
}

// maybeReleaseLocked drops a closed socket whose operations all finished,
// queueing the release event with which JavaScript drops its own state of
// it. Every event of the socket is already queued: an operation queues its
// event before it counts as done, so the release event comes last. A
// readable still being read keeps working without the entry, its data
// coming through the stream bridge rather than these events.
func (m *winterSocketManager) maybeReleaseLocked(e *winterSocketEntry) bool {
	if e.released || !e.closed || e.ops > 0 || m.closed {
		return false
	}
	e.released = true
	delete(m.sockets, e.id)
	m.events = append(m.events, map[string]any{"id": float64(e.id), "type": "release"})
	return true
}

// closeEntry marks the socket finished: closed by close(), a failure, the
// close after the peer's FIN, or the upgrade of startTls. The release
// itself waits for the operations in flight.
func (m *winterSocketManager) closeEntry(e *winterSocketEntry) {
	m.mu.Lock()
	e.closed = true
	rel := m.maybeReleaseLocked(e)
	m.mu.Unlock()
	if rel && m.wake != nil {
		m.wake()
	}
}

func (m *winterSocketManager) connectStart() {
	m.mu.Lock()
	m.connecting++
	m.mu.Unlock()
}

func (m *winterSocketManager) connectDone() {
	m.mu.Lock()
	m.connecting--
	m.mu.Unlock()
}

// noteReadEOF queues the end-of-stream event of a socket whose peer sent
// FIN, from which allowHalfOpen=false sockets close themselves.
func (m *winterSocketManager) noteReadEOF(sockID int) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
	m.queueEvent(map[string]any{"id": float64(sockID), "type": "eof"})
}

// winterNetErrorMessage describes a network error in libuv's words where
// the fetch error mapping has them, and plainly where it does not.
func winterNetErrorMessage(err error) string {
	cause := newFetchCause(err)
	if cause != nil && cause.Message != "" {
		return cause.Message
	}
	return err.Error()
}

// winterTLSConfig is the TLS client configuration of a socket connection.
func winterTLSConfig(serverName string, alpn []string) *tls.Config {
	cfg := &tls.Config{
		ServerName: serverName,
		MinVersion: tls.VersionTLS12,
	}
	if len(alpn) > 0 {
		cfg.NextProtos = alpn
	}
	if socketsTestRootCAs != nil {
		cfg.RootCAs = socketsTestRootCAs
	}
	return cfg
}

// socketInfoEvent is the open event of a connection.
func socketInfoEvent(id int, conn net.Conn) map[string]any {
	var alpn any
	if tc, ok := conn.(*tls.Conn); ok {
		if p := tc.ConnectionState().NegotiatedProtocol; p != "" {
			alpn = p
		}
	}
	return map[string]any{
		"id":     float64(id),
		"type":   "open",
		"remote": conn.RemoteAddr().String(),
		"local":  conn.LocalAddr().String(),
		"alpn":   alpn,
	}
}

// dialAndConnect dials and, for secureTransport on, handshakes a socket's
// connection.
func (m *winterSocketManager) dialAndConnect(r *Runtime, e *winterSocketEntry, ctx context.Context, hostport string) {
	defer m.wg.Done()
	defer m.connectDone()
	fail := func(err error) {
		e.cs.failReady(err)
		e.relay.fail(err)
		e.cs.close()
		m.mu.Lock()
		closed := m.closed || e.closed
		m.mu.Unlock()
		if !closed {
			m.queueEvent(map[string]any{"id": float64(e.id), "type": "fail", "message": err.Error()})
		}
		m.closeEntry(e)
	}

	perms := r.perms
	if perms != nil {
		if err := perms.CheckNet(hostport); err != nil {
			fail(err)
			return
		}
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", hostport)
	if err != nil {
		fail(errors.New(winterNetErrorMessage(err)))
		return
	}
	e.cs.setRaw(conn)
	if e.secure == "on" {
		serverName := e.sni
		if serverName == "" {
			serverName = hostnameOf(hostport)
		}
		tlsConn := tls.Client(conn, winterTLSConfig(serverName, e.alpn))
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			fail(err)
			return
		}
		conn = tlsConn
	}
	// A close() during the dial or handshake closed the state already.
	select {
	case <-e.cs.closeCh:
		conn.Close()
		return
	default:
	}
	e.cs.setConn(conn)
	e.relay.assign(conn)
	m.mu.Lock()
	closed := m.closed || e.closed
	m.mu.Unlock()
	if !closed {
		m.queueEvent(socketInfoEvent(e.id, conn))
	}
}

// hostnameOf returns the host part of a host:port dial address.
func hostnameOf(hostport string) string {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		return hostport
	}
	return host
}

// writeOperation writes data to the connection, or half-closes it (data
// nil), resolving the JavaScript write or close operation op.
func (m *winterSocketManager) writeOperation(e *winterSocketEntry, op int, data []byte, closeWrite bool) {
	m.opStart(e)
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		cs := e.cs
		cs.writeMu.Lock()
		conn, err := cs.waitConn()
		if err == nil {
			if closeWrite {
				err = winterCloseWrite(conn)
			} else {
				err = winterWriteAll(conn, data)
			}
		}
		cs.writeMu.Unlock()
		m.mu.Lock()
		closed := m.closed
		m.mu.Unlock()
		if !closed {
			if err != nil {
				m.queueEvent(map[string]any{"id": float64(e.id), "type": "writeError", "op": float64(op), "message": winterNetErrorMessage(err)})
			} else {
				m.queueEvent(map[string]any{"id": float64(e.id), "type": "writeDone", "op": float64(op)})
			}
		}
		m.opDone(e)
	}()
}

// winterWriteAll writes all of data, as a stream write is the whole chunk.
func winterWriteAll(conn net.Conn, data []byte) error {
	for len(data) > 0 {
		n, err := conn.Write(data)
		if err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

// winterCloseWrite half-closes the connection's write side. One the close
// of the socket already closed is down, as the half-close wanted it.
func winterCloseWrite(conn net.Conn) error {
	var err error
	if tc, ok := conn.(*tls.Conn); ok {
		err = tc.CloseWrite()
	} else if tcp, ok := conn.(*net.TCPConn); ok {
		err = tcp.CloseWrite()
	} else {
		return errors.New("write side cannot be half-closed")
	}
	if err != nil && (errors.Is(err, net.ErrClosed) || strings.Contains(err.Error(), "use of closed network connection")) {
		return nil
	}
	return err
}

// performUpgrade runs the TLS handshake of startTls over the connection of
// the old socket, which the new socket then owns. The caller holds
// cs.writeMu, which the handshake keeps until it ends, so the new socket's
// first writes come after it.
func (m *winterSocketManager) performUpgrade(oldE, newE *winterSocketEntry, op int) {
	defer m.wg.Done()
	cs := oldE.cs
	defer cs.writeMu.Unlock()
	defer m.connectDone()

	finish := func() {
		m.queueEvent(map[string]any{"id": float64(oldE.id), "type": "writeDone", "op": float64(op)})
		m.opDone(oldE)
	}

	conn, err := cs.waitConn()
	if err != nil {
		m.mu.Lock()
		closed := m.closed
		m.mu.Unlock()
		if !closed {
			m.queueEvent(map[string]any{"id": float64(oldE.id), "type": "writeError", "op": float64(op), "message": err.Error()})
			m.queueEvent(map[string]any{"id": float64(newE.id), "type": "fail", "message": err.Error()})
		}
		m.opDone(oldE)
		m.closeEntry(oldE)
		m.closeEntry(newE)
		return
	}
	// Wait out any read of the old socket still in the connection, then
	// give it back its read deadline for the handshake.
	oldE.relay.readMu.Lock()
	conn.SetReadDeadline(time.Time{})
	serverName := oldE.sni
	if serverName == "" {
		serverName = oldE.host
	}
	tlsConn := tls.Client(conn, winterTLSConfig(serverName, oldE.alpn))
	// The handshake reads and writes the connection with writeMu held, so
	// no socket write can interleave with it.
	err = tlsConn.Handshake()
	oldE.relay.readMu.Unlock()
	if err != nil {
		cs.close()
		m.mu.Lock()
		closed := m.closed
		m.mu.Unlock()
		if !closed {
			m.queueEvent(map[string]any{"id": float64(oldE.id), "type": "writeError", "op": float64(op), "message": winterNetErrorMessage(err)})
			m.queueEvent(map[string]any{"id": float64(newE.id), "type": "fail", "message": err.Error()})
		}
		m.opDone(oldE)
		m.closeEntry(oldE)
		m.closeEntry(newE)
		return
	}
	cs.mu.Lock()
	cs.conn = tlsConn
	cs.raw = tlsConn
	cs.mu.Unlock()
	newE.relay.assign(tlsConn)
	finish()
	m.closeEntry(oldE)
	m.mu.Lock()
	closed := m.closed || newE.closed
	m.mu.Unlock()
	if !closed {
		m.queueEvent(socketInfoEvent(newE.id, tlsConn))
	}
}

// hasActive reports whether the sockets keep the event loop running: a
// connection or handshake in progress, a write in flight, or undelivered
// events. An open idle socket does not, nor does one the script reads
// nothing from; the read the script waits for is the stream bridge's.
func (m *winterSocketManager) hasActive() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activeOps > 0 || m.connecting > 0 || len(m.events) > 0
}

// processEvents delivers the queued events to JavaScript.
// Must be called on the dedicated engine goroutine.
func (m *winterSocketManager) processEvents(r *Runtime) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if len(m.events) == 0 {
		m.mu.Unlock()
		return
	}
	events := m.events
	m.events = nil
	m.mu.Unlock()
	data, err := json.Marshal(events)
	if err != nil {
		return
	}
	r.execLocked("if(typeof __winterSocketsDeliver==='function')__winterSocketsDeliver(" + string(data) + ")")
}

// closeAll closes every socket, cancels dials and handshakes, and waits for
// the connection goroutines, as Runtime.Close requires.
func (m *winterSocketManager) closeAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	var relays []*winterSockRelay
	states := map[*winterConnState]bool{}
	for _, e := range m.sockets {
		e.closed = true
		if e.cancel != nil {
			e.cancel()
		}
		if e.relay != nil {
			e.relay.interrupt()
			relays = append(relays, e.relay)
		}
		if e.cs != nil && !states[e.cs] {
			states[e.cs] = true
			e.cs.close()
		}
	}
	m.mu.Unlock()
	m.wg.Wait()
	for _, ry := range relays {
		ry.interrupt()
		select {
		case <-ry.exited:
		case <-time.After(2 * time.Second):
		}
	}
}

// installSockets registers the WinterTC Sockets API: the connect function
// of the ramune:sockets and cloudflare:sockets builtin modules, which are
// the same module object.
func (r *Runtime) installSockets() error {
	m := newWinterSocketManager()
	m.wake = r.Wake
	r.winterSockMgr = m

	// __go_sockets_connect(params) starts a connection and returns the new
	// socket's id and readable stream id as JSON.
	if err := r.registerFuncLocked("__go_sockets_connect", func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("sockets_connect: params required")
		}
		params, _ := args[0].(string)
		var p struct {
			Host     string   `json:"host"`
			Port     int      `json:"port"`
			HostPort string   `json:"hostport"`
			Secure   string   `json:"secure"`
			Alpn     []string `json:"alpn"`
			Sni      string   `json:"sni"`
			HalfOpen bool     `json:"halfOpen"`
		}
		if err := json.Unmarshal([]byte(params), &p); err != nil {
			return nil, err
		}
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return nil, fmt.Errorf("runtime is closing")
		}
		id := m.nextID
		m.nextID++
		cs := newWinterConnState()
		relay := newWinterSockRelay(m, id)
		streamID := r.streamMgr.createGoToJSSocket(relay)
		ctx, cancel := context.WithCancel(context.Background())
		e := &winterSocketEntry{
			id: id, streamID: streamID, cs: cs, relay: relay, cancel: cancel,
			host: p.Host, sni: p.Sni, alpn: p.Alpn, secure: p.Secure, halfOpen: p.HalfOpen,
		}
		m.sockets[id] = e
		m.mu.Unlock()
		m.connectStart()
		m.wg.Add(1)
		go m.dialAndConnect(r, e, ctx, net.JoinHostPort(p.Host, strconv.Itoa(p.Port)))
		out, _ := json.Marshal(map[string]any{"id": id, "stream": streamID})
		return string(out), nil
	}); err != nil {
		return err
	}

	// __go_sockets_write(id, op, bytes) writes bytes to the socket's
	// connection, answering op when the write completes.
	if err := r.registerFuncLocked("__go_sockets_write", func(args []any) (any, error) {
		if len(args) < 3 {
			return nil, fmt.Errorf("sockets_write: id, op and bytes required")
		}
		id := int(args[0].(float64))
		op := int(args[1].(float64))
		var data []byte
		switch chunk := args[2].(type) {
		case []byte:
			data = chunk
		case string:
			data = []byte(chunk)
		default:
			return nil, fmt.Errorf("sockets_write: bytes are %T", args[2])
		}
		m.mu.Lock()
		e := m.sockets[id]
		m.mu.Unlock()
		if e == nil {
			return nil, fmt.Errorf("sockets_write: no socket %d", id)
		}
		m.writeOperation(e, op, data, false)
		return nil, nil
	}); err != nil {
		return err
	}

	// __go_sockets_close_write(id, op) half-closes the socket's write side,
	// answering op once the writes before it are flushed.
	if err := r.registerFuncLocked("__go_sockets_close_write", func(args []any) (any, error) {
		if len(args) < 2 {
			return nil, fmt.Errorf("sockets_close_write: id and op required")
		}
		id := int(args[0].(float64))
		op := int(args[1].(float64))
		m.mu.Lock()
		e := m.sockets[id]
		m.mu.Unlock()
		if e == nil {
			return nil, fmt.Errorf("sockets_close_write: no socket %d", id)
		}
		m.writeOperation(e, op, nil, true)
		return nil, nil
	}); err != nil {
		return err
	}

	// __go_sockets_close(id) closes the socket's connection.
	if err := r.registerFuncLocked("__go_sockets_close", func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("sockets_close: id required")
		}
		id := int(args[0].(float64))
		m.mu.Lock()
		e := m.sockets[id]
		if e != nil {
			e.closed = true
			if e.cancel != nil {
				e.cancel()
			}
		}
		m.mu.Unlock()
		if e == nil {
			return nil, nil
		}
		e.relay.interrupt()
		e.cs.close()
		m.closeEntry(e)
		return nil, nil
	}); err != nil {
		return err
	}

	// __go_sockets_finished(id) marks the socket finished from
	// JavaScript's side: the close after the peer's FIN or a reset while
	// reading. The release waits for the operations in flight to end.
	if err := r.registerFuncLocked("__go_sockets_finished", func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("sockets_finished: id required")
		}
		id := int(args[0].(float64))
		m.mu.Lock()
		e := m.sockets[id]
		m.mu.Unlock()
		if e != nil {
			m.closeEntry(e)
		}
		return nil, nil
	}); err != nil {
		return err
	}

	// __go_sockets_prepare_starttls(id) stops the socket's reader without
	// closing the connection and creates the socket the upgrade returns,
	// whose readable waits for the handshake's connection.
	if err := r.registerFuncLocked("__go_sockets_prepare_starttls", func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("sockets_prepare_starttls: id required")
		}
		oldID := int(args[0].(float64))
		m.mu.Lock()
		oldE := m.sockets[oldID]
		if oldE == nil {
			m.mu.Unlock()
			return nil, fmt.Errorf("sockets_prepare_starttls: no socket %d", oldID)
		}
		newID := m.nextID
		m.nextID++
		relay := newWinterSockRelay(m, newID)
		streamID := r.streamMgr.createGoToJSSocket(relay)
		_, cancel := context.WithCancel(context.Background())
		newE := &winterSocketEntry{
			id: newID, streamID: streamID, cs: oldE.cs, relay: relay, cancel: cancel,
			host: oldE.host, sni: oldE.sni, alpn: oldE.alpn, secure: "on", halfOpen: oldE.halfOpen,
		}
		m.sockets[newID] = newE
		oldE.upgraded = true
		m.mu.Unlock()
		oldE.relay.interrupt()
		m.connectStart()
		out, _ := json.Marshal(map[string]any{"id": newID, "stream": streamID})
		return string(out), nil
	}); err != nil {
		return err
	}

	// __go_sockets_upgrade_starttls(oldID, op, newID) runs the TLS handshake
	// of startTls once the old socket's writes are flushed.
	if err := r.registerFuncLocked("__go_sockets_upgrade_starttls", func(args []any) (any, error) {
		if len(args) < 3 {
			return nil, fmt.Errorf("sockets_upgrade_starttls: id, op and new id required")
		}
		oldID := int(args[0].(float64))
		op := int(args[1].(float64))
		newID := int(args[2].(float64))
		m.mu.Lock()
		oldE := m.sockets[oldID]
		newE := m.sockets[newID]
		m.mu.Unlock()
		if oldE == nil || newE == nil {
			return nil, fmt.Errorf("sockets_upgrade_starttls: no such sockets")
		}
		// The writes before this close flushed already, so writeMu is free:
		// taking it here, before the handshake goroutine runs, keeps the new
		// socket's writes behind the handshake even when they start first.
		m.opStart(oldE)
		m.wg.Add(1)
		oldE.cs.writeMu.Lock()
		go m.performUpgrade(oldE, newE, op)
		return nil, nil
	}); err != nil {
		return err
	}

	return r.execLocked(socketsJSSource())
}

func socketsJSSource() string {
	return `
(function() {
	var streamsInternal = globalThis.__ramuneWebInternal.streams;
	var web = globalThis.__webEvents;
	var webIDLString = web.webIDLString;

	// SocketError is the spec's TypeError subclass whose constructor
	// prefixes messages with "SocketError: " and whose name stays
	// TypeError, so util.inspect prints "SocketError [TypeError]: ...".
	class SocketError extends TypeError {
		constructor(message) {
			super('SocketError: ' + message);
		}
	}

	function socketError(message) {
		return new SocketError(message);
	}

	var states = new WeakMap();
	var statesById = {};
	var nextOpID = 1;
	var utf8Encoder = new TextEncoder();

	function markHandled(promise) {
		promise.then(undefined, function() {});
	}

	// convertAddress converts the connect address as the WebIDL union
	// (DOMString or SocketAddress): undefined, null and objects as the
	// dictionary, anything else as a string.
	function convertAddress(address) {
		if (address === undefined || address === null ||
			(typeof address === 'object' || typeof address === 'function')) {
			var hostname, port;
			if (typeof address === 'object' || typeof address === 'function') {
				if (address !== null) {
					var hv = address.hostname;
					hostname = hv === undefined ? '' : webIDLString(hv);
					port = webIDLConvertToInt(address.port, 65536);
				} else {
					hostname = '';
					port = 0;
				}
			} else {
				hostname = '';
				port = 0;
			}
			if (hostname === '') throw socketError('Specified address is missing hostname.');
			return { host: stripBrackets(hostname), port: port, hostport: hostname + ':' + port };
		}
		var str = webIDLString(address);
		var url;
		try {
			url = new URL('fake://' + str);
		} catch (e) {
			throw socketError('Specified address could not be parsed.');
		}
		if (url.hostname === '') throw socketError('Specified address is missing hostname.');
		if (url.port === '') throw socketError('Specified address is missing port.');
		return { host: stripBrackets(url.hostname), port: parseInt(url.port, 10), hostport: url.hostname + ':' + url.port };
	}

	function stripBrackets(host) {
		if (host.length > 1 && host[0] === '[' && host[host.length - 1] === ']') return host.slice(1, -1);
		return host;
	}

	// webIDLConvertToInt is the unsigned short conversion of WebIDL's
	// ConvertToInt without EnforceRange: modulo 65536.
	function webIDLConvertToInt(value, modulus) {
		var n = +value;
		if (n !== n) return 0;
		if (n === 0 || n === Infinity || n === -Infinity) return 0;
		n = n < 0 ? -Math.floor(-n) : Math.floor(n);
		n = n % modulus;
		if (n < 0) n += modulus;
		return n;
	}

	// validHost is workerd's isValidHost: 1 to 255 characters of ASCII
	// letters, digits and -._[]:.
	function validHost(hostport) {
		return hostport.length >= 1 && hostport.length <= 255 && /^[A-Za-z0-9\-._\[\]:]+$/.test(hostport);
	}

	// convertAlpn converts a sequence<DOMString> by its iterator.
	function convertAlpn(value) {
		if (value === undefined) return [];
		if (value === null || (typeof value !== 'object' && typeof value !== 'function')) {
			throw new TypeError('The provided value is not a sequence.');
		}
		var method = value[Symbol.iterator];
		if (method === undefined || method === null) throw new TypeError('The provided value is not a sequence.');
		if (typeof method !== 'function') throw new TypeError('The provided value is not a sequence.');
		var iterator = method.call(value);
		if (iterator === null || typeof iterator !== 'object') throw new TypeError('The provided value is not a sequence.');
		var out = [];
		for (;;) {
			var next = iterator.next;
			if (typeof next !== 'function') throw new TypeError('The provided value is not a sequence.');
			var result = next.call(iterator);
			if (result === null || typeof result !== 'object') throw new TypeError('The provided value is not a sequence.');
			if (result.done) break;
			out.push(webIDLString(result.value));
		}
		return out;
	}

	// convertOptions converts the SocketOptions dictionary in WebIDL's
	// lexicographic member order.
	function convertOptions(options) {
		var out = { allowHalfOpen: false, alpn: [], secureTransport: 'off', sni: null };
		if (options === undefined || options === null) return out;
		if (typeof options !== 'object' && typeof options !== 'function') {
			throw new TypeError('The provided value is not of type SocketOptions.');
		}
		var allowHalfOpen = options.allowHalfOpen;
		if (allowHalfOpen !== undefined) out.allowHalfOpen = Boolean(allowHalfOpen);
		out.alpn = convertAlpn(options.alpn);
		var secureTransport = options.secureTransport;
		if (secureTransport !== undefined) {
			var st = webIDLString(secureTransport);
			if (st !== 'off' && st !== 'on' && st !== 'starttls') {
				throw new TypeError("Unsupported value '" + st + "' for secureTransport");
			}
			out.secureTransport = st;
		}
		var sni = options.sni;
		if (sni !== undefined) out.sni = sni === null ? null : webIDLString(sni);
		return out;
	}

	function socketStateOf(socket) {
		var state = states.get(socket);
		if (!state) throw new TypeError('Illegal invocation');
		return state;
	}

	var secretToken = {};

	class Socket {
		constructor(token, state) {
			if (token !== secretToken) throw new TypeError('Socket constructor is not exposed');
			states.set(this, state);
		}
		get readable() { return socketStateOf(this).readable; }
		get writable() { return socketStateOf(this).writable; }
		get opened() { return socketStateOf(this).opened; }
		get closed() { return socketStateOf(this).closed; }
		get upgraded() { return socketStateOf(this).upgraded; }
		close(reason) {
			var state = socketStateOf(this);
			if (!state.closeCalled) {
				state.closeCalled = true;
				closeSocket(state, reason);
			}
			return state.closed;
		}
		startTls() {
			var state = socketStateOf(this);
			if (state.secureTransport === 'on') throw socketError('Cannot startTls on a TLS socket.');
			if (state.secureTransport !== 'starttls') throw socketError("The \x60secureTransport\x60 socket option must be set to 'starttls' for startTls to be used.");
			if (state.upgraded) throw socketError('startTls() can only be called once.');
			return startTlsUpgrade(state);
		}
	}
	// The interface's attributes and methods are the prototype's
	// enumerable accessors and methods of WebIDL, defined with the same
	// helpers as websocketclient.go's.
	['readable', 'writable', 'opened', 'closed', 'upgraded'].forEach(function(name) {
		web.defineAccessor(Socket.prototype, name, Object.getOwnPropertyDescriptor(Socket.prototype, name).get);
	});
	web.defineMethod(Socket.prototype, 'close', Socket.prototype.close);
	web.defineMethod(Socket.prototype, 'startTls', Socket.prototype.startTls);
	web.setLength(Socket.prototype.close, 0);
	web.setLength(Socket.prototype.startTls, 0);
	web.defineToStringTag(Socket.prototype, 'Socket');

	function settleOpened(state, info) {
		if (!state.openedPending) return;
		state.openedPending = false;
		state.resolveOpened(info);
	}

	function failOpened(state, error) {
		if (!state.openedPending) return;
		state.openedPending = false;
		state.rejectOpened(error);
	}

	function settleClosed(state, error) {
		if (state.closedSettled) return;
		state.closedSettled = true;
		if (error === undefined) state.resolveClosed();
		else state.rejectClosed(error);
	}

	function errorFor(state, message) {
		var error = socketError(message);
		return error;
	}

	// closeSocket implements close(): cancel the readable and abort the
	// writable even when they are locked, close the connection, reject a
	// pending opened with reason and resolve closed.
	function closeSocket(state, reason) {
		try { markHandled(streamsInternal.cancel(state.readable, reason)); } catch (e) {}
		try { markHandled(streamsInternal.abort(state.writable, reason)); } catch (e) {}
		if (state.openedPending) {
			state.openedPending = false;
			state.rejectOpened(reason);
		}
		try { __go_sockets_close(state.id); } catch (e) {}
		settleClosed(state, undefined);
	}

	// autoCloseAfterEOF is the close of an allowHalfOpen=false socket whose
	// peer sent FIN: close the writable after its queued writes, resolve
	// closed when the write side is down.
	function autoCloseAfterEOF(state) {
		if (state.eofCloseStarted || state.closeCalled || state.upgraded) return;
		state.eofCloseStarted = true;
		state.autoFinal = true;
		var closePromise;
		try {
			closePromise = streamsInternal.close(state.writable);
		} catch (e) {
			try { __go_sockets_close(state.id); } catch (e2) {}
			settleClosed(state, undefined);
			try { __go_sockets_finished(state.id); } catch (e3) {}
			return;
		}
		markHandled(closePromise);
		closePromise.then(function() {
			settleClosed(state, undefined);
			try { __go_sockets_finished(state.id); } catch (e) {}
		}, function() {
			settleClosed(state, undefined);
			try { __go_sockets_finished(state.id); } catch (e) {}
		});
	}

	function makeSocketState(id, streamID, options) {
		var state = {
			id: id,
			secureTransport: options.secureTransport,
			allowHalfOpen: options.allowHalfOpen,
			upgraded: false,
			upgrading: false,
			upgradeNewID: 0,
			closeCalled: false,
			openedPending: true,
			closedSettled: false,
			eofCloseStarted: false,
			autoFinal: false,
			failed: false,
			ops: {},
			readable: null,
			writable: null
		};
		state.opened = new Promise(function(resolve, reject) {
			state.resolveOpened = resolve;
			state.rejectOpened = reject;
		});
		markHandled(state.opened);
		state.closed = new Promise(function(resolve, reject) {
			state.resolveClosed = resolve;
			state.rejectClosed = reject;
		});
		markHandled(state.closed);
		state.readable = globalThis.__streamCreateReadable(streamID, {
			error: function(chunk) {
				// A reset while reading errors the readable and resolves
				// closed (allowHalfOpen false), as the spec says for RST.
				var error = socketError(chunk.err);
				if (!state.allowHalfOpen && !state.closeCalled && !state.eofCloseStarted) {
					state.eofCloseStarted = true;
					try { markHandled(streamsInternal.abort(state.writable, error)); } catch (e) {}
					settleClosed(state, undefined);
					try { __go_sockets_finished(state.id); } catch (e2) {}
				}
				return error;
			},
			cancel: function(reason) { state.readableCancelled = true; },
			end: function() {
				// The stream stopped being readable. When that is the end
				// of the peer's data being read after its FIN came, the
				// socket closes now; a cancellation does not, as the spec
				// says cancelling the readable does not resolve closed.
				if (state.eofNoted && !state.readableCancelled) autoCloseAfterEOF(state);
			}
		});
		state.writable = new WritableStream({
			write: function(chunk) {
				var view = bufferSourceView(chunk);
				if (view === undefined && typeof chunk === 'string') view = utf8Encoder.encode(chunk);
				if (view === undefined) return Promise.reject(new TypeError('write chunk is not a BufferSource or a string'));
				var op = nextOpID++;
				var promise = new Promise(function(resolve, reject) {
					state.ops[op] = { resolve: resolve, reject: reject };
				});
				markHandled(promise);
				try {
					__go_sockets_write(state.id, op, view);
				} catch (e) {
					delete state.ops[op];
					return Promise.reject(e);
				}
				return promise;
			},
			close: function() {
				var op = nextOpID++;
				var promise = new Promise(function(resolve, reject) {
					state.ops[op] = { resolve: resolve, reject: reject };
				});
				markHandled(promise);
				try {
					if (state.upgrading) {
						state.upgradeStarted = true;
						__go_sockets_upgrade_starttls(state.id, op, state.upgradeNewID);
					} else __go_sockets_close_write(state.id, op);
				} catch (e) {
					delete state.ops[op];
					return Promise.reject(e);
				}
				return promise;
			},
			abort: function(reason) {
				var op = nextOpID++;
				var promise = new Promise(function(resolve, reject) {
					state.ops[op] = { resolve: resolve, reject: reject };
				});
				markHandled(promise);
				try {
					if (state.upgrading) {
						state.upgradeStarted = true;
						__go_sockets_upgrade_starttls(state.id, op, state.upgradeNewID);
					} else __go_sockets_close_write(state.id, op);
				} catch (e) {
					delete state.ops[op];
					return undefined;
				}
				return promise;
			}
		});
		statesById[id] = state;
		return state;
	}

	function makeSocket(id, streamID, options) {
		var state = makeSocketState(id, streamID, options);
		return new Socket(secretToken, state);
	}

	// startTlsUpgrade stops the old socket's streams, resolves its closed
	// and returns the new socket whose opened resolves when the TLS
	// handshake over the same connection completes.
	function startTlsUpgrade(state) {
		var prepared = JSON.parse(__go_sockets_prepare_starttls(state.id));
		state.upgraded = true;
		state.upgrading = true;
		state.upgradeNewID = prepared.id;
		state.closeCalled = true;
		var options = { secureTransport: 'on', allowHalfOpen: state.allowHalfOpen };
		var tlsSocket = makeSocket(prepared.id, prepared.stream, options);
		settleClosed(state, undefined);
		try {
			var closePromise = streamsInternal.close(state.writable);
			markHandled(closePromise);
			// A writable already errored never runs its close algorithm, so
			// the handshake would never start: nothing it had flushes, and
			// the upgrade begins at once.
			closePromise.then(undefined, function() {
				if (!state.upgradeStarted) {
					try { __go_sockets_upgrade_starttls(state.id, 0, state.upgradeNewID); } catch (e) {}
				}
			});
		} catch (e) {}
		return tlsSocket;
	}

	// bufferSourceView is bytes.go's conversion of a BufferSource to a
	// Uint8Array over it; undefined for anything else.
	var bufferSourceView = ` + bufferSourceViewJS + `;

	// __winterSocketsDeliver handles the events of the sockets manager.
	globalThis.__winterSocketsDeliver = function(events) {
		for (var i = 0; i < events.length; i++) {
			var ev = events[i];
			if (ev.type === 'release') {
				// The socket is closed and nothing of it is still running:
				// the last event of it drops its state.
				delete statesById[ev.id];
				continue;
			}
			var state = statesById[ev.id];
			if (!state) continue;
			if (ev.type === 'open') {
				settleOpened(state, { remoteAddress: ev.remote, localAddress: ev.local, alpn: ev.alpn === null || ev.alpn === undefined ? null : ev.alpn });
			} else if (ev.type === 'fail') {
				if (state.closeCalled || state.failed) continue;
				state.failed = true;
				var error = socketError(ev.message);
				failOpened(state, error);
				try { markHandled(streamsInternal.cancel(state.readable, error)); } catch (e) {}
				try { markHandled(streamsInternal.abort(state.writable, error)); } catch (e) {}
				settleClosed(state, error);
			} else if (ev.type === 'writeDone') {
				var opw = state.ops[ev.op];
				if (opw) {
					delete state.ops[ev.op];
					opw.resolve();
				}
			} else if (ev.type === 'writeError') {
				var ope = state.ops[ev.op];
				if (ope) {
					delete state.ops[ev.op];
					ope.reject(socketError(ev.message));
				}
			} else if (ev.type === 'eof') {
				// The socket closes itself on the peer's FIN when the
				// readable is being read from, as the spec closes it: one
				// nobody reads stays open even when the server closed. The
				// FIN is remembered either way, so reads that start after
				// it still close the socket once they reach the end.
				if (!state.allowHalfOpen) {
					state.eofNoted = true;
					if (streamsInternal.isDisturbed(state.readable)) autoCloseAfterEOF(state);
				}
			}
		}
	};

	function connect(address, options) {
		var addr = convertAddress(arguments.length > 0 ? address : undefined);
		var opts = convertOptions(arguments.length > 1 ? options : undefined);
		if (!validHost(addr.hostport)) {
			throw socketError('Specified address is empty string, contains unsupported characters or is too long.');
		}
		if ((opts.sni !== null || opts.alpn.length > 0) && opts.secureTransport === 'off') {
			throw socketError("The sni and alpn options can only be used when secureTransport is 'on' or 'starttls'.");
		}
		var params = JSON.stringify({
			host: addr.host,
			port: addr.port,
			hostport: addr.host + ':' + addr.port,
			secure: opts.secureTransport,
			alpn: opts.alpn,
			sni: opts.sni === null ? '' : opts.sni,
			halfOpen: opts.allowHalfOpen
		});
		var made = JSON.parse(__go_sockets_connect(params));
		var socket = makeSocket(made.id, made.stream, opts);
		return socket;
	}

	var socketsModule = { connect: connect };
	var ramuneUtil = globalThis.__ramuneUtil;
	if (ramuneUtil && typeof ramuneUtil.setBuiltinModule === 'function') {
		ramuneUtil.setBuiltinModule('ramune:sockets', socketsModule);
		ramuneUtil.setBuiltinModule('cloudflare:sockets', socketsModule);
	}
})();
`
}
