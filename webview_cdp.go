package ramune

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// cdpManager manages headless Chrome instances via Chrome DevTools Protocol.
type cdpManager struct {
	mu        sync.Mutex
	instances map[int]*cdpInstance
	events    []cdpEvent
	nextID    int
	wakeFn    func()
	checkRun  func(cmd string) error // the Runtime's run permission
}

type cdpInstance struct {
	id        int
	cmd       *exec.Cmd
	transport cdpTransport
	sessionID string // flatten-mode target session for pipe transports

	mu        sync.Mutex
	closed    bool
	nextCmdID int
}

type cdpEvent struct {
	InstanceID int    `json:"instanceId"`
	Kind       string `json:"kind"` // "response", "event", "close", "error"
	CmdID      int    `json:"cmdId,omitempty"`
	Data       string `json:"data,omitempty"`
	Error      string `json:"error,omitempty"`
	Method     string `json:"method,omitempty"`
	Params     string `json:"params,omitempty"`
}

type cdpMessage struct {
	ID        int              `json:"id,omitempty"`
	SessionID string           `json:"sessionId,omitempty"`
	Method    string           `json:"method,omitempty"`
	Params    *json.RawMessage `json:"params,omitempty"`
	Result    *json.RawMessage `json:"result,omitempty"`
	Error     *cdpMsgError     `json:"error,omitempty"`
}

type cdpMsgError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func newCDPManager(wakeFn func()) *cdpManager {
	return &cdpManager{
		instances: make(map[int]*cdpInstance),
		nextID:    1,
		wakeFn:    wakeFn,
	}
}

// --- Chrome process lifecycle ---

func findChrome() (string, error) {
	if p := os.Getenv("CHROME_PATH"); p != "" {
		return p, nil
	}
	candidates := []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
		"google-chrome",
		"google-chrome-stable",
		"chromium-browser",
		"chromium",
	}
	for _, c := range candidates {
		if p, err := exec.LookPath(c); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("Chrome/Chromium not found. Set CHROME_PATH or install Chrome")
}

// webViewTitleScript reports the top-level document's title when it loads
// and whenever mutations change it. Runtime.addBinding delivers the reports
// as Runtime.bindingCalled events. Chrome runs the script in every frame;
// a frame's own title is not the page's.
const webViewTitleScript = `(function() {
	if (window !== window.top) return;
	var last = null;
	function report() {
		var title = document.title || '';
		if (title !== last) {
			last = title;
			try { __ramuneWebViewTitle(title); } catch (e) {}
		}
	}
	report();
	document.addEventListener('DOMContentLoaded', report, {once: true});
	window.addEventListener('load', report, {once: true});
	try {
		new MutationObserver(report).observe(document, {subtree: true, childList: true, characterData: true});
	} catch (e) {}
})();`

type cdpCreateOpts struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

func (m *cdpManager) create(opts cdpCreateOpts) (int, error) {
	chromePath, err := findChrome()
	if err != nil {
		return 0, err
	}
	// Chrome reads files and reaches the network on its own: running it
	// needs the permission any other program does.
	if err := m.checkRun(chromePath); err != nil {
		return 0, err
	}

	w, h := opts.Width, opts.Height
	if w <= 0 {
		w = 1280
	}
	if h <= 0 {
		h = 720
	}

	// Each Chrome makes its profile in a temporary directory of its own,
	// which it removes when it shuts down: headless Chrome does when no
	// --user-data-dir is given. Chrome shuts down when close sends it
	// Browser.close, and when this process ends and the pipe closes.
	var cmd *exec.Cmd
	var transport cdpTransport
	if runtime.GOOS == "windows" {
		// Windows cannot pass extra file descriptors to a child. Keep the
		// WebSocket transport there and rely on the job object of
		// chromeProcessStarted to kill Chrome with this process.
		cmd, transport, err = startChromeWebSocket(chromePath, w, h)
	} else {
		// CDP's pipe transport ties Chrome's lifetime to the pipe: when this
		// process exits, however it exits, its end of the pipe closes and
		// Chrome exits too. A WebSocket would outlive even SIGKILL.
		cmd, transport, err = startChromePipe(chromePath, w, h)
	}
	if err != nil {
		return 0, err
	}

	inst := &cdpInstance{
		cmd:       cmd,
		transport: transport,
		nextCmdID: 1,
	}

	// The pipe transport speaks to Chrome's browser target. Attach to its
	// page target in flatten mode; from then on every page command carries
	// the returned session id. WebSocket connections are page sessions
	// already and need no attachment.
	if _, pipe := transport.(*pipeCDPTransport); pipe {
		if err := m.attachPipePage(inst); err != nil {
			inst.close()
			return 0, fmt.Errorf("cdp: attach page target: %w", err)
		}
	}

	m.mu.Lock()
	inst.id = m.nextID
	m.nextID++
	m.instances[inst.id] = inst
	m.mu.Unlock()

	// Enable the CDP domains, and wait until Chrome has: it reports a
	// domain's events only from then on, and navigate() waits for the Page
	// events of its navigation. Chrome runs Page.navigate in the browser
	// process at once, so a navigation sent before the renderer has enabled
	// the Page domain can commit and load with no event at all.
	setup := []struct {
		method string
		params any
	}{
		{"Page.enable", nil},
		{"Runtime.enable", nil},
		{"Runtime.addBinding", map[string]any{"name": "__ramuneWebViewTitle"}},
		{"Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": webViewTitleScript}},
		{"Emulation.setDeviceMetricsOverride", map[string]any{
			"width": w, "height": h, "deviceScaleFactor": 1, "mobile": false,
		}},
	}
	for _, call := range setup {
		if _, err := m.setupCall(inst, call.method, call.params); err != nil {
			m.mu.Lock()
			delete(m.instances, inst.id)
			m.mu.Unlock()
			inst.close()
			return 0, fmt.Errorf("cdp: %s: %w", call.method, err)
		}
	}

	// Start background reader.
	go m.readLoop(inst)

	return inst.id, nil
}

