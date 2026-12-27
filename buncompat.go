package ramune

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/evanw/esbuild/pkg/api"
	"github.com/tailscale/hujson"

	"golang.org/x/crypto/bcrypt"
)

// jsEscaper performs single-pass JS string literal escaping.
// Null bytes are escaped to prevent JSC's UTF8CString from truncating the string.
var jsEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\x00", `\x00`)

// installBunCompat registers Bun-compatible APIs.
// Must be called with rt.mu held.
func (r *Runtime) installBunCompat() error {
	r.bunSrv = &bunServerState{rt: r}

	if err := r.registerFuncLocked("__go_bun_file_read", r.withPathChecks(goBunFileRead, pathAccess{arg: 0, read: true})); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_bun_file_write", r.withPathChecks(goBunFileWrite, pathAccess{arg: 0, write: true})); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_bun_file_size", r.withPathChecks(goBunFileSize, pathAccess{arg: 0, read: true})); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_bun_password_hash", goBunPasswordHash); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_bun_password_verify", goBunPasswordVerify); err != nil {
		return err
	}

	if err := r.registerFuncLocked("__go_bun_jsonc_parse", goBunJSONCParse); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_bun_uuid_v7", goBunUUIDv7); err != nil {
		return err
	}

	// Bun.serve() start: JS passes handler code, Go manages HTTP.
	// Requests are queued and processed inside the event loop tick
	// to avoid concurrent JSC access.
	if err := r.registerFuncLocked("__go_bun_serve_start", func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("serve: port required")
		}
		port, _ := args[0].(float64)
		// Second arg: whether WebSocket handlers are configured.
		if len(args) >= 2 {
			if ws, ok := args[1].(bool); ok && ws {
				r.bunSrv.wsEnabled = true
			}
		}
		// Third arg: idle timeout in milliseconds.
		if len(args) >= 3 {
			if ms, ok := args[2].(float64); ok && ms > 0 {
				r.bunSrv.idleTimeout = time.Duration(ms) * time.Millisecond
			}
		}
		// The hostname option as given; without one the server listens on
		// every interface and, as Bun's, reports localhost.
		var given string
		if len(args) >= 4 {
			given, _ = args[3].(string)
		}
		actualPort, err := r.bunSrv.start(listenHostname(given), int(port), r.perms)
		if err != nil {
			return nil, err
		}
		hostname, urlHost := given, given
		if strings.TrimSpace(given) == "" {
			hostname, urlHost = "localhost", "localhost"
		} else if strings.Contains(given, ":") && !strings.HasPrefix(given, "[") {
			urlHost = "[" + given + "]"
		}
		out, _ := json.Marshal(map[string]any{
			"port":     actualPort,
			"hostname": hostname,
			"url":      fmt.Sprintf("http://%s:%d/", urlHost, actualPort),
		})
		return string(out), nil
	}); err != nil {
		return err
	}

	if err := r.registerFuncLocked("__go_bun_serve_stop", func(args []any) (any, error) {
		r.bunSrv.stop()
		return nil, nil
	}); err != nil {
		return err
	}

	// No drain/respond callbacks needed — HTTP requests are processed
	// directly in the event loop tick via processHTTPRequests().

	// Install WebSocket support.
	if err := r.installWebSocket(); err != nil {
		return err
	}

	// __go_ws_upgrade(reqId) — upgrade an HTTP request to WebSocket.
	if err := r.registerFuncLocked("__go_ws_upgrade", func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("ws_upgrade: reqId required")
		}
		reqID, _ := args[0].(float64)
		id := int(reqID)

		r.bunSrv.upgradeMu.Lock()
		pu, ok := r.bunSrv.upgradeRequests[id]
		r.bunSrv.upgradeMu.Unlock()
		if !ok {
			return false, nil
		}

		connID, err := r.bunSrv.wsMgr.upgrade(pu.w, pu.r)
		if err != nil {
			pu.done <- 0
			return false, nil
		}

		pu.done <- connID
		return float64(connID), nil
	}); err != nil {
		return err
	}

	if err := r.registerFuncLocked("__go_bun_build", func(args []any) (any, error) {
		return goBunBuild(r.perms, args)
	}); err != nil {
		return err
	}

	return r.execLocked(bunCompatJSSource())
}

