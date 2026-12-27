//go:build !jsc

package ramune

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hajimehoshi/ekuma"

	"github.com/i2y/ramune/internal/namedscript"
)

// Engine returns the name of the JS engine backend.
func (r *Runtime) Engine() string { return "ekuma" }

// Runtime holds an Ekuma VM, a JavaScript engine written in Go.
// Multiple Runtimes can coexist in the same process. A VM must not be used
// from two goroutines at once, so each Runtime has a dedicated goroutine and
// every VM operation is dispatched to it. Unlike JavaScriptCore, Ekuma does
// not need that goroutine pinned to an OS thread.
// The Runtime is safe for concurrent use from multiple goroutines.
type Runtime struct {
	vm *ekuma.VM

	// jsCtx bounds the JavaScript that the Runtime runs: Close cancels it,
	// and ResourceLimits.MaxExecutionTime gives it a deadline.
	jsCtx    context.Context
	jsCancel context.CancelFunc
	// depth counts the calls into the VM that are running on the engine
	// goroutine through entry(). Only the outermost one passes jsCtx to the
	// VM: a context stops every call that runs under it, nested ones
	// included, and each call given a cancelable context pays for it.
	depth int
	// currentCtx is the context of the innermost EvalWithContext call that
	// is running, or nil. The VM stops every JavaScript call once the context
	// of any active call is done, but wazero checks only the context a wasm
	// call is given, so wasm calls run under this one (wasmInvokeContext).
	currentCtx context.Context

	// Dedicated engine goroutine dispatch.
	callCh    chan func()
	stopCh    chan struct{}
	doneCh    chan struct{}
	wakeCh    chan struct{}
	engineGID atomic.Int64

	scripts    scriptCache
	builtins   ekumaBuiltins
	sourceMaps *sourceMapStore

	nativeMethodSeq    int
	nativeReg          *nativeTypeRegistry
	fsMgr              *fsManager
	fswatchMgr         *fsWatchManager
	vmMgr              *vmManager
	procMgr            *processManager
	sockMgr            *socketManager
	tcpSrvMgr          *tcpServerManager
	udpMgr             *udpManager
	webviewMgr         *webviewManager
	workerMgr          *workerManager
	workerSelf         *workerSelf // the worker this Runtime runs, or nil
	webLocks           *webLockManager
	webLockClient      *webLockClient
	bytePayloads       *bytePayloadStore
	http2Mgr           *http2Manager
	sabMgr             *sharedMemoryManager
	nativePromiseCount atomic.Int32 // pending Go *promise.Promise[T] -> JS Promise bridges
	asyncCalls         atomic.Int64 // ids of the EvalAsync calls
	sqliteMgr          *sqliteManager
	streamMgr          *streamManager
	compressionMgr     *compressionManager
	fetchMgr           *fetchManager
	wsClientMgr        *wsClientManager
	bunSrv             *bunServerState
	poolHandleFn       ekuma.Value // __poolHandleFast, once a RuntimePool looks it up
	customTickMgrs     []TickManager
	nodeNetMgr         TickManager        // Node's net handles (net_node_unix.go), polled by HTTP handlers too
	cryptoNodeMgr      *cryptoNodeManager // Node's crypto jobs on the file system pool (crypto_node.go)
	readHandles        *readHandleManager // process.stdin and tty.ReadStream (stdio_read.go)
	env, procEnv       *envStore          // process.env's environment and the process's (env.go)
	timeOrigin         time.Time          // shared High Resolution Time origin
	wasm               *wasmState
	wasmMgr            *wasmManager
	webcryptoKeys      *webcryptoKeyCache // parsed CryptoKey material, by material
	gcConfig           GCConfig
	perms              *Permissions
	packageConfigs     *packageConfigCache // the package.json files the module loaders read (nodemodules.go)
	stdout             io.Writer
	stderr             io.Writer

	// winterSockMgr holds the WinterTC Sockets API's connections (sockets.go).
	winterSockMgr *winterSocketManager

	// OnReady hook: fn is invoked once when the event loop first
	// observes no pending work during a RunEventLoop[For] call.
	onReadyMu   sync.Mutex
	onReadyFn   func()
	onReadyDone bool

	// The program running in this Runtime (program.go), or nil.
	program atomic.Pointer[program]

	closeOnce sync.Once
	closed    atomic.Bool
}