func chromeArgs(width, height int, pipe bool) []string {
	args := []string{
		"--headless=new",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-gpu",
		"--disable-extensions",
		"--disable-background-networking",
	}
	if pipe {
		args = append(args, "--remote-debugging-pipe")
	} else {
		args = append(args, "--remote-debugging-port=0")
	}
	// The first page is about:blank, not the new tab page, which would
	// load its resources and be the first entry of the view's history.
	return append(args, fmt.Sprintf("--window-size=%d,%d", width, height), "about:blank")
}

// startChromePipe starts Chrome with its DevTools pipe on file descriptors
// 3 (Chrome reads) and 4 (Chrome writes). Messages on the pipe are JSON
// values separated by a NUL byte.
func startChromePipe(chromePath string, width, height int) (*exec.Cmd, cdpTransport, error) {
	chromeInR, chromeInW, err := os.Pipe()
	if err != nil {
		return nil, nil, fmt.Errorf("cdp: input pipe: %w", err)
	}
	chromeOutR, chromeOutW, err := os.Pipe()
	if err != nil {
		chromeInR.Close()
		chromeInW.Close()
		return nil, nil, fmt.Errorf("cdp: output pipe: %w", err)
	}
	cmd := exec.Command(chromePath, chromeArgs(width, height, true)...)
	cmd.ExtraFiles = []*os.File{chromeInR, chromeOutW}
	if err := cmd.Start(); err != nil {
		chromeInR.Close()
		chromeInW.Close()
		chromeOutR.Close()
		chromeOutW.Close()
		return nil, nil, fmt.Errorf("cdp: start chrome: %w", err)
	}
	chromeProcessStarted(cmd)
	// The child's copies are the duplicated descriptors 3 and 4; keeping
	// the originals here would keep the pipe open after Chrome exits.
	chromeInR.Close()
	chromeOutW.Close()
	transport := newPipeCDPTransport(chromeOutR, chromeInW)
	return cmd, transport, nil
}

// attachPipePage finds the browser's initial page target and attaches to it
// in flatten mode. It runs before readLoop, so setupCall can still read the
// answers synchronously.
func (m *cdpManager) attachPipePage(inst *cdpInstance) error {
	result, err := m.setupCall(inst, "Target.getTargets", nil)
	if err != nil {
		return err
	}
	var targets struct {
		TargetInfos []struct {
			TargetID string `json:"targetId"`
			Type     string `json:"type"`
		} `json:"targetInfos"`
	}
	if err := json.Unmarshal(result, &targets); err != nil {
		return err
	}
	targetID := ""
	for _, target := range targets.TargetInfos {
		if target.Type == "page" {
			targetID = target.TargetID
			break
		}
	}
	if targetID == "" {
		return errors.New("browser has no page target")
	}
	attached, err := m.setupCall(inst, "Target.attachToTarget", map[string]any{
		"targetId": targetID,
		"flatten":  true,
	})
	if err != nil {
		return err
	}
	var session struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(attached, &session); err != nil {
		return err
	}
	if session.SessionID == "" {
		return errors.New("attach returned no sessionId")
	}
	inst.mu.Lock()
	inst.sessionID = session.SessionID
	inst.mu.Unlock()
	return nil
}