// goBunBuild runs Bun.build. Under a policy that restricts files, it reads
// only files the policy lets scripts read and writes only into an outdir
// they may write.
func goBunBuild(perms *Permissions, args []any) (any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("build: options required")
	}
	optsJSON, _ := args[0].(string)

	var opts struct {
		Entrypoints []string `json:"entrypoints"`
		Outdir      string   `json:"outdir"`
		Target      string   `json:"target"`
		Format      string   `json:"format"`
		Minify      bool     `json:"minify"`
		Splitting   bool     `json:"splitting"`
		Sourcemap   string   `json:"sourcemap"`
		External    []string `json:"external"`
	}
	if err := json.Unmarshal([]byte(optsJSON), &opts); err != nil {
		return nil, fmt.Errorf("build: invalid options: %w", err)
	}

	buildOpts := api.BuildOptions{
		EntryPoints: opts.Entrypoints,
		Bundle:      true,
		LogLevel:    api.LogLevelSilent,
	}

	if opts.Outdir != "" {
		if err := perms.CheckWrite(opts.Outdir); err != nil {
			return nil, err
		}
		buildOpts.Outdir = opts.Outdir
		buildOpts.Write = true
	}
	if !perms.allowsAllFiles() {
		buildOpts.Plugins = append(buildOpts.Plugins, api.Plugin{
			Name: "ramune-permissions",
			Setup: func(build api.PluginBuild) {
				// Every file esbuild loads, entry points included, comes
				// through here; a load that returns no contents goes on to
				// esbuild's own.
				build.OnLoad(api.OnLoadOptions{Filter: ".*", Namespace: "file"}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
					return api.OnLoadResult{}, perms.CheckRead(args.Path)
				})
			},
		})
	}

	switch opts.Target {
	case "bun", "node":
		buildOpts.Platform = api.PlatformNode
	default:
		buildOpts.Platform = api.PlatformBrowser
	}

	switch opts.Format {
	case "cjs":
		buildOpts.Format = api.FormatCommonJS
	case "iife":
		buildOpts.Format = api.FormatIIFE
	default:
		buildOpts.Format = api.FormatESModule
	}

	if opts.Minify {
		buildOpts.MinifySyntax = true
		buildOpts.MinifyWhitespace = true
		buildOpts.MinifyIdentifiers = true
	}
	buildOpts.Splitting = opts.Splitting

	switch opts.Sourcemap {
	case "inline":
		buildOpts.Sourcemap = api.SourceMapInline
	case "linked", "external":
		buildOpts.Sourcemap = api.SourceMapLinked
	}

	if len(opts.External) > 0 {
		buildOpts.External = opts.External
	}

	result := api.Build(buildOpts)

	outputs := make([]map[string]any, 0, len(result.OutputFiles))
	for _, f := range result.OutputFiles {
		kind := "entry-point"
		if strings.HasSuffix(f.Path, ".map") {
			kind = "sourcemap"
		} else if strings.Contains(f.Path, "chunk-") {
			kind = "chunk"
		}
		outputs = append(outputs, map[string]any{
			"path": f.Path,
			"kind": kind,
		})
	}

	logs := make([]map[string]any, 0)
	for _, msg := range result.Errors {
		logs = append(logs, map[string]any{"level": "error", "message": msg.Text})
	}
	for _, msg := range result.Warnings {
		logs = append(logs, map[string]any{"level": "warning", "message": msg.Text})
	}

	resp := map[string]any{
		"outputs": outputs,
		"success": len(result.Errors) == 0,
		"logs":    logs,
	}
	b, _ := json.Marshal(resp)
	return string(b), nil
}

// --- HTTP Server ---

type bunServerState struct {
	rt          *Runtime
	mu          sync.Mutex
	listener    net.Listener
	server      *http.Server
	requests    chan pendingHTTPReq
	pending     map[int]chan httpResponse
	nextID      int
	gcCounter   int
	wsEnabled   bool          // true when Bun.serve() was called with websocket handlers
	wsMgr       *wsManager    // WebSocket connection manager
	idleTimeout time.Duration // configurable idle timeout

	// The JS request handlers, cached for direct calls (avoids JS parsing
	// per request). Each backend defines bunHandlers.
	handlers bunHandlers

	// upgradeRequests maps request IDs to pending upgrade state.
	upgradeMu       sync.Mutex
	upgradeRequests map[int]*pendingUpgrade
}

// pendingUpgrade holds the HTTP writer/request for a pending WebSocket upgrade.
type pendingUpgrade struct {
	w    http.ResponseWriter
	r    *http.Request
	done chan int // receives connID (or 0 on error)
}

type httpResponse struct {
	Status   int
	Headers  [][2]string // [name, value] pairs; a name may repeat (Set-Cookie)
	Body     string
	StreamID int    // non-zero: body is a js2go managed stream
	FilePath string // non-empty: serve static file
}

type pendingHTTPReq struct {
	ID          int
	Method      string
	URL         string // the request's URL, from incomingRequestHref
	HeadersJSON string // marshaled off the engine goroutine
	Body        string
}

// listenHostname is the host a server listens on for the hostname option:
// the wildcard address when it is empty, without the brackets an IPv6
// literal may be written with.
func listenHostname(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return "0.0.0.0"
	}
	if len(host) > 2 && strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		return host[1 : len(host)-1]
	}
	return host
}