// ekumaBuiltins are the built-ins the backend calls to convert values, and
// helpers written in JavaScript for what Ekuma's Go API does not offer.
// They are taken before any other code runs, so changes that scripts make
// to the globals do not affect them.
type ekumaBuiltins struct {
	objectFn      ekuma.Value // Object: ToObject, which wraps primitives
	stringFn      ekuma.Value // String: ToString, which also describes symbols
	numberFn      ekuma.Value // Number: ToNumber, which also converts BigInts
	jsonParse     ekuma.Value // JSON.parse
	jsonStringify ekuma.Value // JSON.stringify
	uint8Array    ekuma.Value // Uint8Array
	isArray       ekuma.Value // Array.isArray
	keys          ekuma.Value // the property names that for-in lists
	bytes         ekuma.Value // a Uint8Array over a buffer's bytes and its length (bufferSourceViewJS)
	goError       ekuma.Value // the exception that a GoFunc's error throws
}

// ekumaHelpersJS defines the helpers of ekumaBuiltins.
const ekumaHelpersJS = `(() => {
	const call = Function.prototype.call.bind(Function.prototype.call);
	const lengthOf = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(Uint8Array.prototype), 'length').get;
	const view = ` + bufferSourceViewJS + `;
	return {
		keys(o) {
			const names = [];
			for (const name in o) names.push(name);
			return names;
		},
		bytes(v) {
			const u = view(v);
			return u === undefined ? undefined : [u, call(lengthOf, u)];
		},
		// JavaScriptCore throws a GoFunc's error as its message, a string. An
		// Error whose string form is the message also works for code that
		// reads e.message or checks e instanceof Error.
		goError(message) {
			const e = new Error(message);
			e.toString = () => message;
			return e;
		},
	};
})()`

// userScriptName names, in stack traces and syntax errors, the scripts of
// the code that embedders and programs pass in: Exec, Eval,
// EvalWithContext, EvalAsync, CallbackContext's Eval and Exec, and
// vm.runInContext.
const userScriptName = "<eval>"

// internalScriptName names the runtime's own scripts: the event loop and the
// polyfills, and the code that the packages built on this one run as the
// runtime's (namedscript.ExecInternal). Traces show their frames as Node's
// show its node:internal modules' (see namedscript.Internal).
const internalScriptName = namedscript.Internal

// scriptCache keeps the parses of short sources that are evaluated more than
// once, such as the event loop's "__eventLoop.runTask(4)". A source is cached
// on its second evaluation, so the sources made for a single use, such as a
// call with an instance ID in it, do not fill the cache. Evaluating a parsed
// script again behaves as evaluating its source again.
type scriptCache struct {
	seen    map[scriptKey]struct{}
	scripts map[scriptKey]*ekuma.Script

	// ownBytes counts the long sources of the runtime's own that were parsed
	// for this Runtime alone (see startScripts).
	ownBytes int
}

// scriptKey is a source under a script name.
type scriptKey struct{ name, code string }

const (
	scriptCacheMaxLen = 256  // the longest source cached
	scriptCacheCap    = 256  // the most scripts kept, before the cache is emptied
	scriptSeenCap     = 4096 // the most sources seen once, before they are forgotten
)

func (c *scriptCache) parse(ctx context.Context, vm *ekuma.VM, name, code string) (*ekuma.Script, error) {
	if len(code) > scriptCacheMaxLen {
		return c.parseLong(ctx, vm, name, code)
	}
	key := scriptKey{name, code}
	if s, ok := c.scripts[key]; ok {
		return s, nil
	}
	s, err := vm.ParseScript(ctx, name, code)
	if err != nil {
		return nil, err
	}
	if c.seen == nil {
		c.seen = make(map[scriptKey]struct{})
		c.scripts = make(map[scriptKey]*ekuma.Script)
	}
	if _, ok := c.seen[key]; !ok {
		if len(c.seen) >= scriptSeenCap {
			clear(c.seen)
		}
		c.seen[key] = struct{}{}
		return s, nil
	}
	delete(c.seen, key)
	if len(c.scripts) >= scriptCacheCap {
		clear(c.scripts)
	}
	c.scripts[key] = s
	return s, nil
}

// New creates a new Ekuma runtime.
func New(opts ...Option) (*Runtime, error) {
	return newRuntime(opts)
}

// newInternal creates a Runtime without any restrictions.
// Used internally by worker_threads which requires a child Runtime.
func newInternal(opts ...Option) (*Runtime, error) {
	return newRuntime(opts)
}

