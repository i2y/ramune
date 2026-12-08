package ramune

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/i2y/ramune/internal/zlib"
)

// This file is the client side of the WHATWG WebSocket API. websocket.go is
// the server side of Ramune.serve; its frame codec does not fragment or
// validate as a client must, so the client keeps its own strict codec.

const (
	wsClientStateConnecting = 0
	wsClientStateOpen       = 1
	wsClientStateClosing    = 2
	wsClientStateClosed     = 3

	wsClientMaxPayload  = 128 << 20 // undici's default maxPayloadSize
	wsClientMaxMessages = 131072    // undici's default maxFragments
	wsClientCloseWait   = 5 * time.Second
	wsClientFailWrite   = time.Second
)

var wsDeflateTail = []byte{0x00, 0x00, 0xff, 0xff}

type wsClientEvent struct {
	Kind       string `json:"kind"`
	ConnID     int    `json:"connId"`
	PayloadID  int    `json:"payloadId,omitempty"`
	Binary     bool   `json:"binary,omitempty"`
	Protocol   string `json:"protocol,omitempty"`
	Extensions string `json:"extensions,omitempty"`
	Code       int    `json:"code,omitempty"`
	Reason     string `json:"reason,omitempty"`
	WasClean   bool   `json:"wasClean,omitempty"`
	Error      bool   `json:"error,omitempty"`
	Amount     int    `json:"amount,omitempty"`
}

type wsClientManager struct {
	mu       sync.Mutex
	conns    map[int]*wsClientConn
	events   []wsClientEvent
	nextID   int
	payloads *bytePayloadStore
	wakeFn   func()

	ctx    context.Context
	cancel context.CancelFunc
	closed bool
	wg     sync.WaitGroup
}

func newWSClientManager(payloads *bytePayloadStore) *wsClientManager {
	ctx, cancel := context.WithCancel(context.Background())
	return &wsClientManager{conns: make(map[int]*wsClientConn), nextID: 1, payloads: payloads, ctx: ctx, cancel: cancel}
}

func (m *wsClientManager) wake() {
	if m.wakeFn != nil {
		m.wakeFn()
	}
}

func (m *wsClientManager) queueEvent(ev wsClientEvent) {
	m.mu.Lock()
	if !m.closed {
		m.events = append(m.events, ev)
	}
	m.mu.Unlock()
	m.wake()
}

func (m *wsClientManager) processEvents(r *Runtime) {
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
	data, _ := json.Marshal(events)
	r.execLocked("if(typeof __wsClientDeliver==='function')__wsClientDeliver(" + string(data) + ")")
}

func (m *wsClientManager) hasActive() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.closed && (len(m.conns) > 0 || len(m.events) > 0)
}

// closeAll cancels every dial, TLS handshake and response read, closes every
// socket and waits for the connection goroutines. Runtime.Close must not
// return while one of them can still touch the runtime or the network.
func (m *wsClientManager) closeAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		m.wg.Wait()
		return
	}
	m.closed = true
	conns := make([]*wsClientConn, 0, len(m.conns))
	for _, c := range m.conns {
		conns = append(conns, c)
	}
	m.mu.Unlock()
	m.cancel()
	for _, c := range conns {
		c.terminate()
	}
	m.wg.Wait()
}

func (m *wsClientManager) remove(id int) {
	m.mu.Lock()
	delete(m.conns, id)
	m.mu.Unlock()
}

// beginLoops registers the two connection goroutines before they start. The
// manager's mutex is the gate: after Close begins no handshake can slip a new
// reader or writer past it.
func (m *wsClientManager) beginLoops(c *wsClientConn) bool {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return false
	}
	m.wg.Add(2)
	m.mu.Unlock()
	go func() {
		defer m.wg.Done()
		c.writeLoop()
	}()
	go func() {
		defer m.wg.Done()
		c.readLoop()
	}()
	return true
}

type wsWriteRequest struct {
	opcode  byte
	payload []byte
	amount  int
	control bool
}

// wsWriteQueue is the connection's ordered writer. Control frames go before
// ordinary messages, while a close frame the script asked for stays behind
// the messages sent before it, as the WebSockets Standard requires.
type wsWriteQueue struct {
	mu      sync.Mutex
	cond    sync.Cond
	control []wsWriteRequest
	normal  []wsWriteRequest
	closed  bool
}

func newWSWriteQueue() *wsWriteQueue {
	q := &wsWriteQueue{}
	q.cond.L = &q.mu
	return q
}

func (q *wsWriteQueue) push(req wsWriteRequest) {
	q.mu.Lock()
	if !q.closed {
		if req.control {
			q.control = append(q.control, req)
		} else {
			q.normal = append(q.normal, req)
		}
		q.cond.Signal()
	}
	q.mu.Unlock()
}

func (q *wsWriteQueue) pop() (wsWriteRequest, bool) {
	q.mu.Lock()
	for !q.closed && len(q.control) == 0 && len(q.normal) == 0 {
		q.cond.Wait()
	}
	if q.closed {
		q.mu.Unlock()
		return wsWriteRequest{}, false
	}
	var req wsWriteRequest
	if len(q.control) != 0 {
		req = q.control[0]
		q.control[0] = wsWriteRequest{}
		q.control = q.control[1:]
	} else {
		req = q.normal[0]
		q.normal[0] = wsWriteRequest{}
		q.normal = q.normal[1:]
	}
	q.mu.Unlock()
	return req, true
}

func (q *wsWriteQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.cond.Broadcast()
	q.mu.Unlock()
}

type wsClientConn struct {
	id      int
	manager *wsClientManager
	writer  *wsWriteQueue
	ctx     context.Context
	cancel  context.CancelFunc

	connMu sync.Mutex
	conn   net.Conn
	reader *bufio.Reader

	// writeMu serializes whole frames. A failure Close frame and the
	// writer goroutine must never interleave their bytes on the wire.
	writeMu sync.Mutex

	state         atomic.Int32
	closeSent     atomic.Bool
	closeReceived atomic.Bool
	finishOnce    sync.Once
	timerOnce     sync.Once
	closeTimer    *time.Timer

	mu              sync.Mutex
	closeCode       int
	closeReason     string
	compressed      bool
	inflater        *wsClientInflater
	inflateReset    bool
	fragmentOpcode  byte
	fragmenting     bool
	fragmentPayload []byte
	fragmentCount   int
	closeInfoSet    bool
}

type wsConnectOptions struct {
	URL       string      `json:"url"`
	Protocols []string    `json:"protocols"`
	Headers   [][2]string `json:"headers"`
}

func (m *wsClientManager) connect(perms *Permissions, raw string) (int, error) {
	var opts wsConnectOptions
	if err := json.Unmarshal([]byte(raw), &opts); err != nil {
		return 0, err
	}
	u, err := parseWhatwgURL(opts.URL, nil)
	if err != nil || (u.scheme != "ws" && u.scheme != "wss") {
		return 0, fmt.Errorf("websocket: invalid url")
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return 0, ErrAlreadyClosed
	}
	ctx, cancel := context.WithCancel(m.ctx)
	c := &wsClientConn{
		manager:     m,
		closeCode:   1005,
		closeReason: "",
		writer:      newWSWriteQueue(),
		ctx:         ctx,
		cancel:      cancel,
	}
	c.state.Store(wsClientStateConnecting)
	c.id = m.nextID
	m.nextID++
	m.conns[c.id] = c
	m.wg.Add(1)
	m.mu.Unlock()
	go func() {
		defer m.wg.Done()
		c.runHandshake(perms, u, opts)
	}()
	return c.id, nil
}

func (c *wsClientConn) setConn(conn net.Conn) bool {
	c.connMu.Lock()
	c.conn = conn
	canceled := c.ctx.Err() != nil
	c.connMu.Unlock()
	if canceled {
		conn.Close()
		return false
	}
	return true
}

