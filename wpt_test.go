package ramune_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/i2y/ramune"
)

// wptDir is the root of the WPT checkout.
const wptDir = "test/wpt"

// wptOrigin stands in for the WPT server: the shell serves its URLs from
// wptDir.
const wptOrigin = "http://localhost:0"

// wptSkipByEngine lists test files that hang or panic on a specific backend
// and must be skipped to let the rest of the suite complete. Entries are
// tracked as bugs to fix rather than permanent skips.
var wptSkipByEngine = map[string]map[string]string{}

// wptResult collects results from a single WPT test assertion.
type wptResult struct {
	Status  int // 0=PASS,1=FAIL,2=TIMEOUT,3=NOTRUN
	Name    string
	Message string
}

// runWPTFile runs a single .any.js WPT test file and returns per-assertion results.
func runWPTFile(t *testing.T, testPath string) []wptResult {
	t.Helper()

	harness, err := os.ReadFile(filepath.Join(wptDir, "resources", "testharness.js"))
	if err != nil {
		t.Fatalf("cannot read testharness.js: %v", err)
	}

	testSrc, err := os.ReadFile(testPath)
	if err != nil {
		t.Fatalf("cannot read test %s: %v", testPath, err)
	}
	if !wptAppliesToRuntime(string(testSrc)) {
		t.Skipf("only for a ShadowRealm global: %s", metaGlobalRe.FindStringSubmatch(string(testSrc))[0])
		return nil
	}

	isWebSocketWPT := strings.Contains(filepath.ToSlash(testPath), "/websockets/")
	wsPort := 0
	if isWebSocketWPT {
		wsPort = startWPTWebSocketServer()
		testSrc = []byte(substituteWPTWebSocketTemplates(string(testSrc), wsPort))
	}

	// Parse META headers for script dependencies.
	metaScripts := parseMetaScripts(string(testSrc), filepath.Dir(testPath))

	// Load META script sources.
	var metaSrcs []wptScript
	for _, sp := range metaScripts {
		data, err := os.ReadFile(sp)
		if err != nil {
			t.Skipf("cannot read META script %s: %v", sp, err)
		}
		if isWebSocketWPT {
			data = []byte(substituteWPTWebSocketTemplates(string(data), wsPort))
		}
		metaSrcs = append(metaSrcs, wptScript{string(data), wptURL(sp)})
	}

	// The test sees the URL a browser would load it from, on the origin the
	// shell's fetch serves from the checkout.
	relDir := filepath.ToSlash(strings.TrimPrefix(filepath.Dir(testPath), wptDir+"/"))
	page := strings.TrimSuffix(filepath.Base(testPath), ".js") + ".html"

	// The configuration the CLI and the Workers runtime use. Console output
	// is discarded: console-log-large-array alone prints over 100 MB.
	r, err := ramune.New(ramune.NodeCompat(), ramune.WithFetch(),
		ramune.WithLocation(wptOrigin+"/"+relDir+"/"+page),
		ramune.WithStdout(io.Discard), ramune.WithStderr(io.Discard))
	if err != nil {
		t.Skipf("JSC not available: %v", err)
	}
	defer r.Close()

	if skips, ok := wptSkipByEngine[r.Engine()]; ok {
		if reason, hit := skips[filepath.Base(testPath)]; hit {
			t.Skipf("skip on %s: %s", r.Engine(), reason)
			return nil
		}
	}

	// Collect results via Go callback.
	var mu sync.Mutex
	var results []wptResult
	var completionDone bool
	// A browser is done with a page once its tests complete, whatever timers
	// the page leaves running, where a server runtime's event loop would run
	// an interval for ever: every run of the loop below ends when the
	// harness completes.
	pageCtx, pageDone := context.WithCancel(context.Background())
	if isWebSocketWPT {
		// A failed WebSocket test leaves an open socket, which correctly keeps
		// the runtime alive. A browser test page still has the runner's timeout.
		pageCtx, pageDone = context.WithTimeout(context.Background(), 10*time.Second)
	}
	defer pageDone()

	r.RegisterFunc("__wpt_result", func(args []any) (any, error) {
		if len(args) < 3 {
			return nil, nil
		}
		status, _ := args[0].(float64)
		name, _ := args[1].(string)
		message, _ := args[2].(string)
		mu.Lock()
		results = append(results, wptResult{
			Status:  int(status),
			Name:    name,
			Message: message,
		})
		mu.Unlock()
		return nil, nil
	})
	r.RegisterFunc("__wpt_done", func(args []any) (any, error) {
		mu.Lock()
		completionDone = true
		mu.Unlock()
		pageDone()
		return nil, nil
	})
	// __wpt_read serves the files of the WPT checkout, standing in for the
	// WPT server that a test fetches its resources from.
	r.RegisterFunc("__wpt_read", func(args []any) (any, error) {
		rel, _ := args[0].(string)
		p := filepath.Join(wptDir, filepath.FromSlash(rel))
		if rel == "" || !strings.HasPrefix(p, filepath.Clean(wptDir)+string(filepath.Separator)) {
			return nil, fmt.Errorf("outside the WPT checkout: %q", rel)
		}
		return os.ReadFile(p)
	})

	// Shim globals for testharness.js shell mode. fetch serves the origin of
	// the test's location from the checkout; every other URL fails, so the
	// tests stay offline.
	shim := fmt.Sprintf(`
		globalThis.self = globalThis;
		// A web global has no CommonJS module object; UMD bundles such as
		// compression's pako would export into NodeCompat's instead.
		delete globalThis.module;
		delete globalThis.exports;
		globalThis.GLOBAL = {
			isWindow: function() { return false; },
			isWorker: function() { return false; },
			isShadowRealm: function() { return false; }
		};
		(function() {
			var origin = %q, dir = %q;
			function resolve(s) {
				if (s.indexOf(origin + '/') === 0) s = s.slice(origin.length);
				else if (/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(s)) return null;
				var q = s.search(/[?#]/);
				if (q >= 0) s = s.slice(0, q);
				var parts = s.charAt(0) === '/' ? [] : dir.split('/');
				s.split('/').forEach(function(p) {
					if (p === '..') parts.pop();
					else if (p !== '.' && p !== '') parts.push(p);
				});
				return parts.join('/');
			}
			var types = { json: 'application/json', js: 'text/javascript', idl: 'text/plain', txt: 'text/plain', html: 'text/html', wasm: 'application/wasm' };
			// The runtime's fetch answers data: URLs, which need no network.
			var runtimeFetch = globalThis.fetch;
			var webInternal = globalThis.__ramuneWebInternal;
			// A response as fetch() makes one: immutable headers, the URL.
			function fileResponse(status, statusText, type, bytes, url) {
				return webInternal.createFetchResponse(webInternal.streams.createBytesStream(bytes),
					status, statusText, type === null ? [] : [['content-type', type]], url, false);
			}
			// The files stand in for HTTP resources, so report them through
			// the same mark-resource-timing implementation network fetch uses.
			// Their connection is necessarily already established: its times
			// clamp to fetchStart, as a reused connection's do.
			function reportFileTiming(startTime, url, status, type, bytes) {
				if (!webInternal || typeof webInternal.markResourceTiming !== 'function') return;
				var endTime = performance.now();
				webInternal.markResourceTiming({
					name: url,
					startTime: startTime,
					postRedirectStartTime: startTime,
					finalNetworkRequestStartTime: startTime,
					finalNetworkResponseStartTime: endTime,
					endTime: endTime,
					connection: {
						domainLookupStart: startTime, domainLookupEnd: startTime,
						connectStart: startTime, connectEnd: startTime,
						secureConnectionStart: 0, alpn: 'http/1.1'
					},
					encodedBodySize: bytes.length,
					decodedBodySize: bytes.length,
					contentTypeHeader: type || '',
					contentEncoding: '',
					responseStatus: status
				});
			}
			// In the worker flavor of WPT, testharness.js is imported as a
			// script and so has a resource entry. The runner evaluates it
			// directly; report that load through the same algorithm.
			try {
				var harnessBytes = __wpt_read('resources/testharness.js');
				var harnessTime = performance.now();
				reportFileTiming(harnessTime, origin + '/resources/testharness.js', 200, 'text/javascript', harnessBytes);
			} catch (e) {}
			// The WPT server handlers the shell stands in for, by the path
			// they are served at.
			var handlers = {
				// fetch/api/resources/echo-content.py: the request body, and
				// the request's method, Content-Length and Content-Type in
				// headers.
				'fetch/api/resources/echo-content.py': function(request, url, startTime) {
					var contentType = request.headers.get('content-type');
					return request.arrayBuffer().then(function(buffer) {
						var bytes = new Uint8Array(buffer);
						var response = webInternal.createFetchResponse(webInternal.streams.createBytesStream(bytes), 200, 'OK', [
							['x-request-method', request.method],
							['x-request-content-length', request.body === null ? 'NO' : String(bytes.length)],
							['x-request-content-type', contentType === null ? 'NO' : contentType],
							['content-type', 'text/plain']
						], url, false);
						reportFileTiming(startTime, url, 200, 'text/plain', bytes);
						return response;
					});
				},
				// fetch/api/resources/inspect-headers.py: the request headers
				// that the headers parameter names (|-separated), as
				// x-request-<name> headers, and with cors, the headers of a
				// CORS response.
				'fetch/api/resources/inspect-headers.py': function(request, url) {
					var query = new URL(url).searchParams, list = [], checked = [];
					// Python looks a name up without validating it, so an
					// empty or invalid one is only absent.
					var received = new Map();
					request.headers.forEach(function(value, name) { received.set(name, value); });
					if (query.has('headers')) {
						checked = query.get('headers').split('|');
						checked.forEach(function(name) {
							var value = received.get(name.toLowerCase());
							if (value !== undefined) list.push(['x-request-' + name, value]);
						});
					}
					if (query.has('cors')) {
						var origin = request.headers.get('origin');
						list.push(['access-control-allow-origin', origin === null ? '*' : origin]);
						list.push(['access-control-allow-credentials', 'true']);
						list.push(['access-control-allow-methods', 'GET, POST, HEAD']);
						list.push(['access-control-expose-headers', checked.map(function(name) { return 'x-request-' + name; }).join(', ')]);
						list.push(['access-control-allow-headers', query.has('allow_headers') ? query.get('allow_headers') : Array.from(received.keys()).join(', ')]);
					}
					list.push(['content-type', 'text/plain']);
					return Promise.resolve(webInternal.createFetchResponse(webInternal.streams.createBytesStream(new Uint8Array(0)), 200, 'OK', list, url, false));
				},
				// fetch/api/resources/trickle.py: after ms milliseconds (500
				// by default) the head, with Content-Type text/plain unless
				// notype is given; then count (50) lines of TEST_TRICKLE, ms
				// apart, and the end ms after the last.
				'fetch/api/resources/trickle.py': function(request, url) {
					var query = new URL(url).searchParams;
					var ms = query.has('ms') ? Number(query.get('ms')) : 500;
					var count = query.has('count') ? parseInt(query.get('count'), 10) : 50;
					var line = new TextEncoder().encode('TEST_TRICKLE\n');
					return request.arrayBuffer().then(function() {
						return new Promise(function(resolve) { setTimeout(resolve, ms); });
					}).then(function() {
						var sent = 0, timer;
						var body = new ReadableStream({
							type: 'bytes',
							start: function(controller) {
								function next() {
									if (sent === count) { controller.close(); return; }
									controller.enqueue(line.slice());
									sent++;
									timer = setTimeout(next, ms);
								}
								timer = setTimeout(next, ms);
							},
							cancel: function() { clearTimeout(timer); }
						});
						return webInternal.createFetchResponse(body, 200, 'OK',
							query.has('notype') ? [] : [['content-type', 'text/plain']], url, false);
					});
				},
				// wasm/webapi/status.py: a minimal valid module with the status
				// requested in the query, served as application/wasm.
				'wasm/webapi/status.py': function(request, url) {
					var status = 200;
					try { status = parseInt(new URL(url).searchParams.get('status') || '200', 10); } catch (e) {}
					if (!(status >= 0)) status = 200;
					return Promise.resolve(webInternal.createFetchResponse(webInternal.streams.createBytesStream(new Uint8Array([0,97,115,109,1,0,0,0])), status, '', [['content-type', 'application/wasm']], url, false));
				}
			};
			globalThis.fetch = function fetch(input, init) {
				var startTime = performance.now();
				// The steps of fetch() up to the network: the Request and
				// its checks, the signal.
				var request;
				try { request = new Request(input, init); } catch (e) { return Promise.reject(e); }
				if (request.signal.aborted) return Promise.reject(request.signal.reason);
				var s = request.url;
				// Neither a data: nor a blob: URL goes to the network: the
				// runtime's fetch() gives its response.
				if ((s.slice(0, 5) === 'data:' || s.slice(0, 5) === 'blob:') && typeof runtimeFetch === 'function') return runtimeFetch(request);
				var path = resolve(s);
				if (path === null) return Promise.reject(new TypeError('WPT shell: no network access to ' + s));
				var url = s.split('#')[0];
				if (Object.prototype.hasOwnProperty.call(handlers, path)) return handlers[path](request, url, startTime);
				// Any other .py resource is a handler of the WPT server, which
				// the shell cannot run.
				if (/\.py$/.test(path)) return Promise.reject(new TypeError('WPT shell: no server handler for ' + s));
				return new Promise(function(resolve, reject) {
					// A network response never arrives synchronously; serve the
					// file on the next turn, then record the end of its body.
					// Aborting the fetch() call before then rejects it with the
					// signal's abort reason, as fetch() does.
					var signal = request.signal, timer;
					function onAbort() {
						clearTimeout(timer);
						reject(signal.reason);
					}
					signal.addEventListener('abort', onAbort);
					timer = setTimeout(function() {
						signal.removeEventListener('abort', onAbort);
						var bytes;
						try { bytes = __wpt_read(path); } catch (e) {
							bytes = new Uint8Array(0);
							reportFileTiming(startTime, url, 404, null, bytes);
							resolve(fileResponse(404, 'Not Found', null, bytes, url));
							return;
						}
						var type = types[path.slice(path.lastIndexOf('.') + 1)] || 'application/octet-stream';
						// wptserve applies a resource's companion .headers file.
						var headersFile = null;
						try { headersFile = __wpt_read(path + '.headers'); } catch (e) {}
						if (headersFile !== null) {
							new TextDecoder().decode(headersFile).split(/\r?\n/).forEach(function(line) {
								var m = /^([^:]+):\s*(.*)$/.exec(line);
								if (m && m[1].toLowerCase() === 'content-type') type = m[2];
							});
						}
						// wptserve's pipe=header(name,value), which the streaming
						// MIME type tests use. It sets the field even to an empty value.
						var hm = /^header\(([^,]+),(.*)\)$/.exec(new URL(url).searchParams.get('pipe') || '');
						if (hm && hm[1].toLowerCase() === 'content-type') type = hm[2];
						reportFileTiming(startTime, url, 200, type, bytes);
						resolve(fileResponse(200, 'OK', type, bytes, url));
					}, 0);
				});
			};
		})();
	`, wptOrigin, relDir)

	// Result collection hooks (must be registered after testharness.js loads).
	hooks := `
		add_result_callback(function(test) {
			__wpt_result(test.status, test.name, test.message || '');
		});
		add_completion_callback(function(tests, status) {
			__wpt_done();
		});
		globalThis.__wpt_tests = new Set();
		add_test_state_callback(function(test) { __wpt_tests.add(test); });
		// The page's scripts run one at a time, and the shell environment
		// would take the page as loaded after the first. As in a dedicated
		// worker, the harness instead waits for done(), which the runner
		// calls after the test script, as WPT's worker wrapper does.
		setup({ explicit_done: true });
		// idlharness decides which interfaces must exist from the global's
		// interface, and a WinterTC global corresponds to a worker's. This
		// comes after testharness.js, which would otherwise expect to talk
		// to a parent page the way a worker does.
		globalThis.DedicatedWorkerGlobalScope = function DedicatedWorkerGlobalScope() { throw new TypeError('Illegal constructor'); };
		Object.defineProperty(DedicatedWorkerGlobalScope, Symbol.hasInstance, { value: function(v) { return v === globalThis; } });
	`

	// The scripts of the test page, in its order: shim, testharness.js,
	// hooks, the META scripts, the test. Each runs as a script of its own,
	// as each is a script element of the page: a "use strict" directive at
	// the top of one applies to that script alone. The page's own scripts
	// have the URLs the WPT server serves them at, which stack traces and
	// error events report; the runner's have none.
	scripts := []wptScript{{shim, ""}, {string(harness), wptURL(filepath.Join(wptDir, "resources", "testharness.js"))}, {hooks, ""}}
	scripts = append(scripts, metaSrcs...)
	scripts = append(scripts, wptScript{string(testSrc), wptURL(testPath)}, wptScript{"done();", ""})
	for _, script := range scripts {
		var err error
		if script.url == "" {
			err = r.Exec(script.source)
		} else {
			err = ramune.ExecNamed(r, script.source, script.url)
		}
		if err != nil {
			// A script that throws while loading is a failure of the file:
			// what it would have registered never ran. As in a browser,
			// the page's other scripts still run.
			t.Logf("WPT exec error: %v", err)
			mu.Lock()
			results = append(results, wptResult{Status: 1, Name: "(load error)", Message: err.Error()})
			mu.Unlock()
		}
	}

	// Run event loop for async/promise tests.
	_ = r.RunEventLoopWithContext(pageCtx)

	// A browser keeps a test page alive while its tests run, so a timer
	// that does not keep a server runtime's event loop alive, such as
	// AbortSignal.timeout()'s, still fires there. While tests are pending
	// and such timers are set, keep the loop running until the next of
	// them, within the WPT runner's timeout for a test file.
	pageDeadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(pageDeadline) {
		mu.Lock()
		done := completionDone
		mu.Unlock()
		if done {
			break
		}
		next, err := r.Eval("__eventLoop.nextDelay()")
		if err != nil {
			break
		}
		delay, err := next.Float64()
		next.Close()
		if err != nil || delay < 0 {
			break
		}
		if err := r.Exec(fmt.Sprintf("setTimeout(function() {}, %v)", delay)); err != nil {
			break
		}
		_ = r.RunEventLoopWithContext(pageCtx)
	}

	// If completion callback never fired, call done() manually.
	mu.Lock()
	done := completionDone
	mu.Unlock()
	if !done {
		_ = r.Exec("if (typeof done === 'function') { try { done(); } catch(e) {} }")
		_ = r.RunEventLoopWithContext(pageCtx)
		mu.Lock()
		done = completionDone
		mu.Unlock()
	}
	// The event loop is idle and tests are still pending: nothing can
	// settle them any more. As under the WPT runner's timeout, a started
	// test times out and one still waiting its turn (promise_test runs
	// one at a time) is reported as not run.
	if !done {
		_ = r.Exec(`if (typeof __wpt_tests === 'object') __wpt_tests.forEach(function(t) {
			try {
				if (t.phase === t.phases.INITIAL) { t.phase = t.phases.HAS_RESULT; t.done(); }
				else if (t.phase < t.phases.HAS_RESULT) t.timeout();
			} catch (e) {}
		});`)
		_ = r.RunEventLoopWithContext(pageCtx)
	}

	return results
}