func startChromeWebSocket(chromePath string, width, height int) (*exec.Cmd, cdpTransport, error) {
	cmd := exec.Command(chromePath, chromeArgs(width, height, false)...)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, nil, fmt.Errorf("cdp: stderr pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("cdp: start chrome: %w", err)
	}
	chromeProcessStarted(cmd)

	// Parse WebSocket URL from stderr.
	wsURL := ""
	scanner := bufio.NewScanner(stderr)
	deadline := time.After(10 * time.Second)
	done := make(chan string, 1)
	go func() {
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "DevTools listening on ") {
				done <- strings.TrimPrefix(line, "DevTools listening on ")
				return
			}
		}
		done <- ""
	}()
	select {
	case url := <-done:
		wsURL = url
	case <-deadline:
		cmd.Process.Kill()
		return nil, nil, fmt.Errorf("cdp: timeout waiting for Chrome DevTools URL")
	}
	if wsURL == "" {
		cmd.Process.Kill()
		return nil, nil, fmt.Errorf("cdp: Chrome exited without providing DevTools URL")
	}

	// Get page target WebSocket URL via HTTP.
	host := wsURL
	if idx := strings.Index(host, "ws://"); idx >= 0 {
		host = host[5:]
	}
	if idx := strings.Index(host, "/"); idx >= 0 {
		host = host[:idx]
	}
	pageWSURL, err := getPageTarget("http://" + host)
	if err != nil {
		cmd.Process.Kill()
		return nil, nil, fmt.Errorf("cdp: get page target: %w", err)
	}

	// Connect WebSocket to page target.
	conn, err := wsClientConnect(pageWSURL)
	if err != nil {
		cmd.Process.Kill()
		return nil, nil, fmt.Errorf("cdp: ws connect: %w", err)
	}
	return cmd, newWebSocketCDPTransport(conn), nil
}

func getPageTarget(baseURL string) (string, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(baseURL + "/json/list")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var targets []struct {
		Type                 string `json:"type"`
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&targets); err != nil {
		return "", err
	}
	for _, t := range targets {
		if t.Type == "page" && t.WebSocketDebuggerURL != "" {
			return t.WebSocketDebuggerURL, nil
		}
	}
	return "", fmt.Errorf("no page target found")
}

// --- WebSocket client ---

func wsClientConnect(wsURL string) (net.Conn, error) {
	// Parse ws://host:port/path
	url := wsURL
	if strings.HasPrefix(url, "ws://") {
		url = url[5:]
	}
	host := url
	path := "/"
	if idx := strings.Index(url, "/"); idx >= 0 {
		host = url[:idx]
		path = url[idx:]
	}

	conn, err := net.DialTimeout("tcp", host, 5*time.Second)
	if err != nil {
		return nil, err
	}

	// WebSocket upgrade handshake.
	keyBytes := make([]byte, 16)
	rand.Read(keyBytes)
	key := base64.StdEncoding.EncodeToString(keyBytes)

	req := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", path, host, key)
	if _, err := conn.Write([]byte(req)); err != nil {
		conn.Close()
		return nil, err
	}

	// Read response.
	reader := bufio.NewReader(conn)
	statusLine, err := reader.ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, err
	}
	if !strings.Contains(statusLine, "101") {
		conn.Close()
		return nil, fmt.Errorf("websocket upgrade failed: %s", strings.TrimSpace(statusLine))
	}
	// Drain headers.
	for {
		line, err := reader.ReadString('\n')
		if err != nil || strings.TrimSpace(line) == "" {
			break
		}
	}

	return conn, nil
}

// writeWSFrameClient writes a WebSocket frame with client-side masking.
func writeWSFrameClient(w *bufio.Writer, opcode byte, payload []byte) error {
	w.WriteByte(0x80 | opcode)

	payloadLen := len(payload)
	switch {
	case payloadLen <= 125:
		w.WriteByte(0x80 | byte(payloadLen))
	case payloadLen <= 65535:
		w.WriteByte(0x80 | 126)
		lenBytes := make([]byte, 2)
		binary.BigEndian.PutUint16(lenBytes, uint16(payloadLen))
		w.Write(lenBytes)
	default:
		w.WriteByte(0x80 | 127)
		lenBytes := make([]byte, 8)
		binary.BigEndian.PutUint64(lenBytes, uint64(payloadLen))
		w.Write(lenBytes)
	}

	mask := make([]byte, 4)
	rand.Read(mask)
	w.Write(mask)

	masked := make([]byte, payloadLen)
	for i, b := range payload {
		masked[i] = b ^ mask[i%4]
	}
	w.Write(masked)
	return w.Flush()
}