func newRuntime(opts []Option) (*Runtime, error) {
	cfg := config{}
	for _, o := range opts {
		o(&cfg)
	}
	if err := cfg.resolveLocation(); err != nil {
		return nil, err
	}

	r := &Runtime{
		bytePayloads: newBytePayloadStore(),
		callCh:       make(chan func(), 64),
		stopCh:       make(chan struct{}),
		doneCh:       make(chan struct{}),
		wakeCh:       make(chan struct{}, 1),
		sourceMaps:   newSourceMapStore(),
	}
	if limits := cfg.resourceLimits; limits != nil && limits.MaxExecutionTime > 0 {
		r.jsCtx, r.jsCancel = context.WithTimeout(context.Background(), limits.MaxExecutionTime)
	} else {
		r.jsCtx, r.jsCancel = context.WithCancel(context.Background())
	}

	if cfg.gc != nil {
		r.gcConfig = *cfg.gc
	} else {
		r.gcConfig = DefaultGCConfig()
	}
	if cfg.permissions != nil {
		r.perms = cfg.permissions
	}
	r.customTickMgrs = cfg.tickManagers
	r.workerSelf = cfg.worker
	r.webLocks = cfg.webLocks
	r.env, r.procEnv = cfg.env, cfg.procEnv
	r.stdout = cfg.stdout
	if r.stdout == nil {
		r.stdout = os.Stdout
	}
	r.stderr = cfg.stderr
	if r.stderr == nil {
		r.stderr = os.Stderr
	}

	parseStartScriptsAhead(&cfg)
	initErr := make(chan error, 1)
	go r.ekumaLoop(cfg, initErr)

	if err := <-initErr; err != nil {
		r.jsCancel()
		return nil, err
	}
	return r, nil
}