func (c *wsClientConn) getConn() net.Conn {
	c.connMu.Lock()
	defer c.connMu.Unlock()
	return c.conn
}

func (c *wsClientConn) terminate() {
	if c.cancel != nil {
		c.cancel()
	}
	if c.writer != nil {
		c.writer.close()
	}
	c.connMu.Lock()
	conn := c.conn
	c.connMu.Unlock()
	if conn != nil {
		conn.Close()
	}
}

func (c *wsClientConn) finish() {
	c.finishOnce.Do(func() {
		c.state.Store(wsClientStateClosed)
		if c.closeTimer != nil {
			c.closeTimer.Stop()
		}
		c.terminate()
		received := c.closeReceived.Load()
		code := 1006
		reason := ""
		if received {
			c.mu.Lock()
			code, reason = c.closeCode, c.closeReason
			c.mu.Unlock()
		}
		c.manager.queueEvent(wsClientEvent{
			Kind: "close", ConnID: c.id, Code: code, Reason: reason,
			WasClean: c.closeSent.Load() && received, Error: !received,
		})
		// Remove only after the close event is visible. Otherwise the event
		// loop can observe a connection-less, event-less manager in the small
		// gap and stop before the final close task is delivered.
		c.manager.remove(c.id)
	})
}

// fail implements RFC 6455's failure handling for an established connection:
// send one Close frame with undici's code and reason, then drop the transport.
// The write uses the same frame mutex as the writer goroutine, so two frames
// cannot interleave. If another frame is stuck in the kernel, the connection
// is closed after a short grace period rather than keeping the reader stuck.
func (c *wsClientConn) fail(code int, reason string) {
	if c.state.Load() == wsClientStateOpen && c.closeSent.CompareAndSwap(false, true) {
		reasonBytes := []byte(reason)
		if len(reasonBytes) > 123 {
			reasonBytes = reasonBytes[:123]
			for len(reasonBytes) > 0 && !utf8.Valid(reasonBytes) {
				reasonBytes = reasonBytes[:len(reasonBytes)-1]
			}
		}
		payload := make([]byte, 2+len(reasonBytes))
		binary.BigEndian.PutUint16(payload, uint16(code))
		copy(payload[2:], reasonBytes)
		if conn := c.getConn(); conn != nil {
			drop := time.AfterFunc(wsClientFailWrite, func() { conn.Close() })
			c.writeMu.Lock()
			_ = conn.SetWriteDeadline(time.Now().Add(wsClientFailWrite))
			_ = writeWSClientFrame(conn, 8, payload, false)
			_ = conn.SetWriteDeadline(time.Time{})
			c.writeMu.Unlock()
			if drop.Stop() {
				conn.Close()
			}
		}
		c.writer.close()
	}
	c.finish()
}

func (c *wsClientConn) armCloseTimer() {
	c.timerOnce.Do(func() {
		c.closeTimer = time.AfterFunc(wsClientCloseWait, func() {
			if c.state.Load() != wsClientStateClosed {
				c.finish()
			}
		})
	})
}

func wsURLHostname(host string) string {
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		return strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	}
	return host
}

func writeWSByteString(dst *bytes.Buffer, value string) {
	// JavaScript's ByteString conversion has already rejected code points
	// above U+00FF. HTTP field bytes are those code points, not their UTF-8
	// encoding.
	for _, r := range value {
		dst.WriteByte(byte(r))
	}
}

func writeWSHeader(dst *bytes.Buffer, name, value string) {
	dst.WriteString(name)
	dst.WriteString(": ")
	writeWSByteString(dst, value)
	dst.WriteString("\r\n")
}

var wsHandshakeOwnedHeaders = map[string]bool{
	"connection":               true,
	"upgrade":                  true,
	"sec-websocket-key":        true,
	"sec-websocket-version":    true,
	"sec-websocket-protocol":   true,
	"sec-websocket-extensions": true,
}

// prepareWSHeaders combines duplicate fields as undici's client writes them:
// the first occurrence gives the position and the spelling of the name, and
// the values join in input order. The handshake-owned fields are the client's
// own and user values of them are ignored. A user Host field replaces the
// Host value instead of appearing a second time.
func prepareWSHeaders(input [][2]string) (headers [][2]string, hostOverride string, hasHost bool) {
	positions := make(map[string]int)
	for _, h := range input {
		lower := strings.ToLower(h[0])
		if wsHandshakeOwnedHeaders[lower] {
			continue
		}
		if lower == "host" {
			if !hasHost {
				hostOverride = h[1]
				hasHost = true
			} else {
				hostOverride += ", " + h[1]
			}
			continue
		}
		if at, ok := positions[lower]; ok {
			headers[at] = [2]string{headers[at][0], headers[at][1] + ", " + h[1]}
			continue
		}
		positions[lower] = len(headers)
		headers = append(headers, h)
	}
	return headers, hostOverride, hasHost
}

func hasWSHeader(headers [][2]string, name string) bool {
	for _, h := range headers {
		if strings.EqualFold(h[0], name) {
			return true
		}
	}
	return false
}

func (c *wsClientConn) runHandshake(perms *Permissions, u *webURL, opts wsConnectOptions) {
	failConnecting := func() {
		c.finish()
	}
	hostname := wsURLHostname(u.host)
	port := "80"
	if u.scheme == "wss" {
		port = "443"
	}
	if u.hasPort {
		port = fmt.Sprint(u.port)
	}
	// The connection is fetch's, whose main fetch fails for a bad port
	// before it connects.
	if u.hasPort && fetchPortBlocked("http", port) {
		failConnecting()
		return
	}
	address := net.JoinHostPort(hostname, port)
	if err := perms.CheckNet(address); err != nil {
		failConnecting()
		return
	}

	handshakeCtx, stopHandshake := context.WithTimeout(c.ctx, 30*time.Second)
	defer stopHandshake()
	dialer := &net.Dialer{}
	raw, err := dialer.DialContext(handshakeCtx, "tcp", address)
	if err != nil {
		failConnecting()
		return
	}
	if !c.setConn(raw) {
		failConnecting()
		return
	}
	conn := raw
	if u.scheme == "wss" {
		tlsConn := tls.Client(raw, &tls.Config{
			ServerName: hostname,
			NextProtos: []string{"http/1.1"},
			MinVersion: tls.VersionTLS12,
		})
		if err := tlsConn.HandshakeContext(handshakeCtx); err != nil {
			failConnecting()
			return
		}
		if !c.setConn(tlsConn) {
			tlsConn.Close()
			failConnecting()
			return
		}
		conn = tlsConn
	}
	if c.ctx.Err() != nil {
		failConnecting()
		return
	}
	br := bufio.NewReader(conn)
	c.reader = br

	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		failConnecting()
		return
	}
	key := base64.StdEncoding.EncodeToString(keyBytes)
	resource := u.serializedPath()
	if u.hasQuery {
		resource += "?" + u.query
	}
	host := u.host
	if u.hasPort {
		host = fmt.Sprintf("%s:%d", u.host, u.port)
	}
	userHeaders, hostOverride, hasHostOverride := prepareWSHeaders(opts.Headers)
	if hasHostOverride {
		host = hostOverride
	}

	var request bytes.Buffer
	fmt.Fprintf(&request, "GET %s HTTP/1.1\r\n", resource)
	writeWSHeader(&request, "host", host)
	writeWSHeader(&request, "connection", "upgrade")
	writeWSHeader(&request, "upgrade", "websocket")
	for _, h := range userHeaders {
		writeWSHeader(&request, h[0], h[1])
	}
	writeWSHeader(&request, "sec-websocket-key", key)
	writeWSHeader(&request, "sec-websocket-version", "13")
	if len(opts.Protocols) != 0 {
		writeWSHeader(&request, "sec-websocket-protocol", strings.Join(opts.Protocols, ", "))
	}
	writeWSHeader(&request, "sec-websocket-extensions", "permessage-deflate; client_max_window_bits")
	if u.includesCredentials() && !hasWSHeader(userHeaders, "authorization") {
		userpass := percentDecodeUTF8(u.username) + ":" + percentDecodeUTF8(u.password)
		writeWSHeader(&request, "authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(userpass)))
	}
	defaults := [][2]string{
		{"accept", "*/*"},
		{"accept-language", "*"},
		{"sec-fetch-mode", "websocket"},
		{"user-agent", userAgent},
		{"pragma", "no-cache"},
		{"cache-control", "no-cache"},
		{"accept-encoding", "gzip, deflate"},
	}
	for _, h := range defaults {
		if !hasWSHeader(userHeaders, h[0]) {
			writeWSHeader(&request, h[0], h[1])
		}
	}
	request.WriteString("\r\n")

	_ = conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	if _, err := conn.Write(request.Bytes()); err != nil {
		failConnecting()
		return
	}
	_ = conn.SetWriteDeadline(time.Time{})
	_ = conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		failConnecting()
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	if c.ctx.Err() != nil {
		failConnecting()
		return
	}

	failure, neg := validateWSHandshakeResponse(resp, key, opts.Protocols)
	if failure != "" {
		failConnecting()
		return
	}
	c.compressed = neg.enabled
	if neg.enabled {
		c.inflateReset = neg.serverNoContextTakeover
		c.inflater = newWSClientInflater(neg.serverMaxWindowBits)
	}

	c.state.Store(wsClientStateOpen)
	c.manager.queueEvent(wsClientEvent{
		Kind: "open", ConnID: c.id, Protocol: wsResponseHeader(resp.Header, "sec-websocket-protocol"), Extensions: wsResponseHeader(resp.Header, "sec-websocket-extensions"),
	})
	if !c.manager.beginLoops(c) {
		c.finish()
	}
}

