//go:build jsc

package ramune

import (
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Engine returns the name of the JS engine backend.
func (r *Runtime) Engine() string { return "jsc" }

// Runtime holds a loaded JavaScriptCore library and a global JS context.
// Multiple Runtimes can coexist in the same process — each gets a dedicated
// OS thread for JSC access. All JSC operations are dispatched to this thread
// via a channel, ensuring thread identity across calls (required by JSC).
// The Runtime is safe for concurrent use from multiple goroutines.
type Runtime struct {
	handle uintptr // Dlopen handle
	group  uintptr // JSContextGroupRef (independent VM per Runtime)
	ctx    uintptr // JSGlobalContextRef

	// Dedicated JSC thread dispatch. All JSC operations are serialized
	// through callCh to a goroutine permanently pinned to one OS thread.
	callCh chan func()   // dispatch JSC operations to dedicated goroutine
	stopCh chan struct{} // signal the dedicated goroutine to exit
	// runLoop is the engine thread's native run loop, which JSC's deferred
	// work runs on; the thread sleeps in it when idle (runloop_jsc*.go).
	runLoop jscRunLoop
	doneCh  chan struct{} // closed when dedicated goroutine has exited
	// released is set, on the dedicated goroutine, once Close has released
	// the context: the goroutine runs nothing after that.
	released bool
	wakeCh   chan struct{} // wakes event loop when async events arrive (buffered 1)
	jscGID   atomic.Int64  // goroutine ID of the dedicated JSC goroutine (0 = not set)

	// sourceMaps stays nil: JavaScriptCore formats its own stack traces,
	// whose frames show the positions of the code it runs.
	sourceMaps *sourceMapStore

	// --- Context ---
	jsContextGroupCreate         func() uintptr
	jsContextGroupRelease        func(uintptr)
	jsGlobalContextCreate        func(uintptr) uintptr // used on Linux
	jsGlobalContextCreateInGroup func(uintptr, uintptr) uintptr
	jsGlobalContextRelease       func(uintptr)
	jsContextGetGlobalObject     func(uintptr) uintptr

	// The JSValueRef* exception parameters are typed *uintptr, never uintptr:
	// passing &exc as a typed pointer makes the compiler put exc on the heap.
	// JSC writes the exception when the call returns, and a Go callback that
	// ran during the call can have grown or shrunk the goroutine stack, so a
	// stack address converted to uintptr would point at the old stack.

	// --- Evaluation ---
	jsEvaluateScript func(uintptr, uintptr, uintptr, uintptr, int32, *uintptr) uintptr

	// --- GC ---
	jsGarbageCollect     func(uintptr)
	jsCollectGarbageSync func(uintptr) // JSSynchronousGarbageCollectForDebugging; nil without it (collectGarbageLocked)

	// --- String ---
	jsStringCreateWithUTF8CString     func(string) uintptr // use jsStringCreate
	jsStringCreateWithCharacters      func(*uint16, uint64) uintptr
	jsStringRelease                   func(uintptr)
	jsStringGetMaximumUTF8CStringSize func(uintptr) uint64
	jsStringGetUTF8CString            func(uintptr, []byte, uint64) uint64
	jsStringGetLength                 func(uintptr) uint64
	jsStringGetCharactersPtr          func(uintptr) uintptr

	// --- Value type checking ---
	jsValueGetType     func(uintptr, uintptr) int32
	jsValueIsUndefined func(uintptr, uintptr) bool
	jsValueIsNull      func(uintptr, uintptr) bool
	jsValueIsBoolean   func(uintptr, uintptr) bool
	jsValueIsNumber    func(uintptr, uintptr) bool
	jsValueIsString    func(uintptr, uintptr) bool
	jsValueIsObject    func(uintptr, uintptr) bool

	// --- Value creation ---
	jsValueMakeUndefined func(uintptr) uintptr
	jsValueMakeNull      func(uintptr) uintptr
	jsValueMakeBoolean   func(uintptr, bool) uintptr
	jsValueMakeNumber    func(uintptr, float64) uintptr
	jsValueMakeString    func(uintptr, uintptr) uintptr

	// --- Value conversion ---
	jsValueToBoolean    func(uintptr, uintptr) bool
	jsValueToNumber     func(uintptr, uintptr, *uintptr) float64
	jsValueToStringCopy func(uintptr, uintptr, *uintptr) uintptr
	jsValueToObject     func(uintptr, uintptr, *uintptr) uintptr

	// --- Value protection ---
	jsValueProtect   func(uintptr, uintptr)
	jsValueUnprotect func(uintptr, uintptr)

	// --- Object ---
	jsObjectGetProperty               func(uintptr, uintptr, uintptr, *uintptr) uintptr
	jsObjectSetProperty               func(uintptr, uintptr, uintptr, uintptr, uint32, *uintptr)
	jsObjectCallAsFunction            func(uintptr, uintptr, uintptr, uint64, []uintptr, *uintptr) uintptr
	jsObjectMake                      func(uintptr, uintptr, uintptr) uintptr
	jsObjectMakeArray                 func(uintptr, uint64, []uintptr, *uintptr) uintptr
	jsObjectMakeFunctionWithCallback  func(uintptr, uintptr, uintptr) uintptr
	jsObjectDeleteProperty            func(uintptr, uintptr, uintptr, *uintptr) bool
	jsObjectGetPropertyAtIndex        func(uintptr, uintptr, uint32, *uintptr) uintptr
	jsObjectCopyPropertyNames         func(uintptr, uintptr) uintptr
	jsPropertyNameArrayGetCount       func(uintptr) uint64
	jsPropertyNameArrayGetNameAtIndex func(uintptr, uint64) uintptr
	jsPropertyNameArrayRelease        func(uintptr)
	jsObjectIsFunction                func(uintptr, uintptr) bool
	jsValueIsArray                    func(uintptr, uintptr) bool

	// --- TypedArray / ArrayBuffer (optional, nil if unsupported) ---
	jsObjectMakeTypedArray           func(uintptr, int32, uint64, *uintptr) uintptr
	jsObjectGetTypedArrayBytesPtr    func(uintptr, uintptr, *uintptr) uintptr
	jsObjectGetTypedArrayByteLength  func(uintptr, uintptr, *uintptr) uint64
	jsObjectGetTypedArrayByteOffset  func(uintptr, uintptr, *uintptr) uint64
	jsObjectGetArrayBufferBytesPtr   func(uintptr, uintptr, *uintptr) uintptr
	jsObjectGetArrayBufferByteLength func(uintptr, uintptr, *uintptr) uint64
	jsValueGetTypedArrayType         func(uintptr, uintptr, *uintptr) int32
	jsObjectGetTypedArrayBuffer      func(uintptr, uintptr, *uintptr) uintptr
	// JSObjectMakeArrayBufferWithBytesNoCopy(ctx, bytes, byteLength,
	// deallocator, deallocatorContext, exception): sharedbuf_jsc.go.
	jsObjectMakeArrayBufferWithBytesNoCopy func(uintptr, uintptr, uint64, uintptr, uintptr, *uintptr) uintptr

	// --- Private API (optional, nil if unsupported) ---
	jsGlobalContextSetUnhandledRejectionCallback func(uintptr, uintptr, *uintptr)
	jsContextGetGroup                            func(uintptr) uintptr
	jsContextGroupSetExecutionTimeLimit          func(uintptr, float64, uintptr, uintptr)

	// interruptID is the Runtime's key in interruptibleRuntimes once its
	// watchdog is set (interrupt_jsc.go), interruptGroup the context group
	// the watchdog belongs to, and interrupted is set by interruptJS.
	interruptID    uintptr
	interruptGroup uintptr
	interrupted    atomic.Bool

	callbacks          []uintptr           // prevent GC of purego callbacks
	jsonStringifyFn    uintptr             // cached JSON.stringify JSObjectRef
	jsonParseFn        uintptr             // cached JSON.parse JSObjectRef
	bytesJS            byteCrossing        // moves bytes between Go and JavaScript (bytes_jsc.go)
	runTaskFn          uintptr             // cached __eventLoop.runTask (eventloop_jsc.go)
	goFuncs            map[uintptr]GoFunc  // registered Go functions, by their JS function object
	goFuncCallback     uintptr             // the purego callback of every registered Go function
	nativeMethodSeq    int                 // counter for unique native method callback names
	nativeReg          *nativeTypeRegistry // per-type struct callback registry
	fsMgr              *fsManager          // async filesystem manager
	fswatchMgr         *fsWatchManager     // fs.watch() manager
	vmMgr              *vmManager          // vm module context manager
	procMgr            *processManager     // async subprocess manager
	sockMgr            *socketManager      // async socket manager
	tcpSrvMgr          *tcpServerManager   // TCP server manager
	udpMgr             *udpManager         // UDP/dgram manager
	webviewMgr         *webviewManager     // WebView manager
	workerMgr          *workerManager      // worker threads manager
	workerSelf         *workerSelf         // the worker this Runtime runs, or nil
	webLocks           *webLockManager     // Web Locks manager (locks.go)
	webLockClient      *webLockClient      // this Runtime in that manager
	bytePayloads       *bytePayloadStore   // binary event payloads, taken once by JS
	http2Mgr           *http2Manager       // HTTP/2 session manager
	nativePromiseCount atomic.Int32        // pending Go *promise.Promise[T] -> JS Promise bridges
	asyncCalls         atomic.Int64        // ids of the EvalAsync calls
	sqliteMgr          *sqliteManager      // bun:sqlite database manager
	streamMgr          *streamManager      // bidirectional stream bridge
	compressionMgr     *compressionManager // CompressionStream / DecompressionStream contexts
	fetchMgr           *fetchManager       // streaming fetch request manager
	wsClientMgr        *wsClientManager    // WHATWG WebSocket client connections
	bunSrv             *bunServerState     // Bun.serve() state
	customTickMgrs     []TickManager       // user-registered event loop managers
	nodeNetMgr         TickManager         // Node's net handles (net_node_unix.go), polled by HTTP handlers too
	cryptoNodeMgr      *cryptoNodeManager  // Node's crypto jobs on the file system pool (crypto_node.go)
	readHandles        *readHandleManager  // process.stdin and tty.ReadStream (stdio_read.go)
	env, procEnv       *envStore           // process.env's environment and the process's (env.go)
	timeOrigin         time.Time           // shared High Resolution Time origin
	webcryptoKeys      *webcryptoKeyCache  // parsed CryptoKey material, by material
	gcConfig           GCConfig            // GC configuration
	perms              *Permissions        // permission policy
	packageConfigs     *packageConfigCache // the package.json files the module loaders read (nodemodules.go)
	stdout             io.Writer           // console.log output
	stderr             io.Writer           // console.error output
	poolHandleFn       uintptr             // cached __poolHandleFast JSObjectRef (for RuntimePool)

	// winterSockMgr holds the WinterTC Sockets API's connections (sockets.go).
	winterSockMgr *winterSocketManager

	// sabMgr runs the Atomics waits on SharedArrayBuffers (sharedbuf_jsc.go).
	sabMgr *sharedMemoryManager

	// Protected value tracking: values are unprotected on Runtime.Close()
	// if not explicitly closed. No Go finalizers are used to avoid SIGTRAP
	// from concurrent GC touching JSC internals.
	unprotectMu    sync.Mutex
	unprotectQueue []uintptr       // legacy: drained at safe points
	protectedPtrs  map[uintptr]int // ref-counted protected ptrs, cleaned on Close()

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

// New creates a new JavaScriptCore runtime with a fresh global context.
// Each Runtime gets a dedicated OS thread for all JSC operations, ensuring
// thread identity across calls. Multiple Runtimes can coexist safely.
func New(opts ...Option) (*Runtime, error) {
	return newRuntime(opts)
}

// newInternal creates a Runtime without any restrictions.
// Used internally by worker_threads which requires a child Runtime.
func newInternal(opts ...Option) (*Runtime, error) {
	return newRuntime(opts)
}

// sharedHandle holds a single dlopen handle for the JSC library.
// Shared across all Runtimes to avoid redundant dlopen calls.
var (
	sharedHandleMu   sync.Mutex
	sharedHandle     uintptr
	sharedHandleErr  error
	sharedHandleDone bool
)

func getSharedHandle(cfg config) (uintptr, error) {
	sharedHandleMu.Lock()
	defer sharedHandleMu.Unlock()
	if sharedHandleDone {
		return sharedHandle, sharedHandleErr
	}
	path, err := detectLibrary(cfg)
	if err != nil {
		sharedHandleErr = err
		sharedHandleDone = true
		return 0, err
	}
	// Before anything can initialize JSC (see jscgc_jsc.go).
	setJSCOptionsEnvLocked()
	handle, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		unsetJSCOptionsEnvLocked()
		sharedHandleErr = fmt.Errorf("ramune: failed to load %s: %w", path, err)
		sharedHandleDone = true
		return 0, sharedHandleErr
	}
	jscLoadedLocked(handle)
	sharedHandle = handle
	sharedHandleDone = true
	return handle, nil
}

// puregoMu serializes purego.NewCallback calls which use global state.
var puregoMu sync.Mutex

func newRuntime(opts []Option) (*Runtime, error) {
	var cfg config
	for _, o := range opts {
		o(&cfg)
	}
	if err := cfg.resolveLocation(); err != nil {
		return nil, err
	}

	handle, err := getSharedHandle(cfg)
	if err != nil {
		return nil, err
	}

	rt := &Runtime{
		handle:       handle,
		bytePayloads: newBytePayloadStore(),
		callCh:       make(chan func(), 64),
		stopCh:       make(chan struct{}),
		doneCh:       make(chan struct{}),
		wakeCh:       make(chan struct{}, 1),
	}
	if cfg.gc != nil {
		rt.gcConfig = *cfg.gc
	} else {
		rt.gcConfig = DefaultGCConfig()
	}
	if cfg.permissions != nil {
		rt.perms = cfg.permissions
	} else {
		rt.perms = AllPermissions()
	}
	rt.customTickMgrs = cfg.tickManagers
	rt.workerSelf = cfg.worker
	rt.webLocks = cfg.webLocks
	rt.env, rt.procEnv = cfg.env, cfg.procEnv
	rt.stdout = cfg.stdout
	if rt.stdout == nil {
		rt.stdout = os.Stdout
	}
	rt.stderr = cfg.stderr
	if rt.stderr == nil {
		rt.stderr = os.Stderr
	}

	// Start the dedicated JSC goroutine. All JSC operations
	// (bind, create, eval, close) happen on this single pinned OS thread.
	initErr := make(chan error, 1)
	go rt.jscLoop(cfg, initErr)

	if err := <-initErr; err != nil {
		return nil, err
	}

	return rt, nil
}

// jscLoop is the dedicated goroutine for all JSC operations.
// It pins itself to a single OS thread and never unpins, ensuring
// every JSC call for this Runtime happens on the exact same thread.
func (r *Runtime) jscLoop(cfg config, initErr chan<- error) {
	defer close(r.doneCh)
	runtime.LockOSThread()
	// NOTE: do NOT call runtime.UnlockOSThread().
	// This goroutine stays pinned to this OS thread for its entire lifetime.

	r.jscGID.Store(goid())

	// The run loop must exist before the VM: on Linux the VM takes the
	// thread-default GLib main context when it is created.
	r.runLoop.start()
	defer r.runLoop.exit()

	// Bind JSC function pointers from the dlopen handle on this thread.
	if err := r.bindFunctions(); err != nil {
		initErr <- err
		return
	}
	r.bindTypedArrayFunctions()
	r.bindUnhandledRejectionCallback()
	r.bindInterruptFunctions()

	// Create JSC context. Platform-specific strategy:
	// - macOS: JSContextGroupCreate + JSGlobalContextCreateInGroup to bypass
	//   macOS's backwards-compat shared VM in JSGlobalContextCreate(NULL)
	//   (NSVersionOfLinkTimeLibrary returns -1 for dlopen'd libraries).
	// - Linux: JSGlobalContextCreate(NULL) because libjavascriptcoregtk
	//   crashes on JSContextGroupRelease + recreation.
	if runtime.GOOS == "darwin" {
		r.group = r.jsContextGroupCreate()
		restoreJSCOptionsEnv()
		if r.group == 0 {
			initErr <- fmt.Errorf("ramune: JSContextGroupCreate returned NULL")
			return
		}
		r.ctx = r.jsGlobalContextCreateInGroup(r.group, 0)
		if r.ctx == 0 {
			r.jsContextGroupRelease(r.group)
			initErr <- fmt.Errorf("ramune: JSGlobalContextCreateInGroup returned NULL")
			return
		}
	} else {
		r.ctx = r.jsGlobalContextCreate(0)
		restoreJSCOptionsEnv()
		if r.ctx == 0 {
			initErr <- fmt.Errorf("ramune: JSGlobalContextCreate returned NULL")
			return
		}
	}

	// releaseCtx cleans up context and group on init failure.
	releaseCtx := func() {
		r.jsGlobalContextRelease(r.ctx)
		r.jsContextGroupRelease(r.group)
	}

	if err := r.initByteCopy(); err != nil {
		releaseCtx()
		initErr <- fmt.Errorf("ramune: failed to set up byte conversion: %w", err)
		return
	}

	// A worker's JavaScript stops when the worker is terminated.
	if cfg.worker != nil {
		r.enableInterruptLocked()
	}

	// Install event loop (always — provides working setTimeout/setInterval).
	if err := r.installEventLoop(); err != nil {
		releaseCtx()
		initErr <- fmt.Errorf("ramune: failed to install event loop: %w", err)
		return
	}

	// WebAssembly's promise operations settle in tasks of the event loop.
	if err := r.installWebAssemblyTasks(); err != nil {
		releaseCtx()
		initErr <- fmt.Errorf("ramune: failed to install WebAssembly tasks: %w", err)
		return
	}

	// Install console (always — console.log should work in all modes).
	if err := r.installConsole(); err != nil {
		releaseCtx()
		initErr <- fmt.Errorf("ramune: failed to install console: %w", err)
		return
	}

	// The web platform layer (DOM events, messaging, URL) comes before the
	// Node.js, WinterTC and fetch polyfills that build on it.
	if cfg.webPlatform() {
		if err := r.installWebEvents(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install web events: %w", err)
			return
		}
		if err := r.installWebPerformance(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install performance: %w", err)
			return
		}
		if err := r.installWebURL(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install WHATWG URL: %w", err)
			return
		}
		if err := r.installLocation(cfg.locationHref); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install location: %w", err)
			return
		}
		if err := r.installURLPattern(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install WHATWG URLPattern: %w", err)
			return
		}
		if err := r.installWebEncoding(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install WHATWG encoding: %w", err)
			return
		}
	}

	// Install Node.js compatibility layer if requested.
	if cfg.nodeCompat {
		if err := r.installNodeCompat(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install Node.js compat: %w", err)
			return
		}
		if err := r.installAsyncSpawn(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install async spawn: %w", err)
			return
		}
		if err := r.installAsyncFS(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install async fs: %w", err)
			return
		}
		if err := r.installFSWatch(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install fs.watch: %w", err)
			return
		}
		if err := r.installVM(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install vm module: %w", err)
			return
		}
		if err := r.installAsyncNet(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install async net: %w", err)
			return
		}
		if err := r.installTCPServer(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install tcp server: %w", err)
			return
		}
		if err := r.installDgram(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install dgram: %w", err)
			return
		}
		if err := r.installWebLocks(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install Web Locks: %w", err)
			return
		}
		if err := r.installWorkerThreads(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install worker_threads: %w", err)
			return
		}
		if err := r.installHTTP2(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install http2: %w", err)
			return
		}
		if err := r.installSharedArrayBuffer(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install SharedArrayBuffer: %w", err)
			return
		}
		if err := r.installWebStreams(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install Web Streams: %w", err)
			return
		}
		if err := r.installStreamBridge(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install stream bridge: %w", err)
			return
		}
		if err := r.installSockets(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install WinterTC sockets: %w", err)
			return
		}
		if err := r.installWebCrypto(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install Web Crypto: %w", err)
			return
		}
		if err := r.installBunCompat(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install Bun compat: %w", err)
			return
		}
		if err := r.installCSRF(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install CSRF: %w", err)
			return
		}
		if err := r.installArchive(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install Archive: %w", err)
			return
		}
		if err := r.installCron(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install cron: %w", err)
			return
		}
		if err := r.installMarkdown(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install markdown: %w", err)
			return
		}
		if err := r.installWebView(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install WebView: %w", err)
			return
		}
		if err := r.installCDP(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install CDP: %w", err)
			return
		}
		if err := r.installSQLite(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install bun:sqlite: %w", err)
			return
		}
		// WinterTC gap APIs (CompressionStream, MessageChannel, etc.)
		if err := r.installWinterTC(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install WinterTC: %w", err)
			return
		}
	}

	// Without NodeCompat, WinterTC and fetch install the Web Streams they
	// build on, once, with the stream bridge fetch() reads bodies through.
	if !cfg.nodeCompat && (cfg.winterTC || cfg.withFetch) {
		if err := r.installWebStreams(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install Web Streams: %w", err)
			return
		}
		if err := r.installStreamBridge(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install stream bridge: %w", err)
			return
		}
	}
	if cfg.winterTC && !cfg.nodeCompat {
		if err := r.installWinterTC(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install WinterTC: %w", err)
			return
		}
		if err := r.installWebCrypto(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install Web Crypto: %w", err)
			return
		}
	}

	// Blob, File, FormData, Headers, Request and Response, on the Web
	// Streams above; then fetch() itself.
	if cfg.webPlatform() {
		if err := r.installWebFile(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install File API: %w", err)
			return
		}
		if err := r.installWebFetch(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install Fetch API: %w", err)
			return
		}
		if err := r.installFileReader(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install FileReader: %w", err)
			return
		}
		if err := r.installFetch(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install fetch: %w", err)
			return
		}
		if err := r.installWebSocketClient(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install WebSocket: %w", err)
			return
		}
	}

	if err := r.captureStartupGlobalsLocked(); err != nil {
		releaseCtx()
		initErr <- fmt.Errorf("ramune: failed to capture startup globals: %w", err)
		return
	}
	if cfg.nodeCompat {
		if err := r.installProcessStateSwitchLocked(); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to install process state switch: %w", err)
			return
		}
	}

	// Install user-provided modules.
	for _, m := range cfg.modules {
		if err := r.loadModuleLocked(m); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to load module %q: %w", m.Name, err)
			return
		}
	}

	// Execute preload JS (polyfills, etc.) before loading dependency bundles.
	if cfg.preloadJS != "" {
		if err := r.execLocked(cfg.preloadJS); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to execute preload JS: %w", err)
			return
		}
	}

	// If Dependencies were specified, bundle and evaluate them.
	if len(cfg.dependencies) > 0 {
		bundle, nodeModulesDir, err := ensureBundle(cfg.dependencies, cfg.nodeCompat)
		if err != nil {
			releaseCtx()
			initErr <- err
			return
		}
		if nodeModulesDir != "" {
			r.execLocked(fmt.Sprintf("globalThis.__nodeModulesDir = %q;", nodeModulesDir))
			r.execLocked(fmt.Sprintf("if (globalThis.process && globalThis.process.env) { globalThis.process.env.PATH = %q + ':' + (globalThis.process.env.PATH || ''); }", nodeModulesDir+"/.bin"))
		}
		if err := r.execLocked(bundle); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to load bundle: %w", err)
			return
		}
		if err := r.registerDependenciesLocked(cfg.dependencies); err != nil {
			releaseCtx()
			initErr <- fmt.Errorf("ramune: failed to register bundled packages: %w", err)
			return
		}
	}

	// Tell JSC that initialization left garbage behind, so that its next
	// collection comes sooner (a hint: see collectGarbageLocked).
	r.jsGarbageCollect(r.ctx)

	// Signal successful initialization.
	initErr <- nil

	// Main dispatch loop: run the operations sent to callCh, and let the run
	// loop's waker task in among them (runloop_jsc.go).
	r.runLoop.startWaker(r.callCh, r.stopCh, r.collectGarbageLocked)
	for {
		select {
		case fn := <-r.callCh:
			if r.runOperation(fn) {
				return
			}
			continue
		case <-r.stopCh:
			return
		default:
		}
		if fn, stopped, ok := r.runLoop.idleWait(r.callCh, r.stopCh); ok {
			if stopped {
				return
			}
			if fn != nil && r.runOperation(fn) {
				return
			}
			continue
		}
		select {
		case fn := <-r.callCh:
			if r.runOperation(fn) {
				return
			}
		case <-r.stopCh:
			return
		}
	}
}