// ekumaLoop is the dedicated goroutine for VM operations.
func (r *Runtime) ekumaLoop(cfg config, initErr chan<- error) {
	defer close(r.doneCh)

	r.engineGID.Store(goid())
	r.vm = &ekuma.VM{}

	if err := r.initBuiltins(); err != nil {
		initErr <- fmt.Errorf("ramune: failed to initialize Ekuma: %w", err)
		return
	}

	// V8's stack trace API, before the console's shims take the built-ins
	// they use (Error.captureStackTrace among them).
	if err := r.installRealmBuiltins(r.vm.InitialRealm(), true); err != nil {
		initErr <- fmt.Errorf("ramune: failed to install the built-ins: %w", err)
		return
	}

	// Install event loop (always — provides working setTimeout/setInterval).
	if err := r.installEventLoop(); err != nil {
		initErr <- fmt.Errorf("ramune: failed to install event loop: %w", err)
		return
	}

	// Install console (always — console.log should work in all modes).
	if err := r.installConsole(); err != nil {
		initErr <- fmt.Errorf("ramune: failed to install console: %w", err)
		return
	}

	if err := r.installWebAssembly(); err != nil {
		initErr <- fmt.Errorf("ramune: failed to install WebAssembly: %w", err)
		return
	}

	// The web platform layer (DOM events, messaging, URL) comes before the
	// Node.js, WinterTC and fetch polyfills that build on it.
	if cfg.webPlatform() {
		if err := r.installWebEvents(); err != nil {
			initErr <- fmt.Errorf("ramune: failed to install web events: %w", err)
			return
		}
		if err := r.installWebPerformance(); err != nil {
			initErr <- fmt.Errorf("ramune: failed to install performance: %w", err)
			return
		}
		if err := r.installWebURL(); err != nil {
			initErr <- fmt.Errorf("ramune: failed to install WHATWG URL: %w", err)
			return
		}
		if err := r.installLocation(cfg.locationHref); err != nil {
			initErr <- fmt.Errorf("ramune: failed to install location: %w", err)
			return
		}
		if err := r.installURLPattern(); err != nil {
			initErr <- fmt.Errorf("ramune: failed to install WHATWG URLPattern: %w", err)
			return
		}
		if err := r.installWebEncoding(); err != nil {
			initErr <- fmt.Errorf("ramune: failed to install WHATWG encoding: %w", err)
			return
		}
	}

	// The polyfills go through registerFuncLocked and execLocked, which every
	// backend implements, so they are the ones JavaScriptCore runs.
	if cfg.nodeCompat {
		for _, in := range []struct {
			name    string
			install func() error
		}{
			{"Node.js compat", r.installNodeCompat},
			{"async spawn", r.installAsyncSpawn},
			{"async fs", r.installAsyncFS},
			{"fs.watch", r.installFSWatch},
			{"vm module", r.installVM},
			{"async net", r.installAsyncNet},
			{"tcp server", r.installTCPServer},
			{"dgram", r.installDgram},
			{"Web Locks", r.installWebLocks},
			{"worker_threads", r.installWorkerThreads},
			{"http2", r.installHTTP2},
			{"SharedArrayBuffer", r.installSharedArrayBuffer},
			{"Web Streams", r.installWebStreams},
			{"stream bridge", r.installStreamBridge},
			{"WinterTC sockets", r.installSockets},
			{"Web Crypto", r.installWebCrypto},
			{"Bun compat", r.installBunCompat},
			{"CSRF", r.installCSRF},
			{"Archive", r.installArchive},
			{"cron", r.installCron},
			{"markdown", r.installMarkdown},
			{"WebView", r.installWebView},
			{"CDP", r.installCDP},
			{"bun:sqlite", r.installSQLite},
			// WinterTC gap APIs (CompressionStream, MessageChannel, etc.)
			{"WinterTC", r.installWinterTC},
		} {
			if err := in.install(); err != nil {
				initErr <- fmt.Errorf("ramune: failed to install %s: %w", in.name, err)
				return
			}
		}
	}

	// Without NodeCompat, WinterTC and fetch install the Web Streams they
	// build on, once, with the stream bridge fetch() reads bodies through.
	if !cfg.nodeCompat && (cfg.winterTC || cfg.withFetch) {
		if err := r.installWebStreams(); err != nil {
			initErr <- fmt.Errorf("ramune: failed to install Web Streams: %w", err)
			return
		}
		if err := r.installStreamBridge(); err != nil {
			initErr <- fmt.Errorf("ramune: failed to install stream bridge: %w", err)
			return
		}
	}
	if cfg.winterTC && !cfg.nodeCompat {
		if err := r.installWinterTC(); err != nil {
			initErr <- fmt.Errorf("ramune: failed to install WinterTC: %w", err)
			return
		}
		if err := r.installWebCrypto(); err != nil {
			initErr <- fmt.Errorf("ramune: failed to install Web Crypto: %w", err)
			return
		}
	}

	// Blob, File, FormData, Headers, Request and Response, on the Web
	// Streams above; then fetch() itself.
	if cfg.webPlatform() {
		if err := r.installWebFile(); err != nil {
			initErr <- fmt.Errorf("ramune: failed to install File API: %w", err)
			return
		}
		if err := r.installWebFetch(); err != nil {
			initErr <- fmt.Errorf("ramune: failed to install Fetch API: %w", err)
			return
		}
		if err := r.installFileReader(); err != nil {
			initErr <- fmt.Errorf("ramune: failed to install FileReader: %w", err)
			return
		}
		if err := r.installFetch(); err != nil {
			initErr <- fmt.Errorf("ramune: failed to install fetch: %w", err)
			return
		}
		if err := r.installWebSocketClient(); err != nil {
			initErr <- fmt.Errorf("ramune: failed to install WebSocket: %w", err)
			return
		}
	}

	if err := r.captureStartupGlobalsLocked(); err != nil {
		initErr <- fmt.Errorf("ramune: failed to capture startup globals: %w", err)
		return
	}
	if cfg.nodeCompat {
		if err := r.installProcessStateSwitchLocked(); err != nil {
			initErr <- fmt.Errorf("ramune: failed to install process state switch: %w", err)
			return
		}
	}

	// Install user-provided modules.
	for _, m := range cfg.modules {
		if err := r.loadModuleLocked(m); err != nil {
			initErr <- fmt.Errorf("ramune: failed to load module %q: %w", m.Name, err)
			return
		}
	}

	// Execute preload JS (polyfills, etc.) before loading dependency bundles.
	if cfg.preloadJS != "" {
		if err := r.execLocked(cfg.preloadJS); err != nil {
			initErr <- fmt.Errorf("ramune: failed to execute preload JS: %w", err)
			return
		}
	}

	// If Dependencies were specified, bundle and evaluate them.
	if len(cfg.dependencies) > 0 {
		bundle, nodeModulesDir, err := ensureBundle(cfg.dependencies, cfg.nodeCompat)
		if err != nil {
			initErr <- err
			return
		}
		if nodeModulesDir != "" {
			r.execLocked(fmt.Sprintf("globalThis.__nodeModulesDir = %q;", nodeModulesDir))
			r.execLocked(fmt.Sprintf("if (globalThis.process && globalThis.process.env) { globalThis.process.env.PATH = %q + ':' + (globalThis.process.env.PATH || ''); }", nodeModulesDir+"/.bin"))
		}
		if err := r.execLocked(bundle); err != nil {
			initErr <- fmt.Errorf("ramune: failed to load bundle: %w", err)
			return
		}
		if err := r.registerDependenciesLocked(cfg.dependencies); err != nil {
			initErr <- fmt.Errorf("ramune: failed to register bundled packages: %w", err)
			return
		}
	}

	initErr <- nil

	for {
		select {
		case fn := <-r.callCh:
			fn()
		case <-r.stopCh:
			return
		}
	}
}