// readWSFrameClient reads a WebSocket frame (server-to-client, unmasked).
// Handles continuation frames for large payloads.
func readWSFrameClient(r *bufio.Reader) (opcode byte, payload []byte, err error) {
	var fullPayload []byte
	var firstOpcode byte

	for {
		header := make([]byte, 2)
		if _, err = io.ReadFull(r, header); err != nil {
			return 0, nil, err
		}

		fin := (header[0] & 0x80) != 0
		op := header[0] & 0x0F
		pLen := uint64(header[1] & 0x7F)

		switch pLen {
		case 126:
			ext := make([]byte, 2)
			if _, err = io.ReadFull(r, ext); err != nil {
				return 0, nil, err
			}
			pLen = uint64(binary.BigEndian.Uint16(ext))
		case 127:
			ext := make([]byte, 8)
			if _, err = io.ReadFull(r, ext); err != nil {
				return 0, nil, err
			}
			pLen = binary.BigEndian.Uint64(ext)
		}

		chunk := make([]byte, pLen)
		if pLen > 0 {
			if _, err = io.ReadFull(r, chunk); err != nil {
				return 0, nil, err
			}
		}

		if op == 8 { // Close
			return 8, nil, nil
		}
		if op == 9 { // Ping — ignore for client
			continue
		}
		if op == 10 { // Pong — ignore
			continue
		}

		if op != 0 {
			firstOpcode = op
		}
		fullPayload = append(fullPayload, chunk...)

		if fin {
			return firstOpcode, fullPayload, nil
		}
	}
}

// cdpTransport is the byte-message transport Chrome DevTools uses. The
// WebSocket transport frames JSON; the pipe transport separates it with NUL.
type cdpTransport interface {
	readMessage() ([]byte, error)
	writeMessage([]byte) error
	close() error
	setReadDeadline(time.Time) error
}

type webSocketCDPTransport struct {
	conn net.Conn
	bufw *bufio.Writer
	bufr *bufio.Reader
}

func newWebSocketCDPTransport(conn net.Conn) *webSocketCDPTransport {
	return &webSocketCDPTransport{conn: conn, bufw: bufio.NewWriter(conn), bufr: bufio.NewReader(conn)}
}

func (t *webSocketCDPTransport) writeMessage(payload []byte) error {
	return writeWSFrameClient(t.bufw, 1, payload)
}

func (t *webSocketCDPTransport) readMessage() ([]byte, error) {
	opcode, payload, err := readWSFrameClient(t.bufr)
	if err != nil {
		return nil, err
	}
	if opcode == 8 {
		return nil, io.EOF
	}
	return payload, nil
}

func (t *webSocketCDPTransport) close() error { return t.conn.Close() }

func (t *webSocketCDPTransport) setReadDeadline(deadline time.Time) error {
	return t.conn.SetReadDeadline(deadline)
}

type pipeCDPTransport struct {
	reader *os.File
	writer *os.File
	bufr   *bufio.Reader
	bufw   *bufio.Writer
}

func newPipeCDPTransport(reader, writer *os.File) *pipeCDPTransport {
	return &pipeCDPTransport{
		reader: reader,
		writer: writer,
		bufr:   bufio.NewReader(reader),
		bufw:   bufio.NewWriter(writer),
	}
}

func (t *pipeCDPTransport) writeMessage(payload []byte) error {
	if _, err := t.bufw.Write(payload); err != nil {
		return err
	}
	if err := t.bufw.WriteByte(0); err != nil {
		return err
	}
	return t.bufw.Flush()
}

func (t *pipeCDPTransport) readMessage() ([]byte, error) {
	var payload []byte
	for {
		fragment, err := t.bufr.ReadSlice(0)
		payload = append(payload, fragment...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return nil, err
		}
		if len(payload) == 0 {
			return nil, io.EOF
		}
		return payload[:len(payload)-1], nil
	}
}

func (t *pipeCDPTransport) close() error {
	err1 := t.reader.Close()
	err2 := t.writer.Close()
	if err1 != nil {
		return err1
	}
	return err2
}

func (t *pipeCDPTransport) setReadDeadline(deadline time.Time) error {
	return t.reader.SetReadDeadline(deadline)
}

// --- CDP command/response ---

func (inst *cdpInstance) sendCDP(method string, params any) int {
	inst.mu.Lock()
	defer inst.mu.Unlock()

	id := inst.nextCmdID
	inst.nextCmdID++

	if inst.closed {
		return id
	}

	msg := struct {
		ID        int    `json:"id"`
		Method    string `json:"method"`
		Params    any    `json:"params,omitempty"`
		SessionID string `json:"sessionId,omitempty"`
	}{ID: id, Method: method, Params: params, SessionID: inst.sessionID}

	data, _ := json.Marshal(msg)
	_ = inst.transport.writeMessage(data)
	return id
}