// resolveListenHost resolves the hostname a server listens on to the
// address the listener would bind: a literal is itself, and a name goes
// through the resolver net.Listen uses, whose first answer it tries
// first.
func resolveListenHost(hostname string) (string, error) {
	if ip := net.ParseIP(hostname); ip != nil {
		return hostname, nil
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(context.Background(), hostname)
	if err != nil {
		return "", err
	}
	if len(addrs) == 0 {
		return "", fmt.Errorf("listen: %s resolves to no address", hostname)
	}
	return addrs[0].IP.String(), nil
}

func (s *bunServerState) start(hostname string, port int, perms *Permissions) (int, error) {
	// Resolve the hostname before binding: a literal is itself, a name
	// goes through the resolver the listener would use, and the first
	// address is the one net.Listen would bind. The permission check
	// runs on that address before anything binds.
	bindHost, err := resolveListenHost(hostname)
	if err != nil {
		return 0, err
	}
	if err := perms.CheckNet(netAddress(bindHost, port)); err != nil {
		return 0, err
	}
	ln, err := net.Listen("tcp", netAddress(bindHost, port))
	if err != nil {
		return 0, err
	}
	actualPort := port
	if tcp, ok := ln.Addr().(*net.TCPAddr); ok {
		actualPort = tcp.Port
	}

	if s.rt.gcConfig.GCPercent != 0 {
		debug.SetGCPercent(s.rt.gcConfig.GCPercent)
	}

	s.mu.Lock()
	s.listener = ln
	s.requests = make(chan pendingHTTPReq, 1024)
	s.pending = make(map[int]chan httpResponse)
	s.nextID = 0
	s.mu.Unlock()

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		// Parse the URL and marshal the headers off the engine goroutine.
		href, ok := incomingRequestHref(r.URL.String())
		if !ok {
			http.Error(w, "invalid request URL", http.StatusBadRequest)
			return
		}
		hdJSON := incomingHeadersJSON(r)

		s.mu.Lock()
		s.nextID++
		id := s.nextID
		respCh := make(chan httpResponse, 1)
		s.pending[id] = respCh
		s.mu.Unlock()

		// If this is a WebSocket upgrade request, store the writer/request
		// so the JS upgrade callback can perform the actual handshake.
		isUpgrade := s.wsEnabled && strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
		if isUpgrade {
			s.upgradeMu.Lock()
			if s.upgradeRequests == nil {
				s.upgradeRequests = make(map[int]*pendingUpgrade)
			}
			pu := &pendingUpgrade{w: w, r: r, done: make(chan int, 1)}
			s.upgradeRequests[id] = pu
			s.upgradeMu.Unlock()

			s.requests <- pendingHTTPReq{
				ID:          id,
				Method:      r.Method,
				URL:         href,
				HeadersJSON: string(hdJSON),
				Body:        string(body),
			}
			// Wake the event loop so it ticks the request out of the
			// requests channel immediately. Without this the JS side
			// sleeps up to pendingPollDefault (10ms) per request -
			// see eventloop.go RunEventLoopFor.
			s.rt.Wake()

			// Wait for upgrade to complete (or for a normal response).
			connID := <-pu.done

			s.upgradeMu.Lock()
			delete(s.upgradeRequests, id)
			s.upgradeMu.Unlock()

			if connID > 0 {
				// Upgrade succeeded — connection is now managed by wsManager.
				// Don't write anything to the ResponseWriter; it's been hijacked.
				s.mu.Lock()
				delete(s.pending, id)
				s.mu.Unlock()
				return
			}

			// Upgrade was not called or failed; fall through to normal response.
			resp := <-respCh

			s.mu.Lock()
			delete(s.pending, id)
			s.mu.Unlock()

			s.writeResponse(w, r, resp)
			return
		}

		s.requests <- pendingHTTPReq{
			ID:          id,
			Method:      r.Method,
			URL:         href,
			HeadersJSON: string(hdJSON),
			Body:        string(body),
		}
		// Wake the event loop so it ticks the request out of the
		// requests channel immediately. Without this the JS side
		// sleeps up to pendingPollDefault (10ms) per request -
		// see eventloop.go RunEventLoopFor.
		s.rt.Wake()

		resp := <-respCh

		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()

		s.writeResponse(w, r, resp)
	})

	s.server = &http.Server{Handler: mux}
	if s.idleTimeout > 0 {
		s.server.IdleTimeout = s.idleTimeout
		s.server.ReadHeaderTimeout = s.idleTimeout
	}
	go s.server.Serve(ln)

	return actualPort, nil
}

func (s *bunServerState) stop() {
	// Close all WebSocket connections first.
	if s.wsMgr != nil {
		s.wsMgr.closeAll()
	}
	if s.rt.gcConfig.GCPercent != 0 {
		debug.SetGCPercent(s.rt.gcConfig.GCPercent)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.server != nil {
		s.server.Close()
		s.server = nil
	}
	if s.listener != nil {
		s.listener.Close()
		s.listener = nil
	}
	for id, ch := range s.pending {
		ch <- httpResponse{Status: 503, Body: "server stopped"}
		delete(s.pending, id)
	}
}

func (s *bunServerState) respond(id int, resp httpResponse) {
	s.mu.Lock()
	ch, ok := s.pending[id]
	s.mu.Unlock()
	if ok {
		ch <- resp
	}
}

func (s *bunServerState) writeResponse(w http.ResponseWriter, r *http.Request, resp httpResponse) {
	setHeaderPairs(w.Header(), resp.Headers)

	// Streaming response via js2go stream.
	if resp.StreamID != 0 && s.rt.streamMgr != nil {
		stream := s.rt.streamMgr.getStream(resp.StreamID)
		if stream == nil {
			w.WriteHeader(500)
			w.Write([]byte("stream not found"))
			return
		}
		if resp.Status > 0 {
			w.WriteHeader(resp.Status)
		}
		flusher, _ := w.(http.Flusher)
		for {
			select {
			case chunk, ok := <-stream.dataCh:
				if !ok {
					return
				}
				if _, err := w.Write(chunk); err != nil {
					s.rt.streamMgr.cancelStream(resp.StreamID)
					return
				}
				if flusher != nil {
					flusher.Flush()
				}
			case <-stream.doneCh:
				for {
					select {
					case chunk := <-stream.dataCh:
						w.Write(chunk)
					default:
						if flusher != nil {
							flusher.Flush()
						}
						s.rt.streamMgr.removeStream(resp.StreamID)
						return
					}
				}
			}
		}
	}

	// Static file response.
	if resp.FilePath != "" {
		path, err := s.rt.servedFile(resp.FilePath)
		if err != nil {
			// The client does not learn which file it was.
			http.Error(w, "PermissionDenied: read access to the file of the response", http.StatusInternalServerError)
			return
		}
		http.ServeFile(w, r, path)
		return
	}

	// Normal buffered response with optional compression.
	body := []byte(resp.Body)
	ct := w.Header().Get("Content-Type")

	// Compress if body is large enough, content type is compressible, and not already encoded.
	if r != nil && len(body) >= 1024 && !strings.HasPrefix(ct, "text/event-stream") && w.Header().Get("Content-Encoding") == "" {
		encoding := negotiateEncoding(r.Header.Get("Accept-Encoding"))
		if encoding != "" {
			compressed, err := compressBody(body, encoding)
			if err == nil && len(compressed) < len(body) {
				w.Header().Set("Content-Encoding", encoding)
				w.Header().Del("Content-Length")
				body = compressed
			}
		}
	}

	if resp.Status > 0 {
		w.WriteHeader(resp.Status)
	}
	w.Write(body)
}

// servedFile is the path http.ServeFile is to answer with for path, the file
// of a response, when the policy lets scripts read it. ServeFile drops a ".."
// with the element before it, where the check takes it after the links before
// it, so both get the path without one. For a directory ServeFile answers
// with its index.html, which can be a link to a file elsewhere.
func (r *Runtime) servedFile(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if err := r.perms.CheckRead(path); err != nil {
		return "", err
	}
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		if err := r.perms.CheckRead(filepath.Join(path, "index.html")); err != nil {
			return "", err
		}
	}
	return path, nil
}