// initBuiltins takes the built-ins and helpers of r.builtins.
func (r *Runtime) initBuiltins() error {
	ctx := context.Background()
	get := func(v ekuma.Value, path ...string) (ekuma.Value, error) {
		for _, name := range path {
			var err error
			if v, err = v.Get(ctx, name); err != nil {
				return ekuma.Undefined(), err
			}
		}
		if v.Type() != ekuma.TypeFunction {
			return ekuma.Undefined(), fmt.Errorf("%v is not a function", path)
		}
		return v, nil
	}
	helpers, err := r.evaluate(ekumaHelpersJS)
	if err != nil {
		return err
	}
	global := r.vm.Global()
	b := &r.builtins
	for _, f := range []struct {
		dst  *ekuma.Value
		from ekuma.Value
		path []string
	}{
		{&b.objectFn, global, []string{"Object"}},
		{&b.stringFn, global, []string{"String"}},
		{&b.numberFn, global, []string{"Number"}},
		{&b.jsonParse, global, []string{"JSON", "parse"}},
		{&b.jsonStringify, global, []string{"JSON", "stringify"}},
		{&b.uint8Array, global, []string{"Uint8Array"}},
		{&b.isArray, global, []string{"Array", "isArray"}},
		{&b.keys, helpers, []string{"keys"}},
		{&b.bytes, helpers, []string{"bytes"}},
		{&b.goError, helpers, []string{"goError"}},
	} {
		if *f.dst, err = get(f.from, f.path...); err != nil {
			return err
		}
	}
	return nil
}

// dispatch executes fn on the dedicated engine goroutine and waits for it.
// If called from the engine goroutine (e.g., inside a GoFunc callback),
// fn runs directly to avoid deadlock. After the engine goroutine has
// exited, fn does not run.
func (r *Runtime) dispatch(fn func()) {
	if r.engineGID.Load() == goid() {
		fn()
		return
	}
	done := make(chan struct{})
	select {
	case r.callCh <- func() {
		defer close(done)
		r.runOnVM(fn)
	}:
	case <-r.doneCh:
		return
	}
	select {
	case <-done:
	case <-r.doneCh:
		// The engine goroutine exited, before or after running fn.
	}
}

// vmUnusable is what Ekuma panics with when a VM is used after a context
// stopped a script in it.
const vmUnusable = "ekuma: VM is unusable"

// runOnVM runs fn, which uses the VM, on the engine goroutine. Once a
// context stopped a script, Ekuma's VM is over, and using it panics: fn does
// not run then, and an fn that goes on after its own script was stopped ends
// there. Any other panic goes on.
func (r *Runtime) runOnVM(fn func()) {
	defer func() {
		if p := recover(); p != nil && p != vmUnusable {
			panic(p)
		}
	}()
	r.vm.Global()
	fn()
}

// overErr is the error of an operation that did not run, as the Runtime is
// over: it was closed, or a context stopped a script in it.
func (r *Runtime) overErr() error {
	if errors.Is(r.jsCtx.Err(), context.DeadlineExceeded) && !r.closed.Load() {
		return fmt.Errorf("ramune: interrupted: execution time limit exceeded: %w", context.DeadlineExceeded)
	}
	return ErrAlreadyClosed
}

// interruptJS stops the JavaScript running in r, for a worker that is
// terminated: it cancels the context the VM runs under, which leaves r able
// to do nothing but Close.
func (r *Runtime) interruptJS() { r.jsCancel() }