// runOperation runs an operation sent to callCh, and reports whether it was
// Close's, after which the dedicated goroutine must end: an operation a
// sender sends later would use the released context.
func (r *Runtime) runOperation(fn func()) bool {
	fn()
	if r.released {
		return true
	}
	r.runLoop.afterWork()
	return false
}

// Close releases the JS global context and stops the dedicated JSC goroutine.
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
		// Send cleanup work to the dedicated JSC goroutine.
		done := make(chan struct{})
		r.callCh <- func() {
			r.runLoop.stop()
			// Disable Go GC during JSC cleanup to prevent concurrent GC
			// from corrupting JSC internals during bulk value unprotection.
			prevGC := debug.SetGCPercent(-1)

			// Release VM contexts on the JSC thread (JSC API requires same-thread access).
			if r.vmMgr != nil {
				r.vmMgr.closeAll(r)
			}
			r.drainUnprotectQueue()
			// Unprotect all tracked values that were not explicitly closed.
			r.unprotectMu.Lock()
			ptrs := r.protectedPtrs
			r.protectedPtrs = nil
			r.unprotectMu.Unlock()
			for ptr, count := range ptrs {
				for i := 0; i < count; i++ {
					r.jsValueUnprotect(r.ctx, ptr)
				}
			}
			// Unprotect cached JSC references not tracked in protectedPtrs.
			if r.jsonStringifyFn != 0 {
				r.jsValueUnprotect(r.ctx, r.jsonStringifyFn)
				r.jsonStringifyFn = 0
			}
			if r.jsonParseFn != 0 {
				r.jsValueUnprotect(r.ctx, r.jsonParseFn)
				r.jsonParseFn = 0
			}
			r.bytesJS.release(r)
			if r.runTaskFn != 0 {
				r.jsValueUnprotect(r.ctx, r.runTaskFn)
				r.runTaskFn = 0
			}
			if r.poolHandleFn != 0 {
				r.jsValueUnprotect(r.ctx, r.poolHandleFn)
				r.poolHandleFn = 0
			}
			if r.bunSrv != nil {
				r.bunSrv.releaseCachedRefs(r)
			}
			r.forgetInterruptLocked()
			r.jsGlobalContextRelease(r.ctx)
			if r.group != 0 {
				r.jsContextGroupRelease(r.group)
			}

			debug.SetGCPercent(prevGC)
			r.released = true
			close(done)
		}
		r.runLoop.wake()
		<-done
		// Signal the dedicated goroutine to exit and wait.
		close(r.stopCh)
		r.runLoop.wake()
		<-r.doneCh
	})
	return nil
}