func wsResponseHeader(h http.Header, name string) string {
	values := h.Values(name)
	if len(values) == 0 {
		return ""
	}
	return strings.Join(values, ", ")
}

// validateWSHandshakeResponse checks the response in the order undici's
// processResponse does. The reason is diagnostic inside Go; the JavaScript
// error event deliberately carries node's empty message.
func validateWSHandshakeResponse(resp *http.Response, key string, protocols []string) (string, wsExtensionNegotiation) {
	if resp.StatusCode != 101 {
		return "Received network error or non-101 status code.", wsExtensionNegotiation{}
	}
	if len(protocols) != 0 && wsResponseHeader(resp.Header, "sec-websocket-protocol") == "" {
		return "Server did not respond with sent protocols.", wsExtensionNegotiation{}
	}
	if !strings.EqualFold(strings.TrimSpace(wsResponseHeader(resp.Header, "upgrade")), "websocket") {
		return "Server did not set Upgrade header to \"websocket\".", wsExtensionNegotiation{}
	}
	if !headerContains(resp.Header, "Connection", "upgrade") {
		return "Server did not set Connection header to \"upgrade\".", wsExtensionNegotiation{}
	}
	if strings.TrimSpace(wsResponseHeader(resp.Header, "sec-websocket-accept")) != computeAcceptKey(key) {
		return "Incorrect hash received in Sec-WebSocket-Accept header.", wsExtensionNegotiation{}
	}
	neg, err := negotiateWSExtensions(wsResponseHeader(resp.Header, "sec-websocket-extensions"))
	if err != nil {
		return "Sec-WebSocket-Extensions header does not match.", wsExtensionNegotiation{}
	}
	protocol := wsResponseHeader(resp.Header, "sec-websocket-protocol")
	if protocol != "" {
		offered := false
		for _, p := range protocols {
			if p == protocol {
				offered = true
				break
			}
		}
		if !offered {
			return "Protocol was not set in the opening handshake.", wsExtensionNegotiation{}
		}
	}
	return "", neg
}

type wsExtensionNegotiation struct {
	enabled                 bool
	serverNoContextTakeover bool
	serverMaxWindowBits     int
}

func validWSWindowBits(value string) bool {
	if value == "" || (len(value) > 1 && value[0] == '0') {
		return false
	}
	n := 0
	for _, c := range value {
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
	}
	return n >= 8 && n <= 15
}

// negotiateWSExtensions applies RFC 7692's response grammar strictly. The
// offer was permessage-deflate with a valueless client_max_window_bits, so an
// unknown extension or parameter, a duplicate, a valueless window-bits field
// in the response, or a value outside 8..15 fails the connection.
func negotiateWSExtensions(header string) (wsExtensionNegotiation, error) {
	var out wsExtensionNegotiation
	if strings.TrimSpace(header) == "" {
		return out, nil
	}
	for _, extPart := range strings.Split(header, ",") {
		pieces := strings.Split(extPart, ";")
		if strings.TrimSpace(pieces[0]) != "permessage-deflate" {
			return out, fmt.Errorf("unsupported websocket extension")
		}
		if out.enabled {
			return out, fmt.Errorf("duplicate websocket extension")
		}
		out.enabled = true
		out.serverMaxWindowBits = 15
		seen := map[string]bool{}
		for _, piece := range pieces[1:] {
			piece = strings.TrimSpace(piece)
			if piece == "" {
				return out, fmt.Errorf("empty permessage-deflate parameter")
			}
			name, value, hasValue := strings.Cut(piece, "=")
			name = strings.TrimSpace(name)
			value = strings.Trim(strings.TrimSpace(value), "\"")
			if seen[name] {
				return out, fmt.Errorf("duplicate permessage-deflate parameter")
			}
			seen[name] = true
			switch name {
			case "server_no_context_takeover":
				if hasValue {
					return out, fmt.Errorf("server_no_context_takeover has a value")
				}
				out.serverNoContextTakeover = true
			case "client_no_context_takeover":
				if hasValue {
					return out, fmt.Errorf("client_no_context_takeover has a value")
				}
			case "server_max_window_bits":
				if !hasValue || !validWSWindowBits(value) {
					return out, fmt.Errorf("invalid server_max_window_bits")
				}
				fmt.Sscanf(value, "%d", &out.serverMaxWindowBits)
			case "client_max_window_bits":
				if !hasValue || !validWSWindowBits(value) {
					return out, fmt.Errorf("invalid client_max_window_bits")
				}
			default:
				return out, fmt.Errorf("unknown permessage-deflate parameter")
			}
		}
	}
	return out, nil
}

func (c *wsClientConn) writeFrame(opcode byte, payload []byte, rsv1 bool) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return writeWSClientFrame(c.getConn(), opcode, payload, rsv1)
}

func (c *wsClientConn) writeLoop() {
	for {
		req, ok := c.writer.pop()
		if !ok {
			return
		}
		if err := c.writeFrame(req.opcode, req.payload, false); err != nil {
			c.finish()
			return
		}
		if req.amount != 0 {
			c.manager.queueEvent(wsClientEvent{Kind: "written", ConnID: c.id, Amount: req.amount})
		}
	}
}

// writeWSClientFrame writes one client frame. Every frame a client sends is
// masked, with a fresh crypto/rand masking key as RFC 6455 requires. undici
// does not compress outgoing messages even when permessage-deflate was
// negotiated, so RSV1 is never set here.
func writeWSClientFrame(w io.Writer, opcode byte, payload []byte, rsv1 bool) error {
	if w == nil {
		return fmt.Errorf("websocket: connection closed")
	}
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	head := make([]byte, 0, 14)
	first := byte(0x80) | opcode
	if rsv1 {
		first |= 0x40
	}
	head = append(head, first)
	n := len(payload)
	switch {
	case n <= 125:
		head = append(head, 0x80|byte(n))
	case n <= 65535:
		head = append(head, 0x80|126, byte(n>>8), byte(n))
	default:
		head = append(head, 0x80|127)
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		head = append(head, ext[:]...)
	}
	head = append(head, mask[:]...)
	if _, err := w.Write(head); err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	masked := make([]byte, n)
	for i, b := range payload {
		masked[i] = b ^ mask[i&3]
	}
	_, err := w.Write(masked)
	return err
}