// Close stops the dedicated engine goroutine, after stopping any JavaScript
// it is running. Every later operation fails with ErrAlreadyClosed.
func (r *Runtime) Close() error {
	r.closeOnce.Do(func() {
		r.closed.Store(true)
		if r.bytePayloads != nil {
			r.bytePayloads.clear()
		}
		if r.webcryptoKeys != nil {
			r.webcryptoKeys.clear()
		}
		if r.fetchMgr != nil {
			r.fetchMgr.closeAll()
		}
		if r.wsClientMgr != nil {
			r.wsClientMgr.closeAll()
		}
		if r.winterSockMgr != nil {
			r.winterSockMgr.closeAll()
		}
		if r.streamMgr != nil {
			r.streamMgr.closeAll()
		}
		if r.compressionMgr != nil {
			r.compressionMgr.closeAll()
		}
		if r.fswatchMgr != nil {
			r.fswatchMgr.closeAll()
		}
		if r.tcpSrvMgr != nil {
			r.tcpSrvMgr.closeAll()
		}
		if r.bunSrv != nil {
			r.bunSrv.stop()
		}
		if r.udpMgr != nil {
			r.udpMgr.closeAll()
		}
		if r.http2Mgr != nil {
			r.http2Mgr.closeAll()
		}
		if r.webviewMgr != nil {
			r.webviewMgr.closeAll()
		}
		if r.sqliteMgr != nil {
			r.sqliteMgr.closeAll()
		}
		for _, m := range r.customTickMgrs {
			m.Close()
		}
		if r.nativeReg != nil {
			r.nativeReg.clearInstances()
		}
		// Stop the JavaScript that is running, so the engine goroutine
		// gets back to its loop. The VM's memory is garbage collected.
		r.jsCancel()
		close(r.stopCh)
		<-r.doneCh
		if r.wasm != nil {
			r.wasm.close()
		}
	})
	return nil
}

// Eval evaluates JavaScript code and returns the result.
func (r *Runtime) Eval(code string) (*Value, error) {
	if r.closed.Load() {
		return nil, ErrAlreadyClosed
	}
	var val *Value
	err := r.overErr()
	r.dispatch(func() {
		val, err = r.evalUserLocked(code)
	})
	return val, err
}