func negotiateEncoding(accept string) string {
	if accept == "" {
		return ""
	}
	// Simple quality-unaware negotiation: prefer br > gzip > deflate.
	a := strings.ToLower(accept)
	if strings.Contains(a, "br") {
		return "br"
	}
	if strings.Contains(a, "gzip") {
		return "gzip"
	}
	if strings.Contains(a, "deflate") {
		return "deflate"
	}
	return ""
}

func compressBody(data []byte, encoding string) ([]byte, error) {
	var buf bytes.Buffer
	switch encoding {
	case "gzip":
		w := gzip.NewWriter(&buf)
		w.Write(data)
		w.Close()
	case "deflate":
		w, _ := flate.NewWriter(&buf, flate.DefaultCompression)
		w.Write(data)
		w.Close()
	case "br":
		w := brotli.NewWriter(&buf)
		w.Write(data)
		w.Close()
	default:
		return nil, fmt.Errorf("unsupported encoding: %s", encoding)
	}
	return buf.Bytes(), nil
}

func escJS(s string) string {
	return jsEscaper.Replace(s)
}

// asyncRespKey names the global slot where an async handler's resolved response
// is stored while the event loop drains. Shared across backends so the JS
// wiring in buncompat.go and the Go-side lookup stay in sync.
func asyncRespKey(reqID int) string {
	return "__resp" + strconv.Itoa(reqID)
}

// incomingRequestHref returns the URL of a request a server received for the
// request target, as the Request constructor makes it from "http://localhost"
// + target: parsed and serialized by the URL parser. ok is false when that
// fails or the URL has credentials, which the constructor rejects. The
// handlers pass the URL to createRequest, which does not parse it again.
func incomingRequestHref(target string) (href string, ok bool) {
	u, err := parseWhatwgURL("http://localhost"+target, nil)
	if err != nil || u.username != "" || u.password != "" {
		return "", false
	}
	return u.serialize(), true
}

// incomingHeadersJSON returns the headers of a received request as a JSON
// object for the Headers constructor: lowercase names, the values of a name
// joined with ", " (the value Headers.get gives for them), and Host, which
// net/http moves out of r.Header.
func incomingHeadersJSON(r *http.Request) []byte {
	headers := make(map[string]string, len(r.Header)+1)
	for name, values := range r.Header {
		headers[strings.ToLower(name)] = strings.Join(values, ", ")
	}
	if _, ok := headers["host"]; !ok && r.Host != "" {
		headers["host"] = r.Host
	}
	b, _ := json.Marshal(headers)
	return b
}

// setHeaderPairs sets the headers of a response from [name, value] pairs: the
// first value of a name replaces a header set before, later values of the
// same name (Set-Cookie) are added.
func setHeaderPairs(h http.Header, pairs [][2]string) {
	set := make(map[string]bool, len(pairs))
	for _, p := range pairs {
		name := http.CanonicalHeaderKey(p[0])
		if set[name] {
			h.Add(name, p[1])
		} else {
			h.Set(name, p[1])
			set[name] = true
		}
	}
}

// parseHTTPResponse parses the response string from JS handler. headersJSON
// is a JSON list of [name, value] pairs.
// Formats:
//   - "__stream__:ID\nstatus\nheadersJSON" — streaming response
//   - "__file__:/path\nstatus\nheadersJSON" — static file response
//   - "__bytes_id__:<id>\nstatus\nheadersJSON" — buffered response with binary body
//   - "status\nheadersJSON\nbody" — normal buffered response
func parseHTTPResponse(raw string, payloads *bytePayloadStore) httpResponse {
	// Streaming response.
	if strings.HasPrefix(raw, "__stream__:") {
		parts := strings.SplitN(raw, "\n", 3)
		resp := httpResponse{Status: 200}
		if len(parts) >= 1 {
			idStr := strings.TrimPrefix(parts[0], "__stream__:")
			if n, err := strconv.Atoi(idStr); err == nil {
				resp.StreamID = n
			}
		}
		if len(parts) >= 2 {
			if n, err := strconv.Atoi(parts[1]); err == nil {
				resp.Status = n
			}
		}
		if len(parts) >= 3 && parts[2] != "" {
			json.Unmarshal([]byte(parts[2]), &resp.Headers)
		}
		return resp
	}

	// Binary buffered response: the payload store carries the bytes.
	if strings.HasPrefix(raw, "__bytes_id__:") {
		parts := strings.SplitN(raw, "\n", 3)
		resp := httpResponse{Status: 200}
		if len(parts) >= 1 {
			idStr := strings.TrimPrefix(parts[0], "__bytes_id__:")
			if id, err := strconv.Atoi(idStr); err == nil {
				resp.Body = string(payloads.take(id))
			}
		}
		if len(parts) >= 2 {
			if n, err := strconv.Atoi(parts[1]); err == nil {
				resp.Status = n
			}
		}
		if len(parts) >= 3 && parts[2] != "" {
			json.Unmarshal([]byte(parts[2]), &resp.Headers)
		}
		return resp
	}

	// Static file response.
	if strings.HasPrefix(raw, "__file__:") {
		parts := strings.SplitN(raw, "\n", 3)
		resp := httpResponse{Status: 200}
		if len(parts) >= 1 {
			resp.FilePath = strings.TrimPrefix(parts[0], "__file__:")
		}
		if len(parts) >= 2 {
			if n, err := strconv.Atoi(parts[1]); err == nil {
				resp.Status = n
			}
		}
		if len(parts) >= 3 && parts[2] != "" {
			json.Unmarshal([]byte(parts[2]), &resp.Headers)
		}
		return resp
	}

	// Normal buffered response.
	parts := strings.SplitN(raw, "\n", 3)
	resp := httpResponse{Status: 200}
	if len(parts) >= 1 {
		if n, err := strconv.Atoi(parts[0]); err == nil {
			resp.Status = n
		}
	}
	if len(parts) >= 2 && parts[1] != "" {
		json.Unmarshal([]byte(parts[1]), &resp.Headers)
	}
	if len(parts) >= 3 {
		resp.Body = parts[2]
	}
	return resp
}