func (c *wsClientConn) readLoop() {
	discard := make([]byte, 4096)
	for {
		// undici's parser stops after a Close frame. The socket stays open
		// because RFC 6455 lets the server close the TCP connection first;
		// bytes after the Close frame are discarded while the client waits.
		if c.closeReceived.Load() {
			if _, err := c.reader.Read(discard); err != nil {
				c.finish()
				return
			}
			continue
		}
		frame, err := c.readFrame()
		if err != nil {
			if protocolErr, ok := err.(errWSProtocol); ok {
				c.fail(protocolErr.code, protocolErr.reason)
				return
			}
			if c.state.Load() != wsClientStateClosed {
				c.finish()
			}
			return
		}
		if !c.handleFrame(frame) {
			return
		}
	}
}

type wsClientFrame struct {
	fin     bool
	rsv1    bool
	opcode  byte
	payload []byte
}

func (c *wsClientConn) readFrame() (wsClientFrame, error) {
	var out wsClientFrame
	header := make([]byte, 2)
	if _, err := io.ReadFull(c.reader, header); err != nil {
		return out, err
	}
	out.fin = header[0]&0x80 != 0
	out.rsv1 = header[0]&0x40 != 0
	rsv2, rsv3 := header[0]&0x20 != 0, header[0]&0x10 != 0
	out.opcode = header[0] & 0x0f
	masked := header[1]&0x80 != 0
	lengthIndicator := uint64(header[1] & 0x7f)
	fragmented := !out.fin && out.opcode != 0

	// undici validates the frame's fixed header before reading the extended
	// length. Keep both its order and its failure strings: the reason goes
	// into the failure Close frame and is observable by the server.
	switch out.opcode {
	case 0, 1, 2, 8, 9, 10:
	default:
		return out, errWSProtocol{1002, "Invalid opcode received"}
	}
	if masked {
		return out, errWSProtocol{1002, "Frame cannot be masked"}
	}
	if out.rsv1 && !c.compressed {
		return out, errWSProtocol{1002, "Expected RSV1 to be clear."}
	}
	if rsv2 || rsv3 {
		return out, errWSProtocol{1002, "RSV1, RSV2, RSV3 must be clear"}
	}
	if fragmented && out.opcode != 1 && out.opcode != 2 {
		return out, errWSProtocol{1002, "Invalid frame type was fragmented."}
	}
	if (out.opcode == 1 || out.opcode == 2) && c.fragmenting {
		return out, errWSProtocol{1002, "Expected continuation frame"}
	}
	control := out.opcode >= 8
	if control && (lengthIndicator > 125 || fragmented) {
		return out, errWSProtocol{1002, "Control frame either too large or fragmented"}
	}
	if out.opcode == 0 && !c.fragmenting {
		return out, errWSProtocol{1002, "Unexpected continuation frame"}
	}

	length := lengthIndicator
	if lengthIndicator == 126 {
		ext := make([]byte, 2)
		if _, err := io.ReadFull(c.reader, ext); err != nil {
			return out, err
		}
		length = uint64(binary.BigEndian.Uint16(ext))
	} else if lengthIndicator == 127 {
		ext := make([]byte, 8)
		if _, err := io.ReadFull(c.reader, ext); err != nil {
			return out, err
		}
		length = binary.BigEndian.Uint64(ext)
		if length > (1<<31)-1 {
			return out, errWSProtocol{1009, "Received payload length > 2^31 bytes."}
		}
	}
	if !control && length+uint64(len(c.fragmentPayload)) > wsClientMaxPayload {
		return out, errWSProtocol{1009, "Payload size exceeds maximum allowed size"}
	}
	out.payload = make([]byte, int(length))
	if length != 0 {
		if _, err := io.ReadFull(c.reader, out.payload); err != nil {
			return out, err
		}
	}
	return out, nil
}

type errWSProtocol struct {
	code   int
	reason string
}

func (e errWSProtocol) Error() string { return e.reason }

func (c *wsClientConn) handleFrame(frame wsClientFrame) bool {
	switch frame.opcode {
	case 9: // Ping
		if !c.closeReceived.Load() {
			c.writer.push(wsWriteRequest{opcode: 10, payload: append([]byte(nil), frame.payload...), control: true})
		}
		return true
	case 10: // Pong
		return true
	case 8: // Close
		return c.handleCloseFrame(frame.payload)
	case 1, 2:
		if frame.fin {
			return c.deliverMessage(frame.opcode, frame.payload, frame.rsv1)
		}
		c.fragmenting = true
		c.fragmentOpcode = frame.opcode
		c.fragmentPayload = append([]byte(nil), frame.payload...)
		c.fragmentCount = 1
		if frame.rsv1 {
			// The RSV1 bit belongs to the first fragment of a compressed
			// message. It is remembered in the high bit of fragmentOpcode.
			c.fragmentOpcode |= 0x80
		}
		return true
	case 0:
		if frame.rsv1 {
			c.fail(1002, "Expected RSV1 to be clear.")
			return false
		}
		c.fragmentCount++
		if c.fragmentCount > wsClientMaxMessages {
			c.fail(1008, "Too many message fragments")
			return false
		}
		if len(c.fragmentPayload)+len(frame.payload) > wsClientMaxPayload {
			c.fail(1009, "Payload size exceeds maximum allowed size")
			return false
		}
		c.fragmentPayload = append(c.fragmentPayload, frame.payload...)
		if !frame.fin {
			return true
		}
		opcode := c.fragmentOpcode & 0x7f
		compressed := c.fragmentOpcode&0x80 != 0
		payload := c.fragmentPayload
		c.fragmenting = false
		c.fragmentOpcode = 0
		c.fragmentPayload = nil
		c.fragmentCount = 0
		return c.deliverMessage(opcode, payload, compressed)
	}
	return true
}

func (c *wsClientConn) deliverMessage(opcode byte, payload []byte, compressed bool) bool {
	if compressed {
		if c.inflater == nil {
			c.fail(1002, "Expected RSV1 to be clear.")
			return false
		}
		inflated, err := c.inflater.decompress(payload, c.inflateReset)
		if err != nil {
			c.fail(1007, err.Error())
			return false
		}
		if len(inflated) > wsClientMaxPayload {
			c.fail(1009, "Payload size exceeds maximum allowed size")
			return false
		}
		payload = inflated
	}
	if opcode == 1 && !utf8.Valid(payload) {
		c.fail(1007, "Received invalid UTF-8 in text frame.")
		return false
	}
	if c.state.Load() != wsClientStateOpen {
		return true
	}
	pid := c.manager.payloads.add(append([]byte(nil), payload...))
	c.manager.queueEvent(wsClientEvent{Kind: "message", ConnID: c.id, PayloadID: pid, Binary: opcode == 2})
	return true
}

func (c *wsClientConn) handleCloseFrame(payload []byte) bool {
	if len(payload) == 1 {
		c.fail(1002, "Received close frame with a 1-byte body.")
		return false
	}
	code := 1005
	reasonBytes := []byte(nil)
	if len(payload) >= 2 {
		wireCode := int(binary.BigEndian.Uint16(payload[:2]))
		if !validWSCloseCode(wireCode) {
			c.fail(1002, "Invalid status code")
			return false
		}
		code = wireCode
		reasonBytes = payload[2:]
	}
	// UTF-8 decode without BOM keeps a leading byte order mark as U+FEFF.
	if !utf8.Valid(reasonBytes) {
		c.fail(1007, "Invalid UTF-8")
		return false
	}
	reason := string(reasonBytes)
	c.mu.Lock()
	if !c.closeInfoSet {
		c.closeInfoSet = true
		c.closeCode = code
		c.closeReason = reason
	}
	c.mu.Unlock()
	c.closeReceived.Store(true)
	if c.state.Load() == wsClientStateOpen {
		c.state.Store(wsClientStateClosing)
		c.manager.queueEvent(wsClientEvent{Kind: "closing", ConnID: c.id})
	}
	c.armCloseTimer()
	if c.closeSent.CompareAndSwap(false, true) {
		body := []byte(nil)
		if code != 1005 {
			body = make([]byte, 2)
			binary.BigEndian.PutUint16(body, uint16(code))
		}
		c.writer.push(wsWriteRequest{opcode: 8, payload: body, control: true})
	}
	return true
}