// EvalWithContext evaluates JavaScript code and returns the result. When ctx
// is done, the evaluation stops at its next loop iteration or call, or does
// not start, and EvalWithContext returns ctx.Err() at once. A Runtime whose
// evaluation was stopped is over, as Ekuma cannot go on from there: every
// later operation fails with ErrAlreadyClosed, and Close releases it.
func (r *Runtime) EvalWithContext(ctx context.Context, code string) (*Value, error) {
	if r.closed.Load() {
		return nil, ErrAlreadyClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var val *Value
	err := r.overErr()
	eval := func() {
		err = nil
		if e := ctx.Err(); e != nil {
			err = e
			return
		}
		// Within a call, the evaluation may still use its own context: the
		// VM stops all the calls when the context of any of them is done.
		// Deriving it from an enclosing evaluation's context stops the wasm
		// calls made under it too when that one is done.
		parent := r.jsCtx
		if r.currentCtx != nil {
			parent = r.currentCtx
		}
		evalCtx, cancel := context.WithCancel(parent)
		defer cancel()
		defer context.AfterFunc(ctx, cancel)()
		r.depth++
		defer r.leave()
		previousCtx := r.currentCtx
		r.currentCtx = evalCtx
		defer func() { r.currentCtx = previousCtx }()
		result, e := r.evaluateIn(evalCtx, userScriptName, code)
		if e != nil {
			if ctx.Err() != nil && errors.Is(e, context.Canceled) {
				err = ctx.Err()
				return
			}
			err = r.jsError("Eval", e)
			return
		}
		val = r.wrapValue(result)
	}
	if r.engineGID.Load() == goid() {
		eval()
		return val, err
	}
	done := make(chan struct{})
	select {
	case r.callCh <- func() {
		defer close(done)
		r.runOnVM(eval)
	}:
	case <-r.doneCh:
		return nil, ErrAlreadyClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case <-done:
		return val, err
	case <-r.doneCh:
		return nil, ErrAlreadyClosed
	case <-ctx.Done():
		// eval stops the evaluation, or does not start it.
		return nil, ctx.Err()
	}
}

// Exec executes JavaScript code, discarding the result.
func (r *Runtime) Exec(code string) error {
	if r.closed.Load() {
		return ErrAlreadyClosed
	}
	err := r.overErr()
	r.dispatch(func() {
		err = r.execUserLocked(code)
	})
	return err
}

// entry returns the context for a call into the VM, and a function to call
// when the call returns. The outermost call gets r.jsCtx; a nested one runs
// under the context of the call it is nested in.
// Must be called on the engine goroutine.
func (r *Runtime) entry() (context.Context, func()) {
	ctx := context.Background()
	if r.depth == 0 {
		ctx = r.jsCtx
	}
	r.depth++
	return ctx, r.leave
}

func (r *Runtime) leave() { r.depth-- }

// reportUnhandledRejections has the VM pass each promise that is rejected
// without a handler to __webEvents.unhandledRejection once the pending jobs
// ran. Must be called on the engine goroutine, after the web events are
// installed.
func (r *Runtime) reportUnhandledRejections() error {
	notify, err := r.evaluate("__webEvents.unhandledRejection")
	if err != nil {
		return err
	}
	r.vm.SetUnhandledRejection(func(_ context.Context, promise, reason ekuma.Value) {
		// The context Ekuma passes is the outermost call's; notify runs
		// nested in that call, as entry() runs every reentrant call.
		ctx, leave := r.entry()
		defer leave()
		// notify only queues the rejection for the event loop, and
		// reports what goes wrong when the loop handles it.
		_, _ = notify.Invoke(ctx, promise, reason)
	})
	return nil
}

// evaluate parses and evaluates code of the runtime's own. Must be called on
// the engine goroutine.
func (r *Runtime) evaluate(code string) (ekuma.Value, error) {
	return r.evaluateAs(internalScriptName, code)
}

// evaluateAs parses and evaluates code as a script named name. Must be
// called on the engine goroutine.
func (r *Runtime) evaluateAs(name, code string) (ekuma.Value, error) {
	ctx, leave := r.entry()
	defer leave()
	return r.evaluateIn(ctx, name, code)
}

func (r *Runtime) evaluateIn(ctx context.Context, name, code string) (ekuma.Value, error) {
	s, err := r.scripts.parse(ctx, r.vm, name, code)
	if err != nil {
		return ekuma.Undefined(), err
	}
	return s.Evaluate(ctx)
}

// call calls the function fn with undefined as this.
// Must be called on the engine goroutine.
func (r *Runtime) call(fn ekuma.Value, args ...any) (ekuma.Value, error) {
	ctx, leave := r.entry()
	defer leave()
	return fn.Invoke(ctx, args...)
}

// jsError converts an error from the VM into the error the Runtime returns:
// a *JSError for an exception or a syntax error, and an error wrapping the
// cause of r.jsCtx when that stopped the call.
func (r *Runtime) jsError(where string, err error) error {
	var se *ekuma.ScriptError
	// A WebAssembly call that the runtime's context stopped throws wazero's
	// report of it, which the exception unwraps to: that is an interrupt. A
	// Go function's error that wraps a context error, while the runtime's
	// context is not done, is the script's exception.
	interrupted := r.jsCtx.Err() != nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled))
	if errors.As(err, &se) && !interrupted {
		msg, stack := r.exceptionInfo(se.Value)
		return &JSError{Context: where, Message: msg, Stack: stack}
	}
	var syntaxErr *ekuma.SyntaxError
	if errors.As(err, &syntaxErr) {
		return &JSError{Context: where, Message: syntaxErr.Error()}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("ramune: %s: interrupted: execution time limit exceeded: %w", where, err)
	}
	if errors.Is(err, context.Canceled) && r.closed.Load() {
		return fmt.Errorf("ramune: %s: interrupted: %w", where, ErrAlreadyClosed)
	}
	return &JSError{Context: where, Message: err.Error()}
}

// exceptionInfo returns the string form of a thrown value and, for an
// object, its stack property.
func (r *Runtime) exceptionInfo(exc ekuma.Value) (msg, stack string) {
	msg = r.toGoString(exc)
	if t := exc.Type(); t != ekuma.TypeObject && t != ekuma.TypeFunction {
		return msg, ""
	}
	s, err := exc.Get(context.Background(), "stack")
	if err != nil || s.Type() != ekuma.TypeString {
		return msg, ""
	}
	return msg, s.String()
}

// evalLocked evaluates JS of the runtime's own on the engine goroutine.
func (r *Runtime) evalLocked(code string) (*Value, error) {
	result, err := r.evalScriptLocked(code, "Eval")
	if err != nil {
		return nil, err
	}
	return r.wrapValue(result), nil
}

// evalUserLocked is evalLocked for code that an embedder or a program passes
// in, whose frames traces show as <eval>'s.
func (r *Runtime) evalUserLocked(code string) (*Value, error) {
	result, err := r.evalUserScriptLocked(code, "Eval")
	if err != nil {
		return nil, err
	}
	return r.wrapValue(result), nil
}

// evalNamedLocked evaluates code as a script named name, which stack traces
// show as its location, and returns its value.
func (r *Runtime) evalNamedLocked(code, name string) (*Value, error) {
	result, err := r.evalNamedScriptLocked(code, name, "Eval")
	if err != nil {
		return nil, err
	}
	return r.wrapValue(result), nil
}