// setupCall sends a command before the read loop runs, and reads Chrome's
// messages until the command's answer. The messages that come first are
// queued as the read loop queues them.
// setupCall sends a command before the read loop runs, and reads Chrome's
// messages until the command's answer. The messages that come first are
// queued as the read loop queues them.
func (m *cdpManager) setupCall(inst *cdpInstance, method string, params any) (json.RawMessage, error) {
	id := inst.sendCDP(method, params)
	_ = inst.transport.setReadDeadline(time.Now().Add(10 * time.Second))
	defer inst.transport.setReadDeadline(time.Time{})
	for {
		payload, err := inst.transport.readMessage()
		if err != nil {
			return nil, err
		}
		var msg cdpMessage
		if err := json.Unmarshal(payload, &msg); err != nil {
			continue
		}
		if msg.ID == id {
			if msg.Error != nil {
				return nil, errors.New(msg.Error.Message)
			}
			if msg.Result != nil {
				return *msg.Result, nil
			}
			return json.RawMessage("{}"), nil
		}
		m.queueMessage(inst, &msg)
	}
}

// queueMessage queues a message from Chrome for JavaScript: the answer to a
// command, or an event.
// pageMessage reports whether msg is the page session's. Over the pipe
// Chrome also sends the browser session's messages, which carry no session
// id, and those of any other session a script attached to through cdp().
func (inst *cdpInstance) pageMessage(msg *cdpMessage) bool {
	inst.mu.Lock()
	session := inst.sessionID
	inst.mu.Unlock()
	return session == "" || msg.SessionID == session
}

func (m *cdpManager) queueMessage(inst *cdpInstance, msg *cdpMessage) {
	var ev cdpEvent
	switch {
	case msg.ID > 0:
		ev = cdpEvent{InstanceID: inst.id, Kind: "response", CmdID: msg.ID}
		if msg.Error != nil {
			ev.Error = msg.Error.Message
		} else if msg.Result != nil {
			ev.Data = string(*msg.Result)
		} else {
			ev.Data = "{}"
		}
	case msg.Method != "":
		params := "{}"
		if msg.Params != nil {
			params = string(*msg.Params)
		}
		ev = cdpEvent{InstanceID: inst.id, Kind: "event", Method: msg.Method, Params: params}
	default:
		return
	}
	m.mu.Lock()
	m.events = append(m.events, ev)
	m.mu.Unlock()
}

func (m *cdpManager) readLoop(inst *cdpInstance) {
	defer func() {
		m.mu.Lock()
		m.events = append(m.events, cdpEvent{InstanceID: inst.id, Kind: "close"})
		delete(m.instances, inst.id)
		m.mu.Unlock()
		if m.wakeFn != nil {
			m.wakeFn()
		}
	}()

	for {
		payload, err := inst.transport.readMessage()
		if err != nil {
			inst.mu.Lock()
			closed := inst.closed
			inst.mu.Unlock()
			if closed {
				return
			}
			m.mu.Lock()
			m.events = append(m.events, cdpEvent{InstanceID: inst.id, Kind: "error", Error: err.Error()})
			m.mu.Unlock()
			if m.wakeFn != nil {
				m.wakeFn()
			}
			return
		}
		var msg cdpMessage
		if err := json.Unmarshal(payload, &msg); err != nil {
			continue
		}
		if !inst.pageMessage(&msg) {
			continue
		}
		m.queueMessage(inst, &msg)

		if m.wakeFn != nil {
			m.wakeFn()
		}
	}
}

// --- TickManager interface ---

func (m *cdpManager) ProcessEvents(r *Runtime) {
	m.mu.Lock()
	events := m.events
	m.events = nil
	m.mu.Unlock()

	if len(events) == 0 {
		return
	}

	data, _ := json.Marshal(events)
	r.execLocked("if(typeof __cdpDeliverEvents==='function')__cdpDeliverEvents(" + string(data) + ")")
}

func (m *cdpManager) HasActive() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.instances) > 0
}

func (m *cdpManager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, inst := range m.instances {
		inst.close()
	}
	m.instances = make(map[int]*cdpInstance)
}

// cdpCloseTimeout is how long Chrome has to shut down after Browser.close
// before it is killed.
const cdpCloseTimeout = 5 * time.Second

// close ends the view's Chrome. Over the pipe the browser session takes
// Browser.close: Chrome then shuts down, ending its helper processes and
// removing its temporary profile, which takes about a second; killed, it
// would leave the profile behind. The shutdown goes on after close returns,
// and after this process exits.
func (inst *cdpInstance) close() {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.closed {
		return
	}
	inst.closed = true
	cmd, transport := inst.cmd, inst.transport
	if cmd == nil || cmd.Process == nil {
		if transport != nil {
			transport.close()
		}
		return
	}
	graceful := false
	if _, pipe := transport.(*pipeCDPTransport); pipe {
		id := inst.nextCmdID
		inst.nextCmdID++
		msg, _ := json.Marshal(map[string]any{"id": id, "method": "Browser.close"})
		graceful = transport.writeMessage(msg) == nil
	}
	go func() {
		exited := make(chan struct{})
		go func() {
			cmd.Wait()
			close(exited)
		}()
		if graceful {
			select {
			case <-exited:
			case <-time.After(cdpCloseTimeout):
			}
		}
		cmd.Process.Kill()
		<-exited
		if transport != nil {
			transport.close()
		}
	}()
}