func validWSCloseCode(code int) bool {
	if code >= 1000 && code < 1015 {
		return code != 1004 && code != 1005 && code != 1006
	}
	return code >= 3000 && code <= 4999
}

func (c *wsClientConn) send(payload []byte, binaryData bool) error {
	if c.state.Load() != wsClientStateOpen || c.closeSent.Load() || c.closeReceived.Load() {
		return nil
	}
	opcode := byte(1)
	if binaryData {
		opcode = 2
	}
	c.writer.push(wsWriteRequest{opcode: opcode, payload: append([]byte(nil), payload...), amount: len(payload)})
	return nil
}

func (c *wsClientConn) close(code int, reason string, hasCode bool) {
	oldState := int32(wsClientStateConnecting)
	for {
		state := c.state.Load()
		if state == wsClientStateClosing || state == wsClientStateClosed {
			return
		}
		if c.state.CompareAndSwap(state, wsClientStateClosing) {
			oldState = state
			break
		}
	}
	if oldState == wsClientStateConnecting || c.getConn() == nil {
		c.terminate()
		c.finish()
		return
	}
	if !c.closeReceived.Load() && c.closeSent.CompareAndSwap(false, true) {
		body := []byte(nil)
		if hasCode || reason != "" {
			if !hasCode {
				code = 1000
			}
			body = make([]byte, 2+len([]byte(reason)))
			binary.BigEndian.PutUint16(body, uint16(code))
			copy(body[2:], reason)
		}
		c.writer.push(wsWriteRequest{opcode: 8, payload: body})
	}
	c.armCloseTimer()
	c.manager.queueEvent(wsClientEvent{Kind: "closing", ConnID: c.id})
}

// --- permessage-deflate input, over the repository's zlib translation ---
// undici decompresses compressed server messages but never compresses its
// outgoing frames, so there is intentionally no deflater here.

type wsClientInflater struct {
	mu         sync.Mutex
	stream     zlib.Stream
	windowBits int
	ready      bool
}

func newWSClientInflater(windowBits int) *wsClientInflater {
	if windowBits < 8 || windowBits > 15 {
		windowBits = 15
	}
	return &wsClientInflater{windowBits: windowBits}
}

func (d *wsClientInflater) init() error {
	if d.ready {
		return nil
	}
	if ret := d.stream.InflateInit2(-d.windowBits); ret != zlib.OK {
		return fmt.Errorf("inflate init failed")
	}
	d.ready = true
	return nil
}

// decompress inflates one whole compressed message. Context takeover means
// the next message continues the same raw DEFLATE stream, so the stream is
// left initialized; without it every message gets a fresh stream.
func (d *wsClientInflater) decompress(data []byte, reset bool) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if reset {
		d.stream.InflateEnd()
		d.ready = false
	}
	if err := d.init(); err != nil {
		return nil, err
	}
	input := make([]byte, 0, len(data)+4)
	input = append(input, data...)
	input = append(input, wsDeflateTail...)
	d.stream.In = input
	var out bytes.Buffer
	for {
		buf := make([]byte, 32<<10)
		d.stream.Out = buf
		ret := d.stream.Inflate(zlib.SyncFlush)
		written := len(buf) - len(d.stream.Out)
		if written != 0 {
			out.Write(buf[:written])
			if out.Len() > wsClientMaxPayload {
				return nil, fmt.Errorf("Payload size exceeds maximum allowed size")
			}
		}
		if ret == zlib.DataError || ret == zlib.MemError || ret == zlib.StreamError {
			if d.stream.Msg != "" {
				return nil, fmt.Errorf("%s", d.stream.Msg)
			}
			return nil, fmt.Errorf("invalid compressed data")
		}
		if len(d.stream.In) == 0 {
			break
		}
		if written == 0 {
			return nil, fmt.Errorf("invalid compressed data")
		}
	}
	return out.Bytes(), nil
}

// --- Runtime integration and JavaScript API ---

func (r *Runtime) installWebSocketClient() error {
	m := newWSClientManager(r.bytePayloads)
	m.wakeFn = r.Wake
	r.wsClientMgr = m

	if err := r.registerFuncLocked("__go_wsclient_connect", func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("websocket: connect options required")
		}
		raw, _ := args[0].(string)
		id, err := m.connect(r.perms, raw)
		return float64(id), err
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_wsclient_send", func(args []any) (any, error) {
		if len(args) < 3 {
			return nil, fmt.Errorf("websocket: send arguments required")
		}
		id := int(goFuncIntArg(args, 0))
		m.mu.Lock()
		c := m.conns[id]
		m.mu.Unlock()
		if c == nil {
			return nil, nil
		}
		binaryData, _ := args[2].(bool)
		var payload []byte
		switch v := args[1].(type) {
		case string:
			payload = []byte(v)
		case []byte:
			payload = v
		}
		return nil, c.send(payload, binaryData)
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_wsclient_close", func(args []any) (any, error) {
		if len(args) < 3 {
			return nil, fmt.Errorf("websocket: close arguments required")
		}
		id := goFuncIntArg(args, 0)
		m.mu.Lock()
		c := m.conns[id]
		m.mu.Unlock()
		if c == nil {
			return nil, nil
		}
		reason, _ := args[2].(string)
		c.close(goFuncIntArg(args, 1), reason, goFuncBoolArg(args, 3))
		return nil, nil
	}); err != nil {
		return err
	}
	// Binary payloads use the runtime-wide bytePayloadStore. NodeCompat has
	// normally put bytePayloadTake on __ramuneUtil already; a fetch-only
	// runtime has not, so this temporary native lets the script install the
	// same bridge there and then removes the global.
	if err := r.registerFuncLocked("__go_byte_payload_take", func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("byte payload: id required")
		}
		return r.bytePayloads.take(goFuncIntArg(args, 0)), nil
	}); err != nil {
		return err
	}
	return r.execLocked(webSocketClientJSSource())
}