var metaScriptRe = regexp.MustCompile(`// META: script=(.+)`)

// parseMetaScripts extracts // META: script= paths from test source.
func parseMetaScripts(src, testDir string) []string {
	matches := metaScriptRe.FindAllStringSubmatch(src, -1)
	var paths []string
	for _, m := range matches {
		p := strings.TrimSpace(m[1])
		// The WPT server serves the WebIDL parser under this name.
		if p == "/resources/WebIDLParser.js" {
			p = "/resources/webidl2/lib/webidl2.js"
		}
		if strings.HasPrefix(p, "/") {
			// Absolute WPT path.
			paths = append(paths, filepath.Join(wptDir, p))
		} else {
			// Relative to test file.
			paths = append(paths, filepath.Join(testDir, p))
		}
	}
	return paths
}

// wptScript is a script of a test page and the URL it has there, or "" for
// the runner's own.
type wptScript struct {
	source string
	url    string
}

// wptURL is the URL the WPT server serves the file at path in the checkout
// at.
func wptURL(path string) string {
	return wptOrigin + "/" + filepath.ToSlash(strings.TrimPrefix(filepath.Clean(path), filepath.Clean(wptDir)+string(filepath.Separator)))
}

// wptCategory defines a set of WPT tests to run.
type wptCategory struct {
	Name  string
	Files []string // .any.js file paths
}