// Eval evaluates JavaScript code and returns the result.
func (r *Runtime) Eval(code string) (*Value, error) {
	if r.closed.Load() {
		return nil, ErrAlreadyClosed
	}
	var val *Value
	var err error
	r.dispatch(func() {
		val, err = r.evalLocked(code)
	})
	return val, err
}

// overErr is the error of an operation that did not run, as the Runtime is
// closed.
func (r *Runtime) overErr() error { return ErrAlreadyClosed }

// EvalWithContext evaluates JavaScript code and returns the result,
// respecting the provided context for cancellation and deadlines.
// Since JSC cannot be interrupted mid-execution, the context is checked
// before evaluation begins. For timeout control over async operations,
// use EvalAsyncWithContext instead.
func (r *Runtime) EvalWithContext(ctx context.Context, code string) (*Value, error) {
	if r.closed.Load() {
		return nil, ErrAlreadyClosed
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	return r.Eval(code)
}

// evalScriptLocked evaluates JS and returns its result or its exception.
// Must be called on the dedicated JSC goroutine.
func (r *Runtime) evalScriptLocked(code, context string) (uintptr, error) {
	return r.evalScriptURLLocked(code, "", context)
}

// evalScriptURLLocked is evalScriptLocked for a script with a name, which
// stack traces show as the URL of its frames.
func (r *Runtime) evalScriptURLLocked(code, sourceURL, context string) (uintptr, error) {
	r.drainUnprotectQueue()
	jsStr := r.jsStringCreate(code)
	defer r.jsStringRelease(jsStr)
	var url uintptr
	if sourceURL != "" {
		url = r.jsStringCreate(sourceURL)
		defer r.jsStringRelease(url)
	}

	var exc uintptr
	result := r.jsEvaluateScript(r.ctx, jsStr, 0, url, 0, &exc)
	if result == 0 {
		if exc != 0 {
			msg, stack := r.getExceptionInfo(exc)
			return 0, &JSError{Context: context, Message: msg, Stack: stack}
		}
		return 0, &JSError{Context: context, Message: "JavaScript exception occurred"}
	}
	return result, nil
}

// evalNamedLocked evaluates code as a script named name, which stack traces
// show as its location, and returns its value.
func (r *Runtime) evalNamedLocked(code, name string) (*Value, error) {
	result, err := r.evalScriptURLLocked(code, name, "Eval")
	if err != nil {
		return nil, err
	}
	return r.newValue(result), nil
}

// execNamedLocked is execLocked for a script named name.
func (r *Runtime) execNamedLocked(code, name string) error {
	_, err := r.evalScriptURLLocked(code, name, "Exec")
	return err
}

// evalLocked evaluates JS code with the mutex already held.
func (r *Runtime) evalLocked(code string) (*Value, error) {
	result, err := r.evalScriptLocked(code, "Eval")
	if err != nil {
		return nil, err
	}
	return r.newValue(result), nil
}

// Exec executes JavaScript code, discarding the result.
func (r *Runtime) Exec(code string) error {
	if r.closed.Load() {
		return ErrAlreadyClosed
	}
	var err error
	r.dispatch(func() {
		err = r.execUserLocked(code)
	})
	return err
}

// execLocked evaluates code of the runtime's own with the mutex already held.
func (r *Runtime) execLocked(code string) error {
	_, err := r.evalScriptLocked(code, "Exec")
	return err
}

// execUserLocked is execLocked for code that an embedder or a program passes
// in. JavaScriptCore names neither kind of script: their frames have no URL
// (Ekuma's tell them apart, see internalScriptName).
func (r *Runtime) execUserLocked(code string) error {
	return r.execLocked(code)
}

// execInternalLocked is execLocked for the runtime's own code that Ekuma
// names name (namedscript.Internal or Dispatcher). Its frames have no URL,
// as those of the runtime's other scripts.
func (r *Runtime) execInternalLocked(code, _ string) error {
	return r.execLocked(code)
}

// GlobalObject returns the global object for this context.
func (r *Runtime) GlobalObject() *Value {
	if r.closed.Load() {
		return nil
	}
	var v *Value
	r.dispatch(func() {
		ptr := r.jsContextGetGlobalObject(r.ctx)
		v = r.newValue(ptr)
	})
	return v
}

// NewObject creates a new JavaScript object with the given properties.
func (r *Runtime) NewObject(props map[string]any) (*Value, error) {
	if r.closed.Load() {
		return nil, ErrAlreadyClosed
	}
	var val *Value
	var err error
	r.dispatch(func() {
		roots := jsTempRoots{r: r}
		defer roots.release()
		obj := roots.keep(r.jsObjectMake(r.ctx, 0, 0))
		if obj == 0 {
			err = &JSError{Context: "NewObject", Message: "JSObjectMake returned NULL"}
			return
		}
		for key, v := range props {
			jsVal, e := r.goToJS(v)
			if e != nil {
				err = fmt.Errorf("ramune: NewObject property %q: %w", key, e)
				return
			}
			jsKey := r.jsStringCreate(key)
			r.jsObjectSetProperty(r.ctx, obj, jsKey, jsVal, 0, nil)
			r.jsStringRelease(jsKey)
		}
		val = r.newValue(obj)
	})
	return val, err
}

// NewArray creates a new JavaScript array with the given items.
func (r *Runtime) NewArray(items ...any) (*Value, error) {
	if r.closed.Load() {
		return nil, ErrAlreadyClosed
	}
	var val *Value
	var err error
	r.dispatch(func() {
		roots := jsTempRoots{r: r}
		defer roots.release()
		jsArgs := make([]uintptr, len(items))
		for i, item := range items {
			jsVal, e := roots.conv(item)
			if e != nil {
				err = fmt.Errorf("ramune: NewArray item %d: %w", i, e)
				return
			}
			jsArgs[i] = jsVal
		}
		var exc uintptr
		arr := r.jsObjectMakeArray(r.ctx, uint64(len(jsArgs)), jsArgs, &exc)
		if exc != 0 {
			msg := r.jsValueToGoString(exc)
			err = &JSError{Context: "NewArray", Message: msg}
			return
		}
		val = r.newValue(arr)
	})
	return val, err
}

// goid returns the current goroutine ID.
// dispatch sends fn to the dedicated JSC goroutine and blocks until it completes.
// If called from within the JSC goroutine (e.g., inside a GoFunc callback),
// the function is executed directly to avoid deadlock.
func (r *Runtime) dispatch(fn func()) {
	// Re-entrance detection: if we're already on the JSC goroutine
	// (inside a callback or during init), execute directly.
	if r.jscGID.Load() == goid() {
		fn()
		return
	}
	done := make(chan struct{})
	select {
	case r.callCh <- func() {
		fn()
		close(done)
	}:
		r.runLoop.wake()
	case <-r.doneCh:
		// JSC goroutine already exited (runtime closed).
		return
	}
	select {
	case <-done:
	case <-r.doneCh:
		// The JSC goroutine exited, after Close, before or after running
		// fn: callCh is buffered, so an operation sent last may never run.
	}
}

// drainUnprotectQueue unprotects all values queued by GC finalizers.
// Must be called on the dedicated JSC goroutine.
func (r *Runtime) drainUnprotectQueue() {
	r.unprotectMu.Lock()
	queue := r.unprotectQueue
	r.unprotectQueue = nil
	r.unprotectMu.Unlock()

	for _, ptr := range queue {
		r.jsValueUnprotect(r.ctx, ptr)
	}
}

// getExceptionInfo extracts message and stack trace from a JS exception value.
// Must be called on the dedicated JSC goroutine.
func (r *Runtime) getExceptionInfo(exc uintptr) (msg, stack string) {
	// exc is fresh, and converting it runs JS (toString, the stack
	// getter) that can collect it, so keep it alive (see jsTempRoots).
	r.jsValueProtect(r.ctx, exc)
	defer r.jsValueUnprotect(r.ctx, exc)
	msg = r.jsValueToGoString(exc)

	// Try to read .stack property if the exception is an object.
	if !r.jsValueIsObject(r.ctx, exc) {
		return msg, ""
	}
	obj := r.jsValueToObject(r.ctx, exc, nil)
	if obj == 0 {
		return msg, ""
	}
	stackName := r.jsStringCreate("stack")
	defer r.jsStringRelease(stackName)
	stackVal := r.jsObjectGetProperty(r.ctx, obj, stackName, nil)
	if stackVal == 0 || r.jsValueIsUndefined(r.ctx, stackVal) {
		return msg, ""
	}
	return msg, r.jsValueToGoString(stackVal)
}

// NewUint8Array creates a JavaScript Uint8Array containing a copy of the given bytes.
func (r *Runtime) NewUint8Array(data []byte) (*Value, error) {
	if r.closed.Load() {
		return nil, ErrAlreadyClosed
	}
	if r.jsObjectMakeTypedArray == nil {
		return nil, fmt.Errorf("ramune: TypedArray API not available")
	}
	var val *Value
	var err error
	r.dispatch(func() {
		obj, mkErr := r.makeUint8Array(data)
		if mkErr != nil {
			err = &JSError{Context: "NewUint8Array", Message: mkErr.Error()}
			return
		}
		val = r.newValue(obj)
	})
	return val, err
}

// JSTypedArrayType constants matching JavaScriptCore's JSTypedArrayType enum.
const (
	jsTypedArrayTypeUint8Array  int32 = 3
	jsTypedArrayTypeArrayBuffer int32 = 9
	jsTypedArrayTypeNone        int32 = 10
)

// jscFunc is the address of JavaScriptCore's function name. It panics
// where the library lacks the function, as purego.RegisterLibFunc does.
func (r *Runtime) jscFunc(name string) uintptr {
	sym, err := purego.Dlsym(r.handle, name)
	if err != nil {
		panic(err)
	}
	return sym
}

// cBool is the C bool a function returns in the low byte of its result.
func cBool(result uintptr) bool { return byte(result) != 0 }

// cBoolArg is b as a C bool argument.
func cBoolArg(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

// bindFunctions binds JavaScriptCore's C API. The functions without
// floating-point arguments or results are called through purego.SyscallN:
// purego.RegisterLibFunc converts each call's arguments and results by
// reflection, which makes a call about three times as long (165 ns against
// 53 ns for JSValueGetType), and a call between JavaScript and Go makes
// several such calls for each value it passes. SyscallN keeps the objects
// its uintptr arguments point to on the heap and alive during the call
// (go:uintptrescapes), so each pointer is converted in the argument list of
// the SyscallN call itself.
func (r *Runtime) bindFunctions() (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("ramune: failed to bind C function: %v", v)
		}
	}()

	// Context — use JSContextGroupCreate + JSGlobalContextCreateInGroup
	// to bypass macOS's backwards-compat shared VM in JSGlobalContextCreate.
	// When loaded via dlopen (not linked at build time), NSVersionOfLinkTimeLibrary
	// returns -1, causing JSGlobalContextCreate to force all contexts into one shared VM.
	contextGroupCreate := r.jscFunc("JSContextGroupCreate")
	r.jsContextGroupCreate = func() uintptr {
		group, _, _ := purego.SyscallN(contextGroupCreate)
		return group
	}
	contextGroupRelease := r.jscFunc("JSContextGroupRelease")
	r.jsContextGroupRelease = func(group uintptr) { purego.SyscallN(contextGroupRelease, group) }
	globalContextCreate := r.jscFunc("JSGlobalContextCreate")
	r.jsGlobalContextCreate = func(class uintptr) uintptr {
		ctx, _, _ := purego.SyscallN(globalContextCreate, class)
		return ctx
	}
	globalContextCreateInGroup := r.jscFunc("JSGlobalContextCreateInGroup")
	r.jsGlobalContextCreateInGroup = func(group, class uintptr) uintptr {
		ctx, _, _ := purego.SyscallN(globalContextCreateInGroup, group, class)
		return ctx
	}
	globalContextRelease := r.jscFunc("JSGlobalContextRelease")
	r.jsGlobalContextRelease = func(ctx uintptr) { purego.SyscallN(globalContextRelease, ctx) }
	contextGetGlobalObject := r.jscFunc("JSContextGetGlobalObject")
	r.jsContextGetGlobalObject = func(ctx uintptr) uintptr {
		global, _, _ := purego.SyscallN(contextGetGlobalObject, ctx)
		return global
	}

	// Evaluation
	evaluateScript := r.jscFunc("JSEvaluateScript")
	r.jsEvaluateScript = func(ctx, script, thisObject, sourceURL uintptr, startingLineNumber int32, exception *uintptr) uintptr {
		result, _, _ := purego.SyscallN(evaluateScript, ctx, script, thisObject, sourceURL, uintptr(startingLineNumber), uintptr(unsafe.Pointer(exception)))
		return result
	}

	// GC
	garbageCollect := r.jscFunc("JSGarbageCollect")
	r.jsGarbageCollect = func(ctx uintptr) { purego.SyscallN(garbageCollect, ctx) }
	if collectSync, err := purego.Dlsym(r.handle, "JSSynchronousGarbageCollectForDebugging"); err == nil {
		r.jsCollectGarbageSync = func(ctx uintptr) { purego.SyscallN(collectSync, ctx) }
	}

	// String
	stringCreateWithUTF8CString := r.jscFunc("JSStringCreateWithUTF8CString")
	r.jsStringCreateWithUTF8CString = func(s string) uintptr {
		cs := make([]byte, len(s)+1)
		copy(cs, s)
		str, _, _ := purego.SyscallN(stringCreateWithUTF8CString, uintptr(unsafe.Pointer(&cs[0])))
		return str
	}
	stringCreateWithCharacters := r.jscFunc("JSStringCreateWithCharacters")
	r.jsStringCreateWithCharacters = func(chars *uint16, numChars uint64) uintptr {
		str, _, _ := purego.SyscallN(stringCreateWithCharacters, uintptr(unsafe.Pointer(chars)), uintptr(numChars))
		return str
	}
	stringRelease := r.jscFunc("JSStringRelease")
	r.jsStringRelease = func(str uintptr) { purego.SyscallN(stringRelease, str) }
	stringGetMaximumUTF8CStringSize := r.jscFunc("JSStringGetMaximumUTF8CStringSize")
	r.jsStringGetMaximumUTF8CStringSize = func(str uintptr) uint64 {
		size, _, _ := purego.SyscallN(stringGetMaximumUTF8CStringSize, str)
		return uint64(size)
	}
	stringGetUTF8CString := r.jscFunc("JSStringGetUTF8CString")
	r.jsStringGetUTF8CString = func(str uintptr, buffer []byte, bufferSize uint64) uint64 {
		written, _, _ := purego.SyscallN(stringGetUTF8CString, str, uintptr(unsafe.Pointer(unsafe.SliceData(buffer))), uintptr(bufferSize))
		return uint64(written)
	}
	stringGetLength := r.jscFunc("JSStringGetLength")
	r.jsStringGetLength = func(str uintptr) uint64 {
		length, _, _ := purego.SyscallN(stringGetLength, str)
		return uint64(length)
	}
	stringGetCharactersPtr := r.jscFunc("JSStringGetCharactersPtr")
	r.jsStringGetCharactersPtr = func(str uintptr) uintptr {
		chars, _, _ := purego.SyscallN(stringGetCharactersPtr, str)
		return chars
	}

	// Value type checking
	valueGetType := r.jscFunc("JSValueGetType")
	r.jsValueGetType = func(ctx, value uintptr) int32 {
		typ, _, _ := purego.SyscallN(valueGetType, ctx, value)
		return int32(typ)
	}
	valuePredicate := func(name string) func(ctx, value uintptr) bool {
		fn := r.jscFunc(name)
		return func(ctx, value uintptr) bool {
			result, _, _ := purego.SyscallN(fn, ctx, value)
			return cBool(result)
		}
	}
	r.jsValueIsUndefined = valuePredicate("JSValueIsUndefined")
	r.jsValueIsNull = valuePredicate("JSValueIsNull")
	r.jsValueIsBoolean = valuePredicate("JSValueIsBoolean")
	r.jsValueIsNumber = valuePredicate("JSValueIsNumber")
	r.jsValueIsString = valuePredicate("JSValueIsString")
	r.jsValueIsObject = valuePredicate("JSValueIsObject")

	// Value creation
	valueMakeUndefined := r.jscFunc("JSValueMakeUndefined")
	r.jsValueMakeUndefined = func(ctx uintptr) uintptr {
		value, _, _ := purego.SyscallN(valueMakeUndefined, ctx)
		return value
	}
	valueMakeNull := r.jscFunc("JSValueMakeNull")
	r.jsValueMakeNull = func(ctx uintptr) uintptr {
		value, _, _ := purego.SyscallN(valueMakeNull, ctx)
		return value
	}
	valueMakeBoolean := r.jscFunc("JSValueMakeBoolean")
	r.jsValueMakeBoolean = func(ctx uintptr, b bool) uintptr {
		value, _, _ := purego.SyscallN(valueMakeBoolean, ctx, cBoolArg(b))
		return value
	}
	// A double argument: SyscallN passes integer registers only.
	purego.RegisterLibFunc(&r.jsValueMakeNumber, r.handle, "JSValueMakeNumber")
	valueMakeString := r.jscFunc("JSValueMakeString")
	r.jsValueMakeString = func(ctx, str uintptr) uintptr {
		value, _, _ := purego.SyscallN(valueMakeString, ctx, str)
		return value
	}

	// Value conversion
	valueToBoolean := r.jscFunc("JSValueToBoolean")
	r.jsValueToBoolean = func(ctx, value uintptr) bool {
		result, _, _ := purego.SyscallN(valueToBoolean, ctx, value)
		return cBool(result)
	}
	// A double result.
	purego.RegisterLibFunc(&r.jsValueToNumber, r.handle, "JSValueToNumber")
	valueToStringCopy := r.jscFunc("JSValueToStringCopy")
	r.jsValueToStringCopy = func(ctx, value uintptr, exception *uintptr) uintptr {
		str, _, _ := purego.SyscallN(valueToStringCopy, ctx, value, uintptr(unsafe.Pointer(exception)))
		return str
	}
	valueToObject := r.jscFunc("JSValueToObject")
	r.jsValueToObject = func(ctx, value uintptr, exception *uintptr) uintptr {
		object, _, _ := purego.SyscallN(valueToObject, ctx, value, uintptr(unsafe.Pointer(exception)))
		return object
	}

	// Value protection
	valueProtect := r.jscFunc("JSValueProtect")
	r.jsValueProtect = func(ctx, value uintptr) { purego.SyscallN(valueProtect, ctx, value) }
	valueUnprotect := r.jscFunc("JSValueUnprotect")
	r.jsValueUnprotect = func(ctx, value uintptr) { purego.SyscallN(valueUnprotect, ctx, value) }

	// Object
	objectMake := r.jscFunc("JSObjectMake")
	r.jsObjectMake = func(ctx, class, data uintptr) uintptr {
		object, _, _ := purego.SyscallN(objectMake, ctx, class, data)
		return object
	}
	objectMakeArray := r.jscFunc("JSObjectMakeArray")
	r.jsObjectMakeArray = func(ctx uintptr, argumentCount uint64, arguments []uintptr, exception *uintptr) uintptr {
		array, _, _ := purego.SyscallN(objectMakeArray, ctx, uintptr(argumentCount), uintptr(unsafe.Pointer(unsafe.SliceData(arguments))), uintptr(unsafe.Pointer(exception)))
		return array
	}
	objectGetProperty := r.jscFunc("JSObjectGetProperty")
	r.jsObjectGetProperty = func(ctx, object, propertyName uintptr, exception *uintptr) uintptr {
		value, _, _ := purego.SyscallN(objectGetProperty, ctx, object, propertyName, uintptr(unsafe.Pointer(exception)))
		return value
	}
	objectSetProperty := r.jscFunc("JSObjectSetProperty")
	r.jsObjectSetProperty = func(ctx, object, propertyName, value uintptr, attributes uint32, exception *uintptr) {
		purego.SyscallN(objectSetProperty, ctx, object, propertyName, value, uintptr(attributes), uintptr(unsafe.Pointer(exception)))
	}
	objectCallAsFunction := r.jscFunc("JSObjectCallAsFunction")
	r.jsObjectCallAsFunction = func(ctx, object, thisObject uintptr, argumentCount uint64, arguments []uintptr, exception *uintptr) uintptr {
		result, _, _ := purego.SyscallN(objectCallAsFunction, ctx, object, thisObject, uintptr(argumentCount), uintptr(unsafe.Pointer(unsafe.SliceData(arguments))), uintptr(unsafe.Pointer(exception)))
		return result
	}
	objectMakeFunctionWithCallback := r.jscFunc("JSObjectMakeFunctionWithCallback")
	r.jsObjectMakeFunctionWithCallback = func(ctx, name, callAsFunction uintptr) uintptr {
		function, _, _ := purego.SyscallN(objectMakeFunctionWithCallback, ctx, name, callAsFunction)
		return function
	}
	objectDeleteProperty := r.jscFunc("JSObjectDeleteProperty")
	r.jsObjectDeleteProperty = func(ctx, object, propertyName uintptr, exception *uintptr) bool {
		result, _, _ := purego.SyscallN(objectDeleteProperty, ctx, object, propertyName, uintptr(unsafe.Pointer(exception)))
		return cBool(result)
	}
	objectGetPropertyAtIndex := r.jscFunc("JSObjectGetPropertyAtIndex")
	r.jsObjectGetPropertyAtIndex = func(ctx, object uintptr, propertyIndex uint32, exception *uintptr) uintptr {
		value, _, _ := purego.SyscallN(objectGetPropertyAtIndex, ctx, object, uintptr(propertyIndex), uintptr(unsafe.Pointer(exception)))
		return value
	}
	objectCopyPropertyNames := r.jscFunc("JSObjectCopyPropertyNames")
	r.jsObjectCopyPropertyNames = func(ctx, object uintptr) uintptr {
		names, _, _ := purego.SyscallN(objectCopyPropertyNames, ctx, object)
		return names
	}
	propertyNameArrayGetCount := r.jscFunc("JSPropertyNameArrayGetCount")
	r.jsPropertyNameArrayGetCount = func(array uintptr) uint64 {
		count, _, _ := purego.SyscallN(propertyNameArrayGetCount, array)
		return uint64(count)
	}
	propertyNameArrayGetNameAtIndex := r.jscFunc("JSPropertyNameArrayGetNameAtIndex")
	r.jsPropertyNameArrayGetNameAtIndex = func(array uintptr, index uint64) uintptr {
		name, _, _ := purego.SyscallN(propertyNameArrayGetNameAtIndex, array, uintptr(index))
		return name
	}
	propertyNameArrayRelease := r.jscFunc("JSPropertyNameArrayRelease")
	r.jsPropertyNameArrayRelease = func(array uintptr) { purego.SyscallN(propertyNameArrayRelease, array) }
	r.jsObjectIsFunction = valuePredicate("JSObjectIsFunction")
	r.jsValueIsArray = valuePredicate("JSValueIsArray")

	return nil
}