// hasActive returns true if the server is running or WebSocket connections are active.
func (s *bunServerState) hasActive() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	serverRunning := s.server != nil
	s.mu.Unlock()
	if serverRunning {
		return true
	}
	if s.wsMgr != nil && s.wsMgr.hasActive() {
		return true
	}
	return false
}

// --- File APIs ---

func goBunFileRead(args []any) (any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("file: path required")
	}
	path, _ := args[0].(string)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func goBunFileWrite(args []any) (any, error) {
	if len(args) < 2 {
		return nil, fmt.Errorf("write: path and data required")
	}
	path, _ := args[0].(string)
	data, _ := args[1].([]byte)
	return float64(len(data)), os.WriteFile(path, data, 0o644)
}

func goBunFileSize(args []any) (any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("file: path required")
	}
	path, _ := args[0].(string)
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	return float64(info.Size()), nil
}

func goBunPasswordHash(args []any) (any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("password.hash: password required")
	}
	password, _ := args[0].(string)
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	return string(hash), nil
}

func goBunPasswordVerify(args []any) (any, error) {
	if len(args) < 2 {
		return nil, fmt.Errorf("password.verify: password and hash required")
	}
	password, _ := args[0].(string)
	hash, _ := args[1].(string)
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	return err == nil, nil
}

func goBunJSONCParse(args []any) (any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("JSONC.parse: input required")
	}
	src, _ := args[0].(string)
	b, err := hujson.Standardize([]byte(src))
	if err != nil {
		return nil, fmt.Errorf("JSONC.parse: %w", err)
	}
	return string(b), nil
}