// --- Runtime integration ---

func (r *Runtime) installCDP() error {
	mgr := newCDPManager(r.Wake)
	mgr.checkRun = func(cmd string) error { return r.perms.CheckRun(cmd) }
	r.customTickMgrs = append(r.customTickMgrs, mgr)

	if err := r.registerFuncLocked("__go_cdp_create", func(args []any) (any, error) {
		optsJSON := "{}"
		if len(args) > 0 {
			if s, ok := args[0].(string); ok {
				optsJSON = s
			}
		}
		var opts cdpCreateOpts
		json.Unmarshal([]byte(optsJSON), &opts)
		id, err := mgr.create(opts)
		if err != nil {
			return nil, err
		}
		return float64(id), nil
	}); err != nil {
		return err
	}

	if err := r.registerFuncLocked("__go_cdp_send", func(args []any) (any, error) {
		if len(args) < 3 {
			return nil, fmt.Errorf("cdp_send requires (id, method, paramsJSON)")
		}
		id := int(args[0].(float64))
		method := args[1].(string)
		paramsJSON := args[2].(string)

		mgr.mu.Lock()
		inst, ok := mgr.instances[id]
		mgr.mu.Unlock()
		if !ok {
			return nil, fmt.Errorf("cdp instance %d not found", id)
		}

		var params any
		if paramsJSON != "" && paramsJSON != "{}" {
			json.Unmarshal([]byte(paramsJSON), &params)
		} else {
			params = map[string]any{}
		}
		cmdID := inst.sendCDP(method, params)
		return float64(cmdID), nil
	}); err != nil {
		return err
	}

	if err := r.registerFuncLocked("__go_cdp_close", func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, nil
		}
		id := int(args[0].(float64))
		mgr.mu.Lock()
		inst, ok := mgr.instances[id]
		if ok {
			delete(mgr.instances, id)
		}
		mgr.mu.Unlock()
		if ok {
			inst.close()
		}
		return nil, nil
	}); err != nil {
		return err
	}

	return r.execLocked(cdpJSSource())
}