// bindTypedArrayFunctions binds TypedArray/ArrayBuffer functions.
// These are optional — if unavailable, the function pointers remain nil.
func (r *Runtime) bindTypedArrayFunctions() {
	defer func() {
		if v := recover(); v != nil {
			r.jsObjectMakeTypedArray = nil
			r.jsObjectGetTypedArrayBytesPtr = nil
			r.jsObjectGetTypedArrayByteLength = nil
			r.jsObjectGetTypedArrayByteOffset = nil
			r.jsObjectGetArrayBufferBytesPtr = nil
			r.jsObjectGetArrayBufferByteLength = nil
			r.jsValueGetTypedArrayType = nil
			r.jsObjectGetTypedArrayBuffer = nil
			r.jsObjectMakeArrayBufferWithBytesNoCopy = nil
		}
	}()

	// Every argument and result is an integer or a pointer (bindFunctions).
	objectMakeTypedArray := r.jscFunc("JSObjectMakeTypedArray")
	objectGetTypedArrayBytesPtr := r.jscFunc("JSObjectGetTypedArrayBytesPtr")
	objectGetTypedArrayByteLength := r.jscFunc("JSObjectGetTypedArrayByteLength")
	objectGetTypedArrayByteOffset := r.jscFunc("JSObjectGetTypedArrayByteOffset")
	objectGetArrayBufferBytesPtr := r.jscFunc("JSObjectGetArrayBufferBytesPtr")
	objectGetArrayBufferByteLength := r.jscFunc("JSObjectGetArrayBufferByteLength")
	valueGetTypedArrayType := r.jscFunc("JSValueGetTypedArrayType")
	objectGetTypedArrayBuffer := r.jscFunc("JSObjectGetTypedArrayBuffer")
	objectMakeArrayBufferWithBytesNoCopy := r.jscFunc("JSObjectMakeArrayBufferWithBytesNoCopy")
	r.jsObjectMakeTypedArray = func(ctx uintptr, arrayType int32, length uint64, exception *uintptr) uintptr {
		array, _, _ := purego.SyscallN(objectMakeTypedArray, ctx, uintptr(arrayType), uintptr(length), uintptr(unsafe.Pointer(exception)))
		return array
	}
	objectQuery := func(fn uintptr) func(ctx, object uintptr, exception *uintptr) uintptr {
		return func(ctx, object uintptr, exception *uintptr) uintptr {
			result, _, _ := purego.SyscallN(fn, ctx, object, uintptr(unsafe.Pointer(exception)))
			return result
		}
	}
	objectSize := func(fn uintptr) func(ctx, object uintptr, exception *uintptr) uint64 {
		return func(ctx, object uintptr, exception *uintptr) uint64 {
			size, _, _ := purego.SyscallN(fn, ctx, object, uintptr(unsafe.Pointer(exception)))
			return uint64(size)
		}
	}
	r.jsObjectGetTypedArrayBytesPtr = objectQuery(objectGetTypedArrayBytesPtr)
	r.jsObjectGetTypedArrayByteLength = objectSize(objectGetTypedArrayByteLength)
	r.jsObjectGetTypedArrayByteOffset = objectSize(objectGetTypedArrayByteOffset)
	r.jsObjectGetArrayBufferBytesPtr = objectQuery(objectGetArrayBufferBytesPtr)
	r.jsObjectGetArrayBufferByteLength = objectSize(objectGetArrayBufferByteLength)
	r.jsValueGetTypedArrayType = func(ctx, value uintptr, exception *uintptr) int32 {
		typ, _, _ := purego.SyscallN(valueGetTypedArrayType, ctx, value, uintptr(unsafe.Pointer(exception)))
		return int32(typ)
	}
	r.jsObjectGetTypedArrayBuffer = objectQuery(objectGetTypedArrayBuffer)
	r.jsObjectMakeArrayBufferWithBytesNoCopy = func(ctx, bytes uintptr, byteLength uint64, bytesDeallocator, deallocatorContext uintptr, exception *uintptr) uintptr {
		buffer, _, _ := purego.SyscallN(objectMakeArrayBufferWithBytesNoCopy, ctx, bytes, uintptr(byteLength), bytesDeallocator, deallocatorContext, uintptr(unsafe.Pointer(exception)))
		return buffer
	}
}