func bunCompatJSSource() string {
	return strings.TrimSpace(`
(function() {
	var bytePayloadTake = globalThis.__ramuneUtil.bytePayloadTake;
	var bytePayloadPut = globalThis.__ramuneUtil.bytePayloadPut;
	// Pre-compiled request handler — avoids re-parsing JS on every request.
	globalThis.__bunExtract = function(r) {
		var s = r.status || 200;
		var wi = globalThis.__ramuneWebInternal;
		// Headers go as [name, value] pairs, so that each Set-Cookie value
		// stays a header of its own.
		var pairs = wi ? wi.headerPairs(r) : null;
		if (pairs === null) {
			// Not a Response of this runtime: { status, headers, body }.
			pairs = [];
			var h = r.headers;
			if (h && typeof h.forEach === 'function') {
				h.forEach(function(v, k) { pairs.push([String(k), String(v)]); });
			} else if (h && typeof h === 'object') {
				for (var k in h) pairs.push([k, String(h[k])]);
			}
		}
		var hd = JSON.stringify(pairs);
		var snapshot = wi ? wi.bodySnapshot(r) : null;
		var kind = snapshot ? snapshot.kind : '';
		if (kind === 'text') return s + '\n' + hd + '\n' + snapshot.text;
		if (kind === 'none') return s + '\n' + hd + '\n';
		if (kind === 'bytes') {
			// The buffered-string wire format carries only text; bytes go
			// through the payload store.
			return '__bytes_id__:' + bytePayloadPut(snapshot.bytes) + '\n' + s + '\n' + hd;
		}
		if (kind === 'stream') {
			var streamId = __go_stream_create_js2go();
			__streamPumpToGo(snapshot.stream, streamId);
			return '__stream__:' + streamId + '\n' + s + '\n' + hd;
		}
		if (kind === 'file') return '__file__:' + snapshot.fileObj._path + '\n' + s + '\n' + hd;
		return s + '\n' + hd + '\n' + (typeof r.body === 'string' ? r.body : '');
	};

	// The Request for a received request. url is already parsed and
	// serialized (incomingRequestHref), so createRequest does not parse it.
	function __incomingRequest(url, init) {
		var wi = globalThis.__ramuneWebInternal;
		return wi && typeof wi.createRequest === 'function' ? wi.createRequest(url, init) : new Request(url, init);
	}

	// An async handler's result: a record its reactions fill in with the
	// serialized response, which the Go side reads after each turn of the
	// event loop it runs while the request waits (globalThis
	// .__bunPendingResult hands the record over; requests are handled one
	// at a time on the engine goroutine). The reactions are attached inside
	// the call that made the Promise, so a rejection, which the server
	// answers with a 500 as Bun's does, is handled before the microtask
	// checkpoint that ends the call and is never reported as unhandled. A
	// record outlives a request that timed out without touching the next.
	function __bunAwaitResult(r) {
		var record = { done: false, raw: '' };
		function fail(e) {
			var text;
			try { text = String(e); } catch (_) { text = 'Error'; }
			record.raw = '500\n[]\n' + text;
			record.done = true;
		}
		r.then(function(v) {
			var raw;
			try { raw = __bunExtract(v); } catch (e) { fail(e); return; }
			record.raw = raw;
			record.done = true;
		}, fail);
		globalThis.__bunPendingResult = record;
		return '__async__';
	}

	// Fast path for HTTP-only requests (no WebSocket overhead).
	// body is the request's bytes, a Uint8Array, or undefined.
	globalThis.__bunHandleFast = function(method, url, headers, body) {
		var h = globalThis.__bunFetchHandler;
		if (!h) return '503\n\n';
		var r = h(__incomingRequest(url, { method: method, body: body, headers: headers }));
		if (r && typeof r.then === 'function') return __bunAwaitResult(r);
		return __bunExtract(r);
	};

	// WebSocket-aware path — passes server and reqId for upgrades.
	globalThis.__bunHandle = function(reqId, method, url, headers, body) {
		var h = globalThis.__bunFetchHandler;
		if (!h) return '503\n\n';
		var req = __incomingRequest(url, { method: method, body: body, headers: headers });
		req._reqId = reqId;
		var r = h(req, globalThis.__bunServerObj);
		if (r === undefined && globalThis.__bunLastUpgradeOk) {
			globalThis.__bunLastUpgradeOk = false;
			return '__upgrade__';
		}
		if (r && typeof r.then === 'function') return __bunAwaitResult(r);
		return __bunExtract(r);
	};

	// WebSocket connection wrappers tracked by connId.
	var __wsConns = {};

	// WebSocket event handler — called from Go via processWSEvents.
	globalThis.__wsHandleEvent = function(kind, connId, data, payloadId, isBinary) {
		var handlers = globalThis.__bunWSHandlers;
		if (!handlers) return;
		if (kind === 'open') {
			var ws = {
				_id: connId,
				data: null,
				readyState: 1,
				send: function(msg) {
					var binary = typeof msg === 'object' && msg !== null && (ArrayBuffer.isView(msg) || msg instanceof ArrayBuffer);
					__go_ws_send(connId, binary ? msg : String(msg));
				},
				close: function() {
					this.readyState = 3;
					__go_ws_close(connId);
				}
			};
			__wsConns[connId] = ws;
			if (handlers.open) {
				try { handlers.open(ws); } catch(e) {}
			}
		} else if (kind === 'message') {
			var ws = __wsConns[connId];
			if (ws && handlers.message) {
				var u8 = payloadId ? bytePayloadTake(payloadId) : new Uint8Array(0);
				var msg = isBinary ? u8 : new TextDecoder().decode(u8);
				try { handlers.message(ws, msg); } catch(e) {}
			}
		} else if (kind === 'close') {
			var ws = __wsConns[connId];
			if (ws) {
				ws.readyState = 3;
				if (handlers.close) {
					try { handlers.close(ws); } catch(e) {}
				}
				delete __wsConns[connId];
			}
		} else if (kind === 'error') {
			var ws = __wsConns[connId];
			if (ws && handlers.error) {
				try { handlers.error(ws, new Error(data)); } catch(e) {}
			}
		}
	};

	globalThis.Ramune = {
		serve: function(opts) {
			var port = (opts.port !== undefined && opts.port !== null) ? opts.port : 3000;
			// Store handler globally — Go calls it directly during event loop tick.
			globalThis.__bunFetchHandler = opts.fetch;

			// Store WebSocket handlers if provided.
			if (opts.websocket) {
				globalThis.__bunWSHandlers = opts.websocket;
			}

			var hostname = opts.hostname === undefined || opts.hostname === null ? '' : String(opts.hostname);
			var bound = JSON.parse(__go_bun_serve_start(port, !!opts.websocket, opts.idleTimeout || 0, hostname));

			var server = {
				port: bound.port,
				hostname: bound.hostname,
				url: new URL(bound.url),
				upgrade: function(req) {
					if (!req._reqId) return false;
					var connId = __go_ws_upgrade(req._reqId);
					if (connId && connId > 0) {
						globalThis.__bunLastUpgradeOk = true;
						return true;
					}
					return false;
				},
				stop: function() {
					__go_bun_serve_stop();
					globalThis.__bunFetchHandler = null;
					globalThis.__bunWSHandlers = null;
					globalThis.__bunServerObj = null;
				}
			};
			globalThis.__bunServerObj = server;
			return server;
		},

		file: function(path) {
			function readBytes() { return __go_bun_file_read(path); }
			function readText() { return new TextDecoder().decode(readBytes()); }
			return {
				_path: path,
				bytes: function() { return Promise.resolve(readBytes()); },
				arrayBuffer: function() { var u8 = readBytes(); return Promise.resolve(u8.buffer.slice(u8.byteOffset, u8.byteOffset + u8.byteLength)); },
				text: function() { return Promise.resolve(readText()); },
				json: function() { return Promise.resolve(JSON.parse(readText())); },
				size: (function() { try { return __go_bun_file_size(path); } catch(e) { return 0; } })(),
				// The path as given, as Bun's BunFile.name is.
				name: path,
				exists: function() { try { __go_bun_file_size(path); return true; } catch(e) { return false; } }
			};
		},

		write: function(path, data) {
			var out = typeof data === 'string' ? new TextEncoder().encode(data) : data;
			return Promise.resolve(__go_bun_file_write(path, out));
		},

		env: globalThis.process ? process.env : {},

		spawn: function(cmd) {
			var cp = require('child_process');
			if (typeof cmd === 'string') return cp.spawn('sh', ['-c', cmd]);
			var args = Array.isArray(cmd.cmd) ? cmd.cmd : [cmd.cmd];
			return cp.spawn(args[0], args.slice(1), {cwd: cmd.cwd, env: cmd.env});
		},

		version: '0.1.0-ramune',
		revision: 'ramune',

		sleep: function(ms) {
			return new Promise(function(resolve) { setTimeout(resolve, ms); });
		},

		hash: function(data) {
			var str = String(data);
			var hash = 2166136261;
			for (var i = 0; i < str.length; i++) {
				hash ^= str.charCodeAt(i);
				hash = (hash * 16777619) >>> 0;
			}
			return hash;
		},

		password: {
			hash: function(pw) { return Promise.resolve(__go_bun_password_hash(String(pw))); },
			verify: function(pw, h) { return Promise.resolve(__go_bun_password_verify(String(pw), String(h))); }
		},

		build: function(opts) {
			return new Promise(function(resolve, reject) {
				try {
					var result = JSON.parse(__go_bun_build(JSON.stringify(opts || {})));
					resolve(result);
				} catch(e) { reject(e); }
			});
		}
	};

	// --- Bun.plugin() ---
	var _plugins = [];
	globalThis.Ramune.plugin = function(pluginDef) {
		if (typeof pluginDef === 'function') {
			pluginDef = { setup: pluginDef };
		}
		var loaders = [];
		var build = {
			onLoad: function(opts, callback) {
				loaders.push({ filter: opts.filter, namespace: opts.namespace || 'file', loader: opts.loader, callback: callback });
			},
			module: function(name, exports) {
				var ramuneUtil = globalThis.__ramuneUtil;
				if (ramuneUtil && typeof ramuneUtil.setBuiltinModule === 'function') ramuneUtil.setBuiltinModule(name, exports);
			}
		};
		if (pluginDef.setup) pluginDef.setup(build);
		_plugins = _plugins.concat(loaders);
	};
	// Hook into require to check plugins.
	globalThis.__bunPluginResolve = function(path) {
		for (var i = 0; i < _plugins.length; i++) {
			var p = _plugins[i];
			if (p.filter && p.filter.test(path)) {
				return p;
			}
		}
		return null;
	};

	// --- Bun.JSONC ---
	globalThis.Ramune.JSONC = {
		parse: function(src) {
			return JSON.parse(__go_bun_jsonc_parse(src));
		}
	};

	// --- Bun.Archive ---
	globalThis.Ramune.Archive = {
		tar: function(opts) {
			var result = __go_bun_archive_tar(JSON.stringify(opts));
			return result;
		},
		untar: function(opts, data) {
			var result = __go_bun_archive_untar(JSON.stringify(opts), data || '');
			return JSON.parse(result);
		}
	};

	// --- Bun.CSRF ---
	globalThis.Ramune.CSRF = {
		generate: function(secret) { return __go_bun_csrf_generate(secret); },
		verify: function(secret, token) { return __go_bun_csrf_verify(secret, token); }
	};

	// Bun compatibility: Bun inherits from Ramune via prototype so existing
	// Bun.serve() / Bun.file() calls still resolve (reads fall through to
	// Ramune). Using Object.create instead of a direct-reference alias lets
	// the two namespaces diverge on properties that are documented as
	// different APIs: Ramune.WebView is the native glaze desktop view and
	// Bun.WebView is the headless CDP browser. With the old same-object
	// alias, the later CDP install clobbered the glaze one because both
	// names pointed at the same slot. Own-property writes on Bun now stay
	// local, so divergence works.
	globalThis.Bun = Object.create(globalThis.Ramune);

	// --- Bun.randomUUIDv7 ---
	// randomUUIDv7(encoding, timestamp) as Bun has it: a version 7 UUID for
	// the timestamp (Date.now() by default, or a Date's time), whose counter
	// orders the UUIDs of one millisecond (__go_bun_uuid_v7), in the
	// encoding: the dashed hex form, base64, base64url, a Buffer, or a
	// Buffer's string in another encoding Bun takes. A first argument that
	// is not a string is the timestamp. The errors are Bun's: the encoding is
	// checked first, and an error's code and toString come from a prototype
	// of its own. Both namespaces have the function as an own property.
	(function() {
		var reflectApply = Reflect.apply;
		var objectCreate = Object.create;
		var objectDefineProperty = Object.defineProperty;
		var objectSetPrototypeOf = Object.setPrototypeOf;
		var errorConstructor = Error;
		var typeErrorConstructor = TypeError;
		var rangeErrorConstructor = RangeError;
		var dateConstructor = Date;
		var dateNow = Date.now;
		var dateGetTime = Date.prototype.getTime;
		var stringValueOf = String.prototype.valueOf;
		var stringCharCodeAt = String.prototype.charCodeAt;
		var stringFromCharCode = String.fromCharCode;
		var stringConstructor = String;
		var mathFloor = Math.floor;
		var uint8ArrayConstructor = Uint8Array;
		var goUUIDv7 = __go_bun_uuid_v7;
		var encodings = {
			__proto__: null,
			hex: 'hex', base64: 'base64', base64url: 'base64url', buffer: 'buffer',
			utf8: 'utf8', 'utf-8': 'utf8', ucs2: 'utf16le', 'ucs-2': 'utf16le', utf16le: 'utf16le',
			latin1: 'latin1', binary: 'latin1', ascii: 'ascii'
		};
		var base64Digits = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
		var base64urlDigits = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_';
		var errorPrototypes = { __proto__: null };
		function bunError(constructor, name, code, message) {
			var prototype = errorPrototypes[code];
			if (prototype === undefined) {
				prototype = objectCreate(constructor.prototype, {
					name: { __proto__: null, value: name, writable: true, enumerable: true, configurable: true },
					code: { __proto__: null, value: code, writable: true, enumerable: true, configurable: true },
					toString: {
						__proto__: null,
						value: function toString() { return this.name + ' [' + this.code + ']: ' + this.message; },
						writable: true, enumerable: true, configurable: true
					}
				});
				errorPrototypes[code] = prototype;
			}
			var error = new constructor(message);
			var capture = errorConstructor.captureStackTrace;
			if (typeof capture === 'function') reflectApply(capture, errorConstructor, [error, bunError]);
			objectSetPrototypeOf(error, prototype);
			return error;
		}
		function hasBrand(value, method) {
			if (typeof value !== 'object' || value === null) return false;
			try {
				reflectApply(method, value, []);
				return true;
			} catch (e) {
				return false;
			}
		}
		function asciiLowerCase(text) {
			var out = '';
			for (var i = 0; i < text.length; i++) {
				var c = reflectApply(stringCharCodeAt, text, [i]);
				out += stringFromCharCode(c >= 65 && c <= 90 ? c + 32 : c);
			}
			return out;
		}
		function uuidBytes(text) {
			var bytes = new uint8ArrayConstructor(16);
			for (var i = 0, j = 0; j < 16; i += 2) {
				if (text[i] === '-') i++;
				bytes[j++] = parseInt(text[i] + text[i + 1], 16);
			}
			return bytes;
		}
		function base64(bytes, digits, pad) {
			var out = '';
			for (var i = 0; i < bytes.length; i += 3) {
				var n = bytes[i] << 16 | (i + 1 < bytes.length ? bytes[i + 1] << 8 : 0) | (i + 2 < bytes.length ? bytes[i + 2] : 0);
				out += digits[n >> 18 & 63] + digits[n >> 12 & 63];
				out += i + 1 < bytes.length ? digits[n >> 6 & 63] : (pad ? '=' : '');
				out += i + 2 < bytes.length ? digits[n & 63] : (pad ? '=' : '');
			}
			return out;
		}
		function decode(bytes, encoding) {
			var bufferConstructor = globalThis.Buffer;
			if (typeof bufferConstructor === 'function') {
				var buffer = bufferConstructor.from(bytes);
				return encoding === 'buffer' ? buffer : buffer.toString(encoding);
			}
			if (encoding === 'buffer') return bytes;
			if (encoding === 'utf8') return new TextDecoder().decode(bytes);
			var out = '';
			if (encoding === 'utf16le') {
				for (var i = 0; i < bytes.length; i += 2) out += stringFromCharCode(bytes[i] | bytes[i + 1] << 8);
				return out;
			}
			for (var k = 0; k < bytes.length; k++) out += stringFromCharCode(encoding === 'ascii' ? bytes[k] & 0x7f : bytes[k]);
			return out;
		}
		var randomUUIDv7 = {
			randomUUIDv7(encoding, timestamp) {
				var named = typeof encoding === 'string' || hasBrand(encoding, stringValueOf);
				var format = 'hex';
				if (named) {
					format = encodings[asciiLowerCase(typeof encoding === 'string' ? encoding : reflectApply(stringValueOf, encoding, []))];
					if (format === undefined) throw bunError(typeErrorConstructor, 'TypeError', 'ERR_UNKNOWN_ENCODING', 'Encoding must be one of base64, base64url, hex, or buffer');
				}
				var value = timestamp !== undefined ? timestamp : named ? undefined : encoding;
				if (value === undefined) {
					value = reflectApply(dateNow, dateConstructor, []);
				} else {
					if (hasBrand(value, dateGetTime)) value = reflectApply(dateGetTime, value, []);
					else if (typeof value !== 'number') throw bunError(typeErrorConstructor, 'TypeError', 'ERR_INVALID_ARG_TYPE', 'The "timestamp" property must be of type number. Received ' + typeof value);
					if (!(value >= 0 && value <= 281474976710655)) throw bunError(rangeErrorConstructor, 'RangeError', 'ERR_OUT_OF_RANGE', 'The value of "timestamp" is out of range. It must be >= 0 and <= 281474976710655. Received ' + stringConstructor(value));
					if (mathFloor(value) !== value) throw bunError(typeErrorConstructor, 'TypeError', 'ERR_INVALID_ARG_TYPE', 'The "timestamp" property must be of type integer. Received number');
				}
				var text = goUUIDv7(value);
				if (format === 'hex') return text;
				var bytes = uuidBytes(text);
				if (format === 'base64') return base64(bytes, base64Digits, true);
				if (format === 'base64url') return base64(bytes, base64urlDigits, false);
				return decode(bytes, format);
			}
		}.randomUUIDv7;
		var descriptor = { __proto__: null, value: randomUUIDv7, writable: true, enumerable: true, configurable: false };
		objectDefineProperty(globalThis.Ramune, 'randomUUIDv7', descriptor);
		objectDefineProperty(globalThis.Bun, 'randomUUIDv7', descriptor);
	})();

})();
`)
}