// discoverWPTTests finds .any.js files under a WPT directory, including
// .https.any.js ones: a server runtime has no insecure context that hides
// APIs, so "https" only names how the WPT server serves the test.
func discoverWPTTests(dir string) []string {
	var files []string
	_ = filepath.Walk(filepath.Join(wptDir, dir), func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".any.js") {
			return nil
		}
		files = append(files, path)
		return nil
	})
	return files
}

var metaGlobalRe = regexp.MustCompile(`(?m)^// META: global=(.+)$`)

// wptAppliesToRuntime reports whether a test's META global list names a
// global a runtime like this one stands in for. Window-only tests still run:
// most need nothing but Web APIs (IdnaTestV2 is window-only to save time).
// Tests only for a ShadowRealm global check what a realm without Web APIs
// lacks, so they do not apply.
func wptAppliesToRuntime(src string) bool {
	m := metaGlobalRe.FindStringSubmatch(src)
	if m == nil {
		return true
	}
	for _, g := range strings.Split(m[1], ",") {
		if !strings.HasPrefix(strings.TrimSpace(g), "shadowrealm") {
			return true
		}
	}
	return false
}

func TestWPT(t *testing.T) {
	if _, err := os.Stat(filepath.Join(wptDir, "resources", "testharness.js")); err != nil {
		t.Skip("WPT checkout not found; run: git clone --depth 1 --filter=blob:none --sparse https://github.com/web-platform-tests/wpt.git test/wpt")
	}

	categories := []wptCategory{
		{"encoding", discoverWPTTests("encoding")},
		{"url", discoverWPTTests("url")},
		{"urlpattern", discoverWPTTests("urlpattern")},
		{"dom/abort", discoverWPTTests("dom/abort")},
		{"dom/events", discoverWPTTests("dom/events")},
		{"web-locks", discoverWPTTests("web-locks")},
		{"compression", discoverWPTTests("compression")},
		{"streams", discoverWPTTests("streams")},
		{"webmessaging", discoverWPTTests("webmessaging")},
		{"FileAPI", discoverWPTTests("FileAPI")},
		{"hr-time", discoverWPTTests("hr-time")},
		{"performance-timeline", discoverWPTTests("performance-timeline")},
		{"resource-timing", discoverWPTTests("resource-timing")},
		{"user-timing", discoverWPTTests("user-timing")},
		{"html/webappapis/atob", discoverWPTTests("html/webappapis/atob")},
		{"html/webappapis/timers", discoverWPTTests("html/webappapis/timers")},
		{"html/webappapis/microtask-queuing", discoverWPTTests("html/webappapis/microtask-queuing")},
		{"html/webappapis/structured-clone", discoverWPTTests("html/webappapis/structured-clone")},
		{"html/webappapis/scripting", discoverWPTTests("html/webappapis/scripting")},
		{"html/webappapis/system-state-and-capabilities", discoverWPTTests("html/webappapis/system-state-and-capabilities")},
		// Structured cloning through MessageChannel. The directory's other
		// tests need a browser's cross-origin isolation or Notifications.
		{"html/infrastructure/safe-passing-of-structured-data", []string{
			filepath.Join(wptDir, "html", "infrastructure", "safe-passing-of-structured-data", "messagechannel.any.js"),
		}},
		{"fetch/api/headers", discoverWPTTests("fetch/api/headers")},
		{"fetch/api/request", discoverWPTTests("fetch/api/request")},
		{"fetch/api/response", discoverWPTTests("fetch/api/response")},
		{"fetch/api/body", discoverWPTTests("fetch/api/body")},
		{"fetch/data-urls", discoverWPTTests("fetch/data-urls")},
		{"fetch/range", discoverWPTTests("fetch/range")},
		{"xhr/formdata", discoverWPTTests("xhr/formdata")},
		// The (Blob/File) subtests expect a Blob's type to be parsed as a
		// MIME type, which the File API does not do: it only lowercases the
		// type and drops one with code points outside U+0020 to U+007E
		// (w3c/FileAPI#43).
		{"mimesniff/mime-types", discoverWPTTests("mimesniff/mime-types")},
		{"console", discoverWPTTests("console")},
		{"webidl", discoverWPTTests("webidl")},
		{"wasm/jsapi", discoverWPTTests("wasm/jsapi")},
		{"wasm/webapi", discoverWPTTests("wasm/webapi")},
		{"WebCryptoAPI", discoverWPTTests("WebCryptoAPI")},
		{"websockets", discoverWPTTests("websockets")},
		// WebIDL checks of interfaces whose other tests are not run here.
		{"idlharness", []string{
			filepath.Join(wptDir, "dom", "idlharness.any.js"),
			filepath.Join(wptDir, "fetch", "api", "idlharness.https.any.js"),
		}},
	}

	var totalPass, totalFail, totalSkip int

	for _, cat := range categories {
		if len(cat.Files) == 0 {
			continue
		}
		t.Run(cat.Name, func(t *testing.T) {
			var catPass, catFail int
			for _, f := range cat.Files {
				testName := strings.TrimPrefix(f, wptDir+"/")
				t.Run(strings.TrimPrefix(testName, cat.Name+"/"), func(t *testing.T) {
					results := runWPTFile(t, f)
					if len(results) == 0 {
						t.Logf("  [SKIP] %s (no assertions)", testName)
						totalSkip++
						return
					}
					var filePass, fileFail int
					for _, r := range results {
						switch r.Status {
						case 0: // PASS
							filePass++
						case 1: // FAIL
							fileFail++
							t.Logf("  FAIL: %s - %s", r.Name, r.Message)
						case 2: // TIMEOUT
							fileFail++
							t.Logf("  TIMEOUT: %s", r.Name)
						case 3: // NOTRUN: counted against the file, as on wpt.fyi
							fileFail++
							t.Logf("  NOTRUN: %s", r.Name)
						}
					}
					catPass += filePass
					catFail += fileFail
					t.Logf("  file %s: %d pass, %d fail", testName, filePass, fileFail)
				})
			}
			totalPass += catPass
			totalFail += catFail
			t.Logf("  %s: %d pass, %d fail", cat.Name, catPass, catFail)
		})
	}

	fmt.Fprintf(os.Stderr, "\n=== WPT Summary ===\n")
	fmt.Fprintf(os.Stderr, "PASS: %d  FAIL: %d  SKIP: %d  TOTAL: %d\n", totalPass, totalFail, totalSkip, totalPass+totalFail+totalSkip)
	if totalPass+totalFail > 0 {
		fmt.Fprintf(os.Stderr, "Pass rate: %.1f%%\n", float64(totalPass)/float64(totalPass+totalFail)*100)
	}
}