// execNamedLocked is execLocked for a script named name.
func (r *Runtime) execNamedLocked(code, name string) error {
	_, err := r.evalNamedScriptLocked(code, name, "Exec")
	return err
}

// evalNamedScriptLocked evaluates code as a script named name and returns
// the raw value; context names the operation in its errors.
func (r *Runtime) evalNamedScriptLocked(code, name, context string) (ekuma.Value, error) {
	ctx, leave := r.entry()
	defer leave()
	s, err := r.vm.ParseScript(ctx, name, code)
	if err != nil {
		return ekuma.Undefined(), r.jsError(context, err)
	}
	result, err := s.Evaluate(ctx)
	if err != nil {
		return ekuma.Undefined(), r.jsError(context, err)
	}
	return result, nil
}

// evalScriptLocked evaluates JS of the runtime's own on the engine goroutine
// and returns the raw value.
func (r *Runtime) evalScriptLocked(code, context string) (ekuma.Value, error) {
	result, err := r.evaluate(code)
	if err != nil {
		return ekuma.Undefined(), r.jsError(context, err)
	}
	return result, nil
}

// evalUserScriptLocked is evalScriptLocked for code that an embedder or a
// program passes in (see userScriptName).
func (r *Runtime) evalUserScriptLocked(code, context string) (ekuma.Value, error) {
	result, err := r.evaluateAs(userScriptName, code)
	if err != nil {
		return ekuma.Undefined(), r.jsError(context, err)
	}
	return result, nil
}

// execLocked evaluates JS of the runtime's own on the engine goroutine,
// discarding the result.
func (r *Runtime) execLocked(code string) error {
	_, err := r.evalScriptLocked(code, "Exec")
	return err
}

// execUserLocked is execLocked for code that an embedder or a program passes
// in (see userScriptName).
func (r *Runtime) execUserLocked(code string) error {
	_, err := r.evalUserScriptLocked(code, "Exec")
	return err
}

// execInternalLocked is execLocked for the runtime's own code named name,
// namedscript.Internal or Dispatcher (whose frames traces leave out).
func (r *Runtime) execInternalLocked(code, name string) error {
	return r.execNamedLocked(code, name)
}

// GlobalObject returns the global object.
func (r *Runtime) GlobalObject() *Value {
	if r.closed.Load() {
		return nil
	}
	var val *Value
	r.dispatch(func() {
		val = r.wrapValue(r.vm.Global())
	})
	return val
}

// NewObject creates a new JavaScript object with the given properties.
func (r *Runtime) NewObject(props map[string]any) (*Value, error) {
	if r.closed.Load() {
		return nil, ErrAlreadyClosed
	}
	var val *Value
	err := r.overErr()
	r.dispatch(func() {
		obj := r.vm.ValueOf(map[string]any{})
		keys := make([]string, 0, len(props))
		for key := range props {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			jsVal, e := r.goToJS(props[key])
			if e != nil {
				err = fmt.Errorf("ramune: NewObject property %q: %w", key, e)
				return
			}
			if e := obj.Set(context.Background(), key, jsVal); e != nil {
				err = r.jsError("NewObject", e)
				return
			}
		}
		val, err = r.wrapValue(obj), nil
	})
	return val, err
}

// NewArray creates a new JavaScript array with the given items.
func (r *Runtime) NewArray(items ...any) (*Value, error) {
	if r.closed.Load() {
		return nil, ErrAlreadyClosed
	}
	var val *Value
	err := r.overErr()
	r.dispatch(func() {
		elems := make([]any, len(items))
		for i, item := range items {
			jsVal, e := r.goToJS(item)
			if e != nil {
				err = fmt.Errorf("ramune: NewArray item %d: %w", i, e)
				return
			}
			elems[i] = jsVal
		}
		val, err = r.wrapValue(r.vm.ValueOf(elems)), nil
	})
	return val, err
}

// NewUint8Array creates a JavaScript Uint8Array containing a copy of the
// given bytes.
func (r *Runtime) NewUint8Array(data []byte) (*Value, error) {
	if r.closed.Load() {
		return nil, ErrAlreadyClosed
	}
	var val *Value
	err := r.overErr()
	r.dispatch(func() {
		var v ekuma.Value
		if v, err = r.newUint8Array(data); err != nil {
			return
		}
		val = r.wrapValue(v)
	})
	return val, err
}

// drainUnprotectQueue is a no-op: Ekuma values are garbage collected.
func (r *Runtime) drainUnprotectQueue() {}