func webSocketClientJSSource() string {
	return `
(function() {
'use strict';
if (typeof globalThis.WebSocket !== 'undefined' && typeof globalThis.CloseEvent !== 'undefined') return;
var web = globalThis.__webEvents;
var internal = globalThis.__ramuneWebInternal;
if (!web || !internal || typeof internal.parseURL !== 'function') throw new Error('web events and URL must be installed before WebSocket');
var bytePayloadTake = globalThis.__ramuneUtil && globalThis.__ramuneUtil.bytePayloadTake;
if (!bytePayloadTake) {
	bytePayloadTake = globalThis.__go_byte_payload_take;
	if (globalThis.__ramuneUtil && bytePayloadTake) {
		Object.defineProperty(globalThis.__ramuneUtil, 'bytePayloadTake', {
			__proto__: null, value: bytePayloadTake, writable: false, enumerable: false, configurable: false
		});
	}
}
delete globalThis.__go_byte_payload_take;
var defineGlobal = web.defineGlobal;
var defineAccessor = web.defineAccessor;
var defineMethod = web.defineMethod;
var defineToStringTag = web.defineToStringTag;
var setLength = web.setLength;
var dictionaryObject = web.dictionaryObject;
var webIDLString = web.webIDLString;
var hasOwn = Object.prototype.hasOwnProperty;
var objectDefineProperty = Object.defineProperty;
var textEncoder = new TextEncoder();
var utf8Encode = TextEncoder.prototype.encode;
var utf8Decoder = new TextDecoder('utf-8');
var utf8Decode = TextDecoder.prototype.decode;
var callFunction = Function.prototype.call.bind(Function.prototype.call);
var promiseThen = Promise.prototype.then;
var promiseResolve = Promise.resolve.bind(Promise);

function usvString(value) {
	var s = webIDLString(value), out = '', changed = false, i;
	for (i = 0; i < s.length; i++) {
		var c = s.charCodeAt(i);
		if (c >= 0xD800 && c <= 0xDBFF && i + 1 < s.length) {
			var d = s.charCodeAt(i + 1);
			if (d >= 0xDC00 && d <= 0xDFFF) { i++; continue; }
		}
		if (c >= 0xD800 && c <= 0xDFFF) changed = true;
	}
	if (!changed) return s;
	for (i = 0; i < s.length; i++) {
		c = s.charCodeAt(i);
		if (c >= 0xD800 && c <= 0xDBFF && i + 1 < s.length) {
			var d2 = s.charCodeAt(i + 1);
			if (d2 >= 0xDC00 && d2 <= 0xDFFF) {
				out += s.charAt(i) + s.charAt(i + 1);
				i++;
				continue;
			}
		}
		out += c >= 0xD800 && c <= 0xDFFF ? '\ufffd' : s.charAt(i);
	}
	return out;
}
function utf8Length(s) { return callFunction(utf8Encode, textEncoder, s).length; }
function domException(message, name) { return new DOMException(message, name); }
function syntaxError(message) { return domException(message, 'SyntaxError'); }

// --- CloseEvent ---

var closeEventStates = new WeakMap();
function closeEventStateOf(object) {
	var state = closeEventStates.get(object);
	if (!state) throw new TypeError('CloseEvent attribute getter called on an incompatible object');
	return state;
}
function unsignedShort(value) {
	var n = +value;
	if (n !== n || n === Infinity || n === -Infinity) return 0;
	n = n < 0 ? Math.ceil(n) : Math.floor(n);
	n = n % 65536;
	return n < 0 ? n + 65536 : n;
}
class CloseEvent extends Event {
	constructor(type, eventInitDict) {
		if (arguments.length === 0) throw new TypeError('CloseEvent constructor: 1 argument required, but 0 found.');
		super(webIDLString(type), eventInitDict);
		var init = dictionaryObject(eventInitDict);
		// Event's constructor has read the inherited EventInit members. The
		// members CloseEventInit adds are then read in Web IDL order.
		var code = 0, reason = '', wasClean = false;
		if (init !== null) {
			var codeValue = init.code;
			if (codeValue !== undefined) code = unsignedShort(codeValue);
			var reasonValue = init.reason;
			if (reasonValue !== undefined) reason = usvString(reasonValue);
			var cleanValue = init.wasClean;
			if (cleanValue !== undefined) wasClean = !!cleanValue;
		}
		closeEventStates.set(this, { wasClean: wasClean, code: code, reason: reason });
	}
	get wasClean() { return closeEventStateOf(this).wasClean; }
	get code() { return closeEventStateOf(this).code; }
	get reason() { return closeEventStateOf(this).reason; }
}
setLength(CloseEvent, 1);
defineToStringTag(CloseEvent.prototype, 'CloseEvent');
objectDefineProperty(CloseEvent.prototype, 'constructor', {
	value: CloseEvent, writable: true, enumerable: false, configurable: true
});
['wasClean', 'code', 'reason'].forEach(function(name) {
	defineAccessor(CloseEvent.prototype, name, Object.getOwnPropertyDescriptor(CloseEvent.prototype, name).get);
});
defineGlobal('CloseEvent', CloseEvent);

// --- constructor conversion helpers ---

function isValidSubprotocol(protocol) {
	if (protocol.length === 0) return false;
	for (var i = 0; i < protocol.length; i++) {
		var code = protocol.charCodeAt(i);
		if (code < 0x21 || code > 0x7e || code === 0x22 || code === 0x28 || code === 0x29 ||
			code === 0x2c || code === 0x2f || code === 0x3a || code === 0x3b || code === 0x3c ||
			code === 0x3d || code === 0x3e || code === 0x3f || code === 0x40 || code === 0x5b ||
			code === 0x5c || code === 0x5d || code === 0x7b || code === 0x7d) return false;
	}
	return true;
}
function domString(value) { return webIDLString(value); }
function sequenceOfStrings(value) {
	if (value === null || (typeof value !== 'object' && typeof value !== 'function')) {
		throw new TypeError('The provided value is not a sequence');
	}
	var method = value[Symbol.iterator];
	if (typeof method !== 'function') throw new TypeError('The provided value is not iterable');
	var iterator = method.call(value), out = [];
	while (true) {
		var step = iterator.next();
		if (step === null || typeof step !== 'object') throw new TypeError('Invalid iterator result');
		if (step.done) break;
		out.push(domString(step.value));
	}
	return out;
}
function convertProtocolList(value) {
	if (value === undefined) return [];
	if ((typeof value === 'object' && value !== null) || typeof value === 'function') {
		var method = value[Symbol.iterator];
		if (method !== undefined && method !== null) return sequenceOfStrings(value);
	}
	return [domString(value)];
}
function convertOptions(value) {
	if (value === undefined) return { protocols: [], headers: null };
	if ((typeof value === 'object' && value !== null) || typeof value === 'function') {
		var method = value[Symbol.iterator];
		if (method === undefined || method === null) {
			var protocols = value.protocols === undefined ? [] : convertProtocolList(value.protocols);
			return { protocols: protocols, headers: value.headers === undefined || value.headers === null ? null : value.headers };
		}
	}
	return { protocols: convertProtocolList(value), headers: null };
}
function byteString(value) {
	var s = '' + value;
	for (var i = 0; i < s.length; i++) {
		if (s.charCodeAt(i) > 0xff) throw new TypeError('Cannot convert argument to a ByteString because the character at index ' + i + ' has a value of ' + s.charCodeAt(i) + ' which is greater than 255.');
	}
	return s;
}
function validHeaderNameChar(c) {
	return (c >= 48 && c <= 57) || (c >= 65 && c <= 90) || (c >= 97 && c <= 122) ||
		c === 33 || c === 35 || c === 36 || c === 37 || c === 38 || c === 39 || c === 42 ||
		c === 43 || c === 45 || c === 46 || c === 94 || c === 95 || c === 96 || c === 124 || c === 126;
}
function validateHeaderName(value) {
	if (value.length === 0) throw new TypeError('Headers.append: \"' + value + '\" is an invalid header name.');
	for (var i = 0; i < value.length; i++) {
		if (!validHeaderNameChar(value.charCodeAt(i))) throw new TypeError('Headers.append: \"' + value + '\" is an invalid header name.');
	}
}
function normalizeHeaderValue(value) {
	var start = 0, end = value.length;
	while (start < end) {
		var c = value.charCodeAt(start);
		if (c !== 9 && c !== 10 && c !== 13 && c !== 32) break;
		start++;
	}
	while (end > start) {
		var e = value.charCodeAt(end - 1);
		if (e !== 9 && e !== 10 && e !== 13 && e !== 32) break;
		end--;
	}
	value = value.slice(start, end);
	for (var i = 0; i < value.length; i++) {
		var c = value.charCodeAt(i);
		if (c === 0 || c === 10 || c === 13) throw new TypeError('Headers.append: \"' + value + '\" is an invalid header value.');
	}
	return value;
}
function iterateHeaderSequence(object, method, each) {
	var iterator = callFunction(method, object);
	if (iterator === null || (typeof iterator !== 'object' && typeof iterator !== 'function')) throw new TypeError('The iterator is not an object');
	var next = iterator.next;
	while (true) {
		var result = callFunction(next, iterator);
		if (result === null || (typeof result !== 'object' && typeof result !== 'function')) throw new TypeError('The iterator result is not an object');
		if (result.done) return;
		each(result.value);
	}
}
function byteStringSequence(value) {
	if (value === null || (typeof value !== 'object' && typeof value !== 'function')) throw new TypeError('A HeadersInit entry is not a sequence');
	var method = value[Symbol.iterator];
	if (typeof method !== 'function') throw new TypeError('A HeadersInit entry is not iterable');
	var out = [];
	iterateHeaderSequence(value, method, function(item) { out.push(byteString(item)); });
	return out;
}
// new Headers(init) validates with these same conversions, but its iteration
// protocol only exposes lowercase names sorted by name. The wire request needs
// the input order and spelling, so collect them while applying the same rules.
function headerPairs(init) {
	if (init === null || init === undefined) return [];
	if (init === null || (typeof init !== 'object' && typeof init !== 'function')) throw new TypeError('Headers constructor: Argument 1 could not be converted to one of: sequence<sequence<ByteString>>, record<ByteString, ByteString>.');
	var list = [], sequence = false;
	var iteratorMethod = init[Symbol.iterator];
	if (iteratorMethod !== undefined && iteratorMethod !== null) {
		if (typeof iteratorMethod !== 'function') throw new TypeError('The HeadersInit iterator is not callable');
		sequence = true;
		iterateHeaderSequence(init, iteratorMethod, function(entry) { list.push(byteStringSequence(entry)); });
	} else {
		var keys = Reflect.ownKeys(init);
		for (var i = 0; i < keys.length; i++) {
			var key = keys[i], desc = Reflect.getOwnPropertyDescriptor(init, key);
			if (desc === undefined || !desc.enumerable) continue;
			list.push([byteString(key), byteString(init[key])]);
		}
	}
	var out = [];
	for (var j = 0; j < list.length; j++) {
		if (sequence && list[j].length !== 2) throw new TypeError('Headers constructor: expected name/value pair to be length 2, found ' + list[j].length + '.');
		validateHeaderName(list[j][0]);
		out.push([list[j][0], normalizeHeaderValue(list[j][1])]);
	}
	return out;
}
function websocketURL(input) {
	var creation = typeof internal.creationURL === 'function' ? internal.creationURL() : null;
	var base = creation === null ? null : creation.href;
	var record = internal.parseURL(input, base);
	if (record === null) throw syntaxError('TypeError: Invalid URL');
	if (record.scheme === 'http') record = internal.parseURL('ws' + record.href.substring(4), null);
	else if (record.scheme === 'https') record = internal.parseURL('wss' + record.href.substring(5), null);
	if (record === null) throw syntaxError('TypeError: Invalid URL');
	if (record.scheme !== 'ws' && record.scheme !== 'wss') throw syntaxError('expected a ws: or wss: url');
	if (record.fragment !== null) throw syntaxError('hash');
	return record;
}
function clampedUnsignedShort(value) {
	var n = +value;
	if (n !== n) n = 0;
	n = n < 0 ? 0 : n > 65535 ? 65535 : n;
	var floor = Math.floor(n), diff = n - floor;
	if (diff > 0.5) floor++;
	else if (diff === 0.5 && floor % 2 !== 0) floor++;
	return floor;
}

// --- WebSocket ---

var states = new WeakMap();
var socketsByID = new Map();
var wsTaskSource = web.createTaskSource();
function illegalInvocation() {
	var err = new TypeError('Illegal invocation');
	err.code = 'ERR_INVALID_THIS';
	return err;
}
function stateOf(object) {
	var state = states.get(object);
	if (!state) throw illegalInvocation();
	return state;
}
function brand(object) { return stateOf(object); }
var arrayBufferByteLength = Object.getOwnPropertyDescriptor(ArrayBuffer.prototype, 'byteLength').get;
var typedArrayPrototype = Object.getPrototypeOf(Uint8Array.prototype);
var typedArrayName = Object.getOwnPropertyDescriptor(typedArrayPrototype, Symbol.toStringTag).get;
var typedArrayBuffer = Object.getOwnPropertyDescriptor(typedArrayPrototype, 'buffer').get;
var typedArrayByteOffset = Object.getOwnPropertyDescriptor(typedArrayPrototype, 'byteOffset').get;
var typedArrayByteLength = Object.getOwnPropertyDescriptor(typedArrayPrototype, 'byteLength').get;
var dataViewBuffer = Object.getOwnPropertyDescriptor(DataView.prototype, 'buffer').get;
var dataViewByteOffset = Object.getOwnPropertyDescriptor(DataView.prototype, 'byteOffset').get;
var dataViewByteLength = Object.getOwnPropertyDescriptor(DataView.prototype, 'byteLength').get;
var arrayBufferIsView = ArrayBuffer.isView;
function isSharedBuffer(value) {
	return typeof internal.isSharedArrayBuffer === 'function' && internal.isSharedArrayBuffer(value);
}
function isPlainArrayBuffer(value) {
	try { callFunction(arrayBufferByteLength, value); } catch (notBuffer) { return false; }
	return !isSharedBuffer(value);
}
function viewedBuffer(view) {
	return callFunction(typedArrayName, view) !== undefined ? callFunction(typedArrayBuffer, view) : callFunction(dataViewBuffer, view);
}
// BufferSource without [AllowShared]: an ArrayBuffer or a view on one. A
// SharedArrayBuffer itself is not one and falls through to USVString in the
// union; a view on one is a buffer-view type of the wrong kind, so the union
// conversion throws rather than stringifying it.
function bufferSourceKind(value) {
	if (isPlainArrayBuffer(value)) return 'buffer';
	if (arrayBufferIsView(value)) {
		var buffer = viewedBuffer(value);
		if (isSharedBuffer(buffer)) return 'shared-view';
		if (isPlainArrayBuffer(buffer)) return 'view';
	}
	return null;
}
function copyBufferSource(value, kind) {
	var view;
	if (kind === 'buffer') {
		var length = callFunction(arrayBufferByteLength, value);
		view = length === 0 ? new Uint8Array(0) : new Uint8Array(value, 0, length);
	} else if (callFunction(typedArrayName, value) !== undefined) {
		length = callFunction(typedArrayByteLength, value);
		view = length === 0 ? new Uint8Array(0) : new Uint8Array(callFunction(typedArrayBuffer, value), callFunction(typedArrayByteOffset, value), length);
	} else {
		var offset, byteLength;
		try {
			offset = callFunction(dataViewByteOffset, value);
			byteLength = callFunction(dataViewByteLength, value);
		} catch (outOfBounds) {
			return new Uint8Array(0);
		}
		view = byteLength === 0 ? new Uint8Array(0) : new Uint8Array(callFunction(dataViewBuffer, value), offset, byteLength);
	}
	return view.slice();
}
function isBlobValue(value) {
	return typeof internal.isBlob === 'function' && internal.isBlob(value);
}

class WebSocket extends EventTarget {
	constructor(url, protocols) {
		super();
		if (arguments.length === 0) throw new TypeError('WebSocket constructor: 1 argument required, but 0 found.');
		var input = usvString(url);
		var options = convertOptions(protocols);
		var record = websocketURL(input);
		protocols = options.protocols;
		var seen = new Set();
		for (var i = 0; i < protocols.length; i++) {
			var lower = protocols[i].toLowerCase();
			if (seen.has(lower) || !isValidSubprotocol(protocols[i])) {
				throw syntaxError('Invalid Sec-WebSocket-Protocol value');
			}
			seen.add(lower);
		}
		var state = {
			object: this,
			id: 0,
			url: record.href,
			origin: record.origin,
			readyState: 0,
			bufferedAmount: 0,
			protocol: '',
			extensions: '',
			binaryType: 'blob',
			asyncSends: false,
			sendTail: promiseResolve(undefined),
			closeQueued: false
		};
		states.set(this, state);
		var connectOptions = JSON.stringify({
			url: record.href,
			protocols: protocols,
			headers: headerPairs(options.headers)
		});
		state.id = __go_wsclient_connect(connectOptions);
		socketsByID.set(state.id, state);
	}

	get url() { return brand(this).url; }
	get readyState() { return brand(this).readyState; }
	get bufferedAmount() { return brand(this).bufferedAmount; }
	get extensions() { return brand(this).extensions; }
	get protocol() { return brand(this).protocol; }
	get binaryType() { return brand(this).binaryType; }
	set binaryType(type) {
		var state = brand(this);
		type = webIDLString(type);
		if (type === 'blob' || type === 'arraybuffer') state.binaryType = type;
	}

	close(code, reason) {
		var state = brand(this);
		var hasCode = code !== undefined;
		if (hasCode) code = clampedUnsignedShort(code);
		if (reason !== undefined) reason = usvString(reason);
		else reason = '';
		if (hasCode && code !== 1000 && (code < 3000 || code > 4999)) {
			throw domException('invalid code', 'InvalidAccessError');
		}
		if (reason !== '') {
			var n = utf8Length(reason);
			if (n > 123) throw syntaxError('Reason must be less than 123 bytes; received ' + n);
		}
		if (state.readyState === 2 || state.readyState === 3) return;
		state.readyState = 2;
		var closeNative = function() {
			__go_wsclient_close(state.id, hasCode ? code : 0, reason, hasCode);
		};
		if (state.asyncSends) {
			state.sendTail = callFunction(promiseThen, state.sendTail, closeNative);
		} else closeNative();
	}

	send(data) {
		var state = brand(this);
		if (arguments.length === 0) throw new TypeError('WebSocket.send: 1 argument required, but 0 found.');
		var binary = false, amount = 0, value = data, blob = false;
		if ((typeof data === 'object' && data !== null) || typeof data === 'function') {
			if (isBlobValue(data)) {
				binary = true;
				blob = true;
				amount = data.size;
			} else {
				var kind = bufferSourceKind(data);
				if (kind === 'shared-view') throw new TypeError('A view on a SharedArrayBuffer is not a BufferSource');
				if (kind !== null) {
					binary = true;
					// The bytes are those at the time of the call, even when an
					// earlier Blob is still being read and this send must queue.
					value = copyBufferSource(data, kind);
					amount = value.byteLength;
				} else {
					value = usvString(data);
					amount = utf8Length(value);
				}
			}
		} else {
			value = usvString(data);
			amount = utf8Length(value);
		}
		if (state.readyState === 0) throw domException('Sent before connected.', 'InvalidStateError');
		state.bufferedAmount += amount;
		if (state.readyState !== 1) return;
		var transmit = function(bytes) {
			__go_wsclient_send(state.id, bytes === undefined ? value : bytes, binary);
		};
		if (blob) {
			state.asyncSends = true;
			state.sendTail = callFunction(promiseThen, state.sendTail, function() {
				return data.arrayBuffer();
			});
			state.sendTail = callFunction(promiseThen, state.sendTail, function(buffer) {
				transmit(buffer);
			});
		} else if (state.asyncSends) {
			state.sendTail = callFunction(promiseThen, state.sendTail, function() { transmit(undefined); });
		} else {
			transmit(undefined);
		}
	}
}

function defineWSConstant(name, value) {
	var desc = { value: value, writable: false, enumerable: true, configurable: false };
	objectDefineProperty(WebSocket, name, desc);
	objectDefineProperty(WebSocket.prototype, name, desc);
}
defineWSConstant('CONNECTING', 0);
defineWSConstant('OPEN', 1);
defineWSConstant('CLOSING', 2);
defineWSConstant('CLOSED', 3);
setLength(WebSocket, 1);
defineToStringTag(WebSocket.prototype, 'WebSocket');
objectDefineProperty(WebSocket.prototype, 'constructor', {
	value: WebSocket, writable: true, enumerable: false, configurable: true
});
['url', 'readyState', 'bufferedAmount', 'extensions', 'protocol'].forEach(function(name) {
	defineAccessor(WebSocket.prototype, name, Object.getOwnPropertyDescriptor(WebSocket.prototype, name).get);
});
defineAccessor(WebSocket.prototype, 'binaryType',
	Object.getOwnPropertyDescriptor(WebSocket.prototype, 'binaryType').get,
	Object.getOwnPropertyDescriptor(WebSocket.prototype, 'binaryType').set);
defineMethod(WebSocket.prototype, 'send', WebSocket.prototype.send);
defineMethod(WebSocket.prototype, 'close', WebSocket.prototype.close);
setLength(WebSocket.prototype.send, 1);
setLength(WebSocket.prototype.close, 0);
web.defineEventHandlerAttribute(WebSocket.prototype, 'open', 'onopen');
web.defineEventHandlerAttribute(WebSocket.prototype, 'error', 'onerror');
web.defineEventHandlerAttribute(WebSocket.prototype, 'close', 'onclose');
web.defineEventHandlerAttribute(WebSocket.prototype, 'message', 'onmessage');
defineGlobal('WebSocket', WebSocket);

function queueWS(state, steps) {
	web.queueSteps(steps, wsTaskSource);
}
function messageData(state, payloadID, binary) {
	var bytes = bytePayloadTake(payloadID);
	if (bytes === undefined || bytes === null) bytes = new Uint8Array(0);
	if (!binary) return callFunction(utf8Decode, utf8Decoder, bytes);
	if (state.binaryType === 'blob') {
		if (typeof internal.createBlob === 'function') return internal.createBlob(bytes, '');
		return new Blob([bytes]);
	}
	var buffer = new ArrayBuffer(bytes.length);
	new Uint8Array(buffer).set(bytes);
	return buffer;
}

globalThis.__wsClientDeliver = function(events) {
	for (var i = 0; i < events.length; i++) {
		(function(ev) {
			var state = socketsByID.get(ev.connId);
			if (!state) {
				if (ev.payloadId) bytePayloadTake(ev.payloadId);
				return;
			}
			if (ev.kind === 'written') {
				state.bufferedAmount -= ev.amount;
				if (state.bufferedAmount < 0) state.bufferedAmount = 0;
				return;
			}
			if (ev.kind === 'open') {
				queueWS(state, function*() {
					if (state.readyState !== 0) return;
					state.readyState = 1;
					state.protocol = ev.protocol || '';
					state.extensions = ev.extensions || '';
					yield* web.dispatchSteps(state.object, new Event('open'), true);
				});
			} else if (ev.kind === 'message') {
				queueWS(state, function*() {
					if (state.readyState !== 1) {
						bytePayloadTake(ev.payloadId);
						return;
					}
					var event = new MessageEvent('message', {
						data: messageData(state, ev.payloadId, !!ev.binary),
						origin: state.origin
					});
					yield* web.dispatchSteps(state.object, event, true);
				});
			} else if (ev.kind === 'closing') {
				queueWS(state, function*() {
					if (state.readyState === 1) state.readyState = 2;
				});
			} else if (ev.kind === 'close') {
				socketsByID.delete(ev.connId);
				queueWS(state, function*() {
					state.readyState = 3;
					if (ev.error) {
						var errorEvent = new ErrorEvent('error', {
							error: new TypeError('')
						});
						yield* web.dispatchSteps(state.object, errorEvent, true);
					}
					var closeEvent = new CloseEvent('close', {
						wasClean: !!ev.wasClean,
						code: ev.code,
						reason: ev.reason || ''
					});
					yield* web.dispatchSteps(state.object, closeEvent, true);
				});
			}
		})(events[i]);
	}
};
})();
`
}