// bindUnhandledRejectionCallback binds JSGlobalContextSetUnhandledRejectionCallback,
// which is JavaScriptCore private API; it stays nil where the library lacks it.
func (r *Runtime) bindUnhandledRejectionCallback() {
	defer func() {
		if v := recover(); v != nil {
			r.jsGlobalContextSetUnhandledRejectionCallback = nil
		}
	}()
	purego.RegisterLibFunc(&r.jsGlobalContextSetUnhandledRejectionCallback, r.handle, "JSGlobalContextSetUnhandledRejectionCallback")
}

// reportUnhandledRejections has JavaScriptCore pass each promise that is
// rejected without a handler to __webEvents.unhandledRejection once the
// microtask queue is empty. Where the library lacks the callback API, such
// rejections stay unreported. Must be called with rt.mu held, after the web
// events are installed.
func (r *Runtime) reportUnhandledRejections() error {
	if r.jsGlobalContextSetUnhandledRejectionCallback == nil {
		return nil
	}
	fn, err := r.evalScriptLocked("__webEvents.unhandledRejection", "unhandled rejections")
	if err != nil {
		return err
	}
	var exc uintptr
	r.jsGlobalContextSetUnhandledRejectionCallback(r.ctx, r.jsValueToObject(r.ctx, fn, nil), &exc)
	if exc != 0 {
		msg, _ := r.getExceptionInfo(exc)
		return fmt.Errorf("JSGlobalContextSetUnhandledRejectionCallback: %s", msg)
	}
	return nil
}

// drainUnprotectQueue is kept for legacy compatibility but should
// be empty since finalizers are no longer used on Value objects.