func cdpJSSource() string {
	return `(function() {
	var __cdpInstances = {};

	function WebViewCDP(opts) {
		this._id = __go_cdp_create(JSON.stringify(opts || {}));
		this._closed = false;
		this._url = '';
		this._title = '';
		this._loading = false;
		this._pending = {};
		// Loaders (Chrome's ids of a frame's documents): the main frame's
		// current one, as Page.frameNavigated reports it, the last one whose
		// load event fired, and the navigations waiting for theirs to load.
		this._committedLoader = null;
		this._loadedLoader = null;
		this._loadWaiters = [];
		this._historyWaiters = [];
		this._navCallbackPending = false;
		// The titles of recent documents by loader, for documents the
		// back/forward cache restores: they load no new document, so the
		// title script does not report them again.
		this._titles = new Map();
		this.onNavigated = null;
		this.onNavigationFailed = null;
		__cdpInstances[String(this._id)] = this;
	}

	WebViewCDP.prototype._send = function(method, params) {
		if (this._closed) return Promise.reject(new Error('WebView is closed'));
		var cmdId = __go_cdp_send(this._id, method, params ? JSON.stringify(params) : '{}');
		var self = this;
		return new Promise(function(resolve, reject) {
			self._pending[String(cmdId)] = {resolve: resolve, reject: reject};
		});
	};

	WebViewCDP.prototype.navigate = function(url) {
		var self = this;
		self._loading = true;
		return self._send('Page.navigate', {url: url}).then(function(result) {
			if (result && result.errorText) {
				self._loading = false;
				var err = new Error(result.errorText);
				if (self.onNavigationFailed) self.onNavigationFailed(err);
				throw err;
			}
			self._url = url;
			// A navigation within the document (to a fragment) has no loader
			// of its own and fires no load event.
			var loaderId = result && result.loaderId;
			if (!loaderId) {
				self._loading = false;
				return;
			}
			// The document's events can come with this answer or before it.
			if (self._loadedLoader === loaderId) return;
			// Wait for the load event of this navigation's document.
			return new Promise(function(resolve) {
				var waiter = {loaderId: loaderId, resolve: resolve, timer: null};
				waiter.timer = setTimeout(function() {
					var i = self._loadWaiters.indexOf(waiter);
					if (i >= 0) self._loadWaiters.splice(i, 1);
					resolve();
				}, 30000);
				self._loadWaiters.push(waiter);
			});
		});
	};

	WebViewCDP.prototype.evaluate = function(expression) {
		return this._send('Runtime.evaluate', {
			expression: String(expression),
			returnByValue: true,
			awaitPromise: true
		}).then(function(result) {
			if (result && result.exceptionDetails) {
				var details = result.exceptionDetails;
				var message = details.text || 'Evaluation failed';
				var exception = details.exception;
				if (exception) {
					if (typeof exception.description === 'string' && exception.description.length > 0) {
						message = exception.description.split('\n', 1)[0];
					} else if (exception.value !== undefined) {
						message = String(exception.value);
					}
				}
				throw new Error(message);
			}
			return result && result.result ? result.result.value : undefined;
		});
	};

	WebViewCDP.prototype.screenshot = function(opts) {
		opts = opts || {};
		var params = {format: opts.format || 'png'};
		if (opts.quality) params.quality = opts.quality;
		if (opts.fullPage) params.captureBeyondViewport = true;
		return this._send('Page.captureScreenshot', params).then(function(result) {
			if (result && result.data) {
				return globalThis.Buffer ? globalThis.Buffer.from(result.data, 'base64')
					: Uint8Array.from(atob(result.data), function(c) { return c.charCodeAt(0); });
			}
			return null;
		});
	};

	WebViewCDP.prototype.click = function(x, y, opts) {
		var self = this;
		opts = opts || {};
		var button = opts.button || 'left';
		return self._send('Input.dispatchMouseEvent', {
			type: 'mousePressed', x: x, y: y, button: button, clickCount: 1
		}).then(function() {
			return self._send('Input.dispatchMouseEvent', {
				type: 'mouseReleased', x: x, y: y, button: button, clickCount: 1
			});
		});
	};

	WebViewCDP.prototype.type = function(text) {
		return this._send('Input.insertText', {text: String(text)});
	};

	WebViewCDP.prototype.press = function(key, opts) {
		var self = this;
		opts = opts || {};
		var params = {type: 'keyDown', key: key};
		if (opts.modifiers) params.modifiers = opts.modifiers;
		return self._send('Input.dispatchKeyEvent', params).then(function() {
			return self._send('Input.dispatchKeyEvent', {type: 'keyUp', key: key});
		});
	};

	WebViewCDP.prototype.scroll = function(dx, dy) {
		return this._send('Input.dispatchMouseEvent', {
			type: 'mouseWheel', x: 0, y: 0, deltaX: dx, deltaY: dy
		});
	};

	WebViewCDP.prototype.resize = function(w, h) {
		return this._send('Emulation.setDeviceMetricsOverride', {
			width: w, height: h, deviceScaleFactor: 1, mobile: false
		});
	};

	WebViewCDP.prototype._historyGo = function(delta) {
		var self = this;
		return self._send('Page.getNavigationHistory', {}).then(function(history) {
			var entries = history && history.entries || [];
			var current = history && typeof history.currentIndex === 'number' ? history.currentIndex : -1;
			var index = current + delta;
			if (index < 0 || index >= entries.length) return;
			var target = entries[index];
			if (!target) return;
			return new Promise(function(resolve, reject) {
				var waiter = {url: target.url || '', resolve: resolve, reject: reject, loaderId: null, committed: false, timer: null};
				waiter.timer = setTimeout(function() {
					var i = self._historyWaiters.indexOf(waiter);
					if (i >= 0) self._historyWaiters.splice(i, 1);
					resolve();
				}, 30000);
				self._historyWaiters.push(waiter);
				self._send('Page.navigateToHistoryEntry', {entryId: target.id}).then(null, function(err) {
					var i = self._historyWaiters.indexOf(waiter);
					if (i >= 0) self._historyWaiters.splice(i, 1);
					clearTimeout(waiter.timer);
					reject(err);
				});
			});
		});
	};
	WebViewCDP.prototype.back = function() { return this._historyGo(-1); };
	WebViewCDP.prototype.forward = function() { return this._historyGo(1); };
	WebViewCDP.prototype.reload = function() { return this._send('Page.reload', {}); };

	WebViewCDP.prototype.cdp = function(method, params) {
		return this._send(method, params || {});
	};

	Object.defineProperty(WebViewCDP.prototype, 'url', { get: function() { return this._url; } });
	Object.defineProperty(WebViewCDP.prototype, 'title', { get: function() { return this._title; } });
	Object.defineProperty(WebViewCDP.prototype, 'loading', { get: function() { return this._loading; } });

	WebViewCDP.prototype.close = function() {
		if (!this._closed) {
			this._closed = true;
			try { __go_cdp_close(this._id); } catch(e) {}
			delete __cdpInstances[String(this._id)];
		}
	};
	WebViewCDP.prototype[Symbol.dispose] = function() { this.close(); };

	WebViewCDP.closeAll = function() {
		var keys = Object.keys(__cdpInstances);
		for (var i = 0; i < keys.length; i++) {
			__cdpInstances[keys[i]].close();
		}
	};

	// cdpDocumentLoaded marks the committed document loaded: navigate() and
	// back()/forward() waiting for it resolve, and onNavigated reports it.
	function cdpDocumentLoaded(inst) {
		inst._loading = false;
		inst._loadedLoader = inst._committedLoader;
		var waiters = inst._loadWaiters;
		inst._loadWaiters = [];
		for (var k = 0; k < waiters.length; k++) {
			if (waiters[k].loaderId === inst._loadedLoader) {
				clearTimeout(waiters[k].timer);
				waiters[k].resolve();
			} else {
				inst._loadWaiters.push(waiters[k]);
			}
		}
		for (var hw = inst._historyWaiters.length - 1; hw >= 0; hw--) {
			var hwaiter = inst._historyWaiters[hw];
			if (hwaiter.committed && hwaiter.loaderId === inst._loadedLoader) {
				inst._historyWaiters.splice(hw, 1);
				clearTimeout(hwaiter.timer);
				hwaiter.resolve();
			}
		}
		if (inst._navCallbackPending) {
			inst._navCallbackPending = false;
			if (inst.onNavigated) inst.onNavigated(inst._url, inst._title);
		}
	}

	globalThis.__cdpDeliverEvents = function(events) {
		for (var i = 0; i < events.length; i++) {
			var ev = events[i];
			var inst = __cdpInstances[String(ev.instanceId)];
			if (ev.kind === 'response' && inst) {
				var pending = inst._pending[String(ev.cmdId)];
				if (pending) {
					delete inst._pending[String(ev.cmdId)];
					if (ev.error) pending.reject(new Error(ev.error));
					else pending.resolve(ev.data ? JSON.parse(ev.data) : null);
				}
			} else if (ev.kind === 'event' && inst) {
				var params = ev.params ? JSON.parse(ev.params) : {};
				if (ev.method === 'Page.loadEventFired') {
					cdpDocumentLoaded(inst);
				} else if (ev.method === 'Page.frameNavigated' && params.frame && !params.frame.parentId) {
					inst._committedLoader = params.frame.loaderId || null;
					inst._url = params.frame.url || inst._url;
					inst._navCallbackPending = true;
					for (var hf = 0; hf < inst._historyWaiters.length; hf++) {
						if (!inst._historyWaiters[hf].committed && inst._historyWaiters[hf].url === inst._url) {
							inst._historyWaiters[hf].committed = true;
							inst._historyWaiters[hf].loaderId = inst._committedLoader;
						}
					}
					if (params.type === 'BackForwardCacheRestore') {
						// A document the back/forward cache restores is loaded
						// already and fires no load event; its title is the one
						// it had.
						inst._title = inst._titles.get(inst._committedLoader) || '';
						cdpDocumentLoaded(inst);
					} else {
						inst._title = '';
					}
				} else if (ev.method === 'Page.navigatedWithinDocument') {
					inst._url = params.url || inst._url;
					for (var hs = inst._historyWaiters.length - 1; hs >= 0; hs--) {
						var swaiter = inst._historyWaiters[hs];
						if (swaiter.url === inst._url) {
							inst._historyWaiters.splice(hs, 1);
							clearTimeout(swaiter.timer);
							swaiter.resolve();
						}
					}
					if (inst.onNavigated) inst.onNavigated(inst._url, inst._title);
				} else if (ev.method === 'Runtime.bindingCalled' && params.name === '__ramuneWebViewTitle') {
					inst._title = typeof params.payload === 'string' ? params.payload : '';
					if (inst._committedLoader) {
						inst._titles.delete(inst._committedLoader);
						inst._titles.set(inst._committedLoader, inst._title);
						// Chrome's back/forward cache keeps a few documents.
						if (inst._titles.size > 16) inst._titles.delete(inst._titles.keys().next().value);
					}
				}
			} else if (ev.kind === 'close' || ev.kind === 'error') {
				if (inst) {
					inst._closed = true;
					delete __cdpInstances[String(ev.instanceId)];
					var keys = Object.keys(inst._pending);
					for (var j = 0; j < keys.length; j++) {
						inst._pending[keys[j]].reject(new Error(ev.error || 'WebView closed'));
					}
					inst._pending = {};
				}
			}
		}
	};

	// Register as Bun.WebView
	if (typeof globalThis.Bun === 'undefined') globalThis.Bun = {};
	globalThis.Bun.WebView = WebViewCDP;
})();`
}
