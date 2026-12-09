package ramune

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"sync/atomic"

	"github.com/i2y/ramune/internal/importcall"
)

// worker_threads. Each Worker runs in a Runtime of its own, on a goroutine of
// its own. A Worker and its parentPort are the two ends of a channel of the
// message hub (messagehub.go): the parent's end belongs to the Worker
// object, and the worker's end is its parentPort. The first message on the
// channel carries workerData and the environment data. The worker posts its
// control messages on the parent's end, in order with its messages: online
// and exit from its goroutine, error from its script for an uncaught
// exception, and fail for a script that could not be loaded.

// workerThreadIDs numbers the threads of the process, as Node.js does; the
// main thread is 0.
var workerThreadIDs atomic.Int64

// workerManager keeps a Runtime's workers, from their creation until the
// Runtime has handled their exit.
type workerManager struct {
	parent  *Runtime
	ports   *messagePortManager
	mu      sync.Mutex
	workers map[int64]*workerSelf
}

// workerSelf is a worker: what its parent and its own Runtime know of it.
type workerSelf struct {
	threadID int64
	// endpoint is the worker's end of its channel (its parentPort), and
	// parentEnd the parent's.
	endpoint  uint64
	parentEnd uint64
	name      string
	// refed reports whether the worker keeps its parent's event loop alive
	// (Worker's ref() and unref()).
	refed atomic.Bool
	// halted is set once the worker stops: process.exit(), an uncaught
	// exception or terminate(). Its event loop runs no task after.
	halted atomic.Bool
	// stop cancels the worker's event loop.
	stop     context.CancelFunc
	mu       sync.Mutex
	rt       *Runtime
	exitCode int
	exitSet  bool
}

// decideExitCode makes code the worker's exit code, unless an earlier stop
// decided it.
func (s *workerSelf) decideExitCode(code int) {
	s.mu.Lock()
	if !s.exitSet {
		s.exitSet = true
		s.exitCode = code
	}
	s.mu.Unlock()
}

// exit stops the worker with the exit code code, unless an earlier stop
// decided the code. A worker stopped before its Runtime existed exits with
// 0, as a Node.js worker stopped before its environment existed does
// (Worker::Exit in node_worker.cc).
func (s *workerSelf) exit(code int) {
	s.mu.Lock()
	rt := s.rt
	s.mu.Unlock()
	if rt == nil {
		code = 0
	}
	s.decideExitCode(code)
	s.halted.Store(true)
	s.stop()
	if rt != nil {
		rt.interruptJS()
	}
}

// setRuntime records the worker's Runtime, which exit interrupts.
func (s *workerSelf) setRuntime(rt *Runtime) {
	s.mu.Lock()
	s.rt = rt
	s.mu.Unlock()
	if s.halted.Load() {
		rt.interruptJS()
	}
}

// asWorker makes a Runtime the Runtime of a worker.
func asWorker(self *workerSelf) Option {
	return func(c *config) { c.worker = self }
}

// withWorkerEnv gives a worker's Runtime its process.env, env, and its
// process's environment, procEnv (env.go).
func withWorkerEnv(env, procEnv *envStore) Option {
	return func(c *config) { c.env, c.procEnv = env, procEnv }
}

func (wm *workerManager) ProcessEvents(*Runtime) {}

// HasActive reports whether a worker keeps the event loop alive: it runs, or
// its exit is still to be handled, and it is ref'ed.
func (wm *workerManager) HasActive() bool {
	wm.mu.Lock()
	defer wm.mu.Unlock()
	for _, w := range wm.workers {
		if w.refed.Load() {
			return true
		}
	}
	return false
}

// Close stops every worker of the Runtime.
func (wm *workerManager) Close() {
	wm.mu.Lock()
	workers := wm.workers
	wm.workers = map[int64]*workerSelf{}
	wm.mu.Unlock()
	for _, w := range workers {
		w.exit(1)
	}
}

func (wm *workerManager) lookup(id int64) *workerSelf {
	wm.mu.Lock()
	defer wm.mu.Unlock()
	return wm.workers[id]
}

// workerOptions is what the worker_threads module passes to create.
type workerOptions struct {
	// Filename is the absolute path of the worker's script; with Eval, Code
	// is the script itself.
	Filename string `json:"filename"`
	Code     string `json:"code"`
	Eval     bool   `json:"eval"`
	Name     string `json:"name"`
	// The worker's process.env, from the Worker's env option: its parent's
	// own with ShareEnv, the variables of Env with OwnEnv, or else a copy
	// of its parent's.
	ShareEnv bool        `json:"shareEnv"`
	OwnEnv   bool        `json:"ownEnv"`
	Env      [][2]string `json:"env"`
}

// installWorkerThreads installs the message hub's natives and the
// worker_threads module, and in a worker's Runtime, the worker's own.
func (r *Runtime) installWorkerThreads() error {
	ports := newMessagePortManager(r)
	r.customTickMgrs = append(r.customTickMgrs, ports)
	wm := &workerManager{parent: r, ports: ports, workers: map[int64]*workerSelf{}}
	r.workerMgr = wm
	r.customTickMgrs = append(r.customTickMgrs, wm)
	hub := ports.hub

	natives := map[string]GoFunc{
		// hub_pair() makes two entangled endpoints: [id1, id2].
		"hub_pair": func(args []any) (any, error) {
			a, b := hub.pair(ports)
			return []any{float64(a), float64(b)}, nil
		},
		// hub_post(id, kind, data, ports, parcel, ...buffers) posts a
		// message on the endpoint id; hub_postTo puts it in the queue of id
		// itself. parcel holds the memories of the message's
		// SharedArrayBuffers (sharedbuf.go), or is 0.
		"hub_post": func(args []any) (any, error) {
			hub.post(hubIDArg(args, 0), hubMessageArgs(args))
			return nil, nil
		},
		"hub_postTo": func(args []any) (any, error) {
			hub.postTo(hubIDArg(args, 0), hubMessageArgs(args))
			return nil, nil
		},
		"hub_release": func(args []any) (any, error) {
			hub.release(hubIDArg(args, 0), ports)
			return nil, nil
		},
		"hub_adopt": func(args []any) (any, error) {
			return hub.adopt(hubIDArg(args, 0), ports), nil
		},
		"hub_close": func(args []any) (any, error) {
			hub.close(hubIDArg(args, 0))
			return nil, nil
		},
		"hub_ref": func(args []any) (any, error) {
			hub.setRef(hubIDArg(args, 0), ports, goFuncBoolArg(args, 1))
			return nil, nil
		},
		// hub_receive(id) delivers the endpoint's next message now, and
		// reports whether there was one.
		"hub_receive": func(args []any) (any, error) {
			id := hubIDArg(args, 0)
			m := hub.take(id, ports)
			if m == nil {
				return false, nil
			}
			return true, ports.deliverMessage(id, m)
		},
		// hub_onDeliver(fn) registers the function that receives every
		// message (messagePortManager.deliver).
		"hub_onDeliver": func(args []any) (any, error) {
			fn, _ := goFuncArg(args, 0).(*JSFunc)
			if old := ports.deliver; old != nil {
				_ = old.Close()
			}
			ports.deliver = fn
			return nil, nil
		},
		// worker_create(options, kind, data, ports, parcel, ...buffers)
		// starts a worker whose first message is the rest of the arguments,
		// and returns [threadId, the parent's endpoint].
		"worker_create": func(args []any) (any, error) {
			var opts workerOptions
			s, _ := goFuncArg(args, 0).(string)
			if err := json.Unmarshal([]byte(s), &opts); err != nil {
				return nil, err
			}
			return wm.create(opts, hubMessageArgs(args)), nil
		},
		// worker_terminate(threadId) stops a worker; its exit message
		// follows.
		"worker_terminate": func(args []any) (any, error) {
			if w := wm.lookup(int64(goFuncIntArg(args, 0))); w != nil {
				w.exit(1)
			}
			return nil, nil
		},
		// worker_ref(threadId, refed) is Worker's ref() and unref().
		"worker_ref": func(args []any) (any, error) {
			if w := wm.lookup(int64(goFuncIntArg(args, 0))); w != nil {
				w.refed.Store(goFuncBoolArg(args, 1))
			}
			return nil, nil
		},
		// worker_done(threadId) forgets a worker whose exit was handled.
		"worker_done": func(args []any) (any, error) {
			id := int64(goFuncIntArg(args, 0))
			wm.mu.Lock()
			delete(wm.workers, id)
			wm.mu.Unlock()
			return nil, nil
		},
	}
	if self := r.workerSelf; self != nil {
		// worker_self() is [threadId, endpoint, name, parentEnd] in a worker.
		natives["worker_self"] = func(args []any) (any, error) {
			return []any{float64(self.threadID), float64(self.endpoint), self.name, float64(self.parentEnd)}, nil
		}
		// worker_exit(code) stops the worker; worker_halted() reports
		// whether it is stopping.
		natives["worker_exit"] = func(args []any) (any, error) {
			self.exit(goFuncIntArg(args, 0))
			return nil, nil
		}
		natives["worker_halted"] = func(args []any) (any, error) {
			return self.halted.Load(), nil
		}
		// process.exit() in a worker stops the worker, not the process. The
		// error it returns ends the script that called it.
		natives["process_exit"] = func(args []any) (any, error) {
			self.exit(goFuncIntArg(args, 0))
			return nil, errWorkerExit
		}
	}
	for name, fn := range natives {
		if err := r.registerFuncLocked("__go_"+name, fn); err != nil {
			return err
		}
	}
	return r.execLocked(workerThreadsJSSource)
}

// errWorkerExit ends the script of a worker that called process.exit().
var errWorkerExit = errors.New("process.exit() was called in a worker")

func hubIDArg(args []any, i int) uint64 {
	if f, ok := goFuncArg(args, i).(float64); ok && f > 0 {
		return uint64(f)
	}
	return 0
}

// hubMessageArgs reads (id, kind, data, ports, parcel, ...buffers) into a message,
// where ports is a JSON array of endpoint ids.
func hubMessageArgs(args []any) *hubMessage {
	m := &hubMessage{}
	m.kind, _ = goFuncArg(args, 1).(string)
	m.data, _ = goFuncArg(args, 2).(string)
	if s, _ := goFuncArg(args, 3).(string); s != "" {
		_ = json.Unmarshal([]byte(s), &m.ports)
	}
	m.shared = takeSABParcel(parcelArg(args, 4))
	for i := 5; i < len(args); i++ {
		b, _ := args[i].([]byte)
		m.buffers = append(m.buffers, b)
	}
	return m
}

// create starts a worker whose first message is init.
func (wm *workerManager) create(opts workerOptions, init *hubMessage) any {
	hub := wm.ports.hub
	parentEnd, endpoint := hub.pair(wm.ports)
	hub.post(parentEnd, init)
	hub.release(endpoint, wm.ports)

	// Node makes the worker's environment with the Worker, before it
	// starts (Worker::New).
	var env *envStore
	switch {
	case opts.ShareEnv:
		env = wm.parent.env
	case opts.OwnEnv:
		env = newMapEnv(opts.Env)
	default:
		env = wm.parent.env.clone()
	}

	// The worker's program runs until the worker stops.
	ctx, cancel := context.WithCancel(context.Background())
	self := &workerSelf{
		threadID:  workerThreadIDs.Add(1),
		endpoint:  endpoint,
		parentEnd: parentEnd,
		name:      opts.Name,
		stop:      cancel,
	}
	self.refed.Store(true)
	wm.mu.Lock()
	wm.workers[self.threadID] = self
	wm.mu.Unlock()
	go wm.run(ctx, self, opts, env)
	return []any{float64(self.threadID), float64(parentEnd)}
}

// run is a worker's goroutine.
func (wm *workerManager) run(ctx context.Context, self *workerSelf, opts workerOptions, env *envStore) {
	hub := wm.ports.hub
	code := 1
	defer func() {
		self.stop()
		// The worker's end may not have been adopted, when the worker
		// stopped before its script started.
		hub.close(self.endpoint)
		hub.postTo(self.parentEnd, &hubMessage{kind: "exit", code: code})
	}()
	// fail reports a worker that could not start its script, as an Error
	// with message and code.
	fail := func(message, errorCode string) {
		b, _ := json.Marshal(map[string]string{"message": message, "code": errorCode})
		hub.postTo(self.parentEnd, &hubMessage{kind: "fail", data: string(b)})
		// A worker that could not start exits with 1, even before its
		// Runtime exists.
		self.decideExitCode(1)
		self.exit(1)
	}

	// The worker may do only what its parent may. What it writes to its
	// stdout and stderr goes to its parent's Worker, whose stdout and stderr
	// streams give it to the parent's process.stdout and process.stderr.
	parent := wm.parent
	rt, err := newInternal(NodeCompat(), WithFetch(), WithPermissions(parent.perms), asWorker(self),
		withWorkerEnv(env, parent.procEnv), withWebLocks(parent.webLocks),
		WithStdout(&workerStdio{hub: hub, end: self.parentEnd, kind: "stdout"}),
		WithStderr(&workerStdio{hub: hub, end: self.parentEnd, kind: "stderr"}))
	if err != nil {
		fail(err.Error(), "")
		return
	}
	self.setRuntime(rt)
	defer func() {
		_ = rt.Close()
	}()

	if !self.halted.Load() {
		hub.postTo(self.parentEnd, &hubMessage{kind: "online"})
	}
	// The worker's program: the script of its eval option, or the main
	// module, its file.
	// The import() calls of eval code call the program's import function
	// (internal/importcall).
	kind, name, script, shape := "eval", "[worker eval]", importcall.Rewrite(opts.Code, ""), entryScript
	argvName := name
	var positions *entryPositions
	if !opts.Eval {
		// process.argv[1] is the file name the Worker was given, and the
		// main module its real path, as in Node.
		kind, name, argvName = "main", mainModulePath(opts.Filename), opts.Filename
		if err := parent.perms.CheckRead(opts.Filename); err != nil {
			fail(err.Error(), "")
		} else if source, err := os.ReadFile(opts.Filename); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				fail("Cannot find module '"+opts.Filename+"'", "MODULE_NOT_FOUND")
			} else {
				fail(err.Error(), "")
			}
		} else if compiled, asyncEntry, esm, err := compileRunFile(name, source); err != nil {
			fail(err.Error(), "")
		} else if esm {
			kind = "esm"
			script, shape = string(source), entryScript
		} else {
			script, shape = entrySource(compiled, asyncEntry)
			positions = commonJSEntryPositions(name, string(source), compiled)
		}
	}
	if !self.halted.Load() {
		// The program reports its own exceptions; one that nothing handled
		// stops the worker. A worker whose program ended exits with the
		// program's exit code.
		start := func(*Value) error {
			start, err := rt.Eval("globalThis.__ramuneWorker.start")
			if err != nil {
				return err
			}
			defer start.Close()
			v, err := start.Call(kind, name, argvName)
			if err != nil {
				return err
			}
			return v.Close()
		}
		if exitCode, _, err := rt.runProgram(ctx, start, name, script, shape, positions); err == nil && !self.halted.Load() {
			self.decideExitCode(exitCode)
		}
	}
	self.mu.Lock()
	if self.exitSet {
		code = self.exitCode
	}
	self.mu.Unlock()
}

// workerStdio is a worker's stdout or stderr: what the worker writes goes to
// its parent, in order with its messages.
type workerStdio struct {
	hub  *messageHub
	end  uint64
	kind string
}

func (w *workerStdio) Write(p []byte) (int, error) {
	if len(p) != 0 {
		w.hub.postTo(w.end, &hubMessage{kind: w.kind, buffers: [][]byte{append([]byte(nil), p...)}})
	}
	return len(p), nil
}

// workerThreadsJSSource installs worker_threads and, in a worker, the
// worker's side of it.
const workerThreadsJSSource = `(function() {
'use strict';

// worker_threads, on the message hub (messagehub.go) and the structured
// serialization of webmessaging.go. Node.js's lib/internal/worker.js,
// lib/internal/worker/io.js and lib/internal/main/worker_thread.js are the
// model: the validation, the errors and the order of the events are theirs.

var ramuneUtil = globalThis.__ramuneUtil;
var web = globalThis.__webEvents;
var queueTask = globalThis.__eventLoop.queueTask;
var createTaskSource = globalThis.__eventLoop.createSource;
var reflectApply = Reflect.apply;
var objectDefineProperty = Object.defineProperty;
var objectEntries = Object.entries;
var objectKeys = Object.keys;
var objectToString = Object.prototype.toString;
var stringConcat = String.prototype.concat;
var arrayPrototypeValues = Array.prototype.values;
var arrayIteratorNext = Object.getPrototypeOf(reflectApply(arrayPrototypeValues, [], [])).next;
var MessagePortConstructor = globalThis.MessagePort;
var MessageChannelConstructor = globalThis.MessageChannel;
var BroadcastChannelConstructor = globalThis.BroadcastChannel;
var MessageEventConstructor = globalThis.MessageEvent;
var CustomEventConstructor = globalThis.CustomEvent;
var eventTargetRemove = EventTarget.prototype.removeEventListener;
var eventTargetDispatch = EventTarget.prototype.dispatchEvent;
var portStart = MessagePortConstructor.prototype.start;

var hubNatives = {
	pair: __go_hub_pair,
	post: __go_hub_post,
	postTo: __go_hub_postTo,
	release: __go_hub_release,
	adopt: __go_hub_adopt,
	close: __go_hub_close,
	ref: __go_hub_ref,
	receive: __go_hub_receive,
	onDeliver: __go_hub_onDeliver
};
var workerNatives = {
	create: __go_worker_create,
	terminate: __go_worker_terminate,
	ref: __go_worker_ref,
	done: __go_worker_done
};
// In a worker: [threadId, the parentPort's endpoint, name, the parent's
// endpoint], and the natives that stop it.
var selfInfo = null;
var selfNatives = null;
if (typeof __go_worker_self === 'function') {
	selfInfo = __go_worker_self();
	selfNatives = { exit: __go_worker_exit, halted: __go_worker_halted };
}
['hub_pair', 'hub_post', 'hub_postTo', 'hub_release', 'hub_adopt', 'hub_close', 'hub_ref',
	'hub_receive', 'hub_onDeliver', 'worker_create', 'worker_terminate', 'worker_ref',
	'worker_done', 'worker_self', 'worker_exit', 'worker_halted'].forEach(function(name) {
	delete globalThis['__go_' + name];
});

var messaging = globalThis.__ramuneWebInternal.takeMessaging();
messaging.attachHub(hubNatives);

function nodeModule(id) { return ramuneUtil.requireNode(id); }
function errorCodes() { return nodeModule('internal/errors').codes; }
function validators() { return nodeModule('internal/validators'); }

function postTo(id, kind, message) {
	reflectApply(hubNatives.postTo, undefined, [id, kind, message.data, message.ports, messaging.packShared(message.shared || [])].concat(message.buffers));
}

// --- MessagePort: Node.js's NodeEventTarget, ref() and unref() ---
//
// A listener that on() or once() adds gets a message's data in place of the
// event, and a port starts when such a listener of message is added.

function checkNodeEventTarget(value) {
	if (!messaging.isMessagePort(value)) throw new (errorCodes().ERR_INVALID_THIS)('NodeEventTarget');
}

function checkPort(value) {
	if (!messaging.isMessagePort(value)) throw new TypeError('Illegal invocation');
}

function addNodeStyleListener(port, type, listener, once) {
	web.addNodeStyleListener(port, type, listener, once);
	if (listener !== null && listener !== undefined && String(type) === 'message') reflectApply(portStart, port, []);
}

function removeListener(type, listener, options) {
	checkNodeEventTarget(this);
	reflectApply(eventTargetRemove, this, [type, listener, options]);
	return this;
}

function addListener(type, listener) {
	checkNodeEventTarget(this);
	addNodeStyleListener(this, type, listener, false);
	return this;
}

[
	['setMaxListeners', function setMaxListeners(n) {
		checkNodeEventTarget(this);
		nodeModule('events').setMaxListeners(n, this);
	}],
	['getMaxListeners', function getMaxListeners() {
		checkNodeEventTarget(this);
		return this[nodeModule('events').kMaxEventTargetListeners];
	}],
	['eventNames', function eventNames() {
		checkNodeEventTarget(this);
		return web.listenerTypes(this);
	}],
	['listenerCount', function listenerCount(type) {
		checkNodeEventTarget(this);
		return web.listenerCount(this, type);
	}],
	['off', removeListener],
	['removeListener', removeListener],
	['on', addListener],
	['addListener', addListener],
	['emit', function emit(type, arg) {
		checkNodeEventTarget(this);
		validators().validateString(type, 'type');
		var hadListeners = web.listenerCount(this, type) > 0;
		var event = type === 'message' || type === 'messageerror' ?
			new MessageEventConstructor(type, { data: arg }) :
			new CustomEventConstructor(type, { detail: arg });
		web.setNodeEventValue(event, arg);
		reflectApply(eventTargetDispatch, this, [event]);
		return hadListeners;
	}],
	['once', function once(type, listener) {
		checkNodeEventTarget(this);
		addNodeStyleListener(this, type, listener, true);
		return this;
	}],
	['removeAllListeners', function removeAllListeners(type) {
		checkNodeEventTarget(this);
		web.removeAllListeners(this, type);
		return this;
	}],
	['ref', function ref() {
		checkPort(this);
		messaging.setRefed(this, true);
	}],
	['unref', function unref() {
		checkPort(this);
		messaging.setRefed(this, false);
	}],
	['hasRef', function hasRef() {
		checkPort(this);
		return messaging.hasRef(this);
	}]
].forEach(function(pair) {
	objectDefineProperty(MessagePortConstructor.prototype, pair[0], {
		value: pair[1], writable: true, enumerable: false, configurable: true
	});
});

function receiveMessageOnPort(port) {
	if (!messaging.isMessagePort(port)) {
		var error = new TypeError('The "port" argument must be a MessagePort instance');
		error.code = 'ERR_INVALID_ARG_TYPE';
		throw error;
	}
	var item = messaging.receiveNow(port);
	if (item === undefined) return undefined;
	if (item.messageError) throw item.data;
	return { message: item.data };
}

// --- Environment data ---

var environmentData = new Map();

function setEnvironmentData(key, value) {
	if (value === undefined) environmentData.delete(key);
	else environmentData.set(key, value);
}

function getEnvironmentData(key) {
	return environmentData.get(key);
}

// --- Errors a worker reports to its parent ---
//
// Node.js's lib/internal/error_serdes.js: an Error of one of the standard
// constructors goes as its properties, the ones its prototypes give
// included, and comes back as an object with the same prototype and
// properties; another value goes as itself if it can be cloned, and as its
// inspection otherwise.

var standardErrors = {
	__proto__: null,
	Error: Error,
	TypeError: TypeError,
	RangeError: RangeError,
	URIError: URIError,
	SyntaxError: SyntaxError,
	ReferenceError: ReferenceError,
	EvalError: EvalError
};
var customInspectSymbol = Symbol.for('nodejs.util.inspect.custom');

function inspect(value) {
	return nodeModule('internal/util/inspect').inspect(value);
}

function errorConstructorName(error) {
	for (var current = error; current !== null; current = Object.getPrototypeOf(current)) {
		var constructorDescriptor = Object.getOwnPropertyDescriptor(current, 'constructor');
		if (!constructorDescriptor || !constructorDescriptor.value) continue;
		var nameDescriptor = Object.getOwnPropertyDescriptor(constructorDescriptor.value, 'name');
		var name = nameDescriptor && nameDescriptor.value;
		if (typeof name === 'string' && standardErrors[name] !== undefined) return name;
	}
	return undefined;
}

function errorProperties(object, target, rememberSet) {
	var all = {};
	if (object === null) return all;
	Object.assign(all, errorProperties(Object.getPrototypeOf(object), target, rememberSet));
	var keys = Object.getOwnPropertyNames(object);
	for (var i = 0; i < keys.length; i++) {
		var key = keys[i];
		var descriptor;
		try {
			descriptor = Object.getOwnPropertyDescriptor(object, key);
		} catch (_) {
			continue;
		}
		if (descriptor.get && key !== '__proto__') {
			try {
				descriptor.value = reflectApply(descriptor.get, target, []);
				delete descriptor.get;
				delete descriptor.set;
			} catch (_) {}
		}
		if (key === 'cause') {
			descriptor.value = serializeError(descriptor.value, rememberSet);
			delete descriptor.get;
			delete descriptor.set;
			all[key] = descriptor;
		} else if ('value' in descriptor && typeof descriptor.value !== 'function' && typeof descriptor.value !== 'symbol') {
			delete descriptor.get;
			delete descriptor.set;
			all[key] = descriptor;
		}
	}
	return all;
}

function serializeError(error, rememberSet) {
	if (rememberSet === undefined) rememberSet = new Set();
	if (typeof error === 'symbol') return { kind: 'symbol', text: inspect(error) };
	try {
		if (typeof error === 'object' && reflectApply(objectToString, error, []) === '[object Error]') {
			if (rememberSet.has(error)) return { kind: 'circular' };
			rememberSet.add(error);
			var name = errorConstructorName(error);
			if (name !== undefined) {
				var record = { kind: 'error', constructor: name, properties: errorProperties(error, error, rememberSet) };
				// Node.js's serialize() of the record throws here when a
				// property cannot be cloned.
				messaging.serialize(record, []);
				return record;
			}
		}
	} catch (_) {}
	try {
		if (error !== null && error !== undefined && customInspectSymbol in error) {
			return { kind: 'custom', text: inspect(error) };
		}
	} catch (_) {}
	try {
		messaging.serialize(error, []);
		return { kind: 'value', value: error };
	} catch (_) {}
	return { kind: 'inspected', text: inspect(error) };
}

function deserializeError(record) {
	switch (record.kind) {
	case 'error': {
		var Constructor = standardErrors[record.constructor] || Error;
		var properties = record.properties;
		objectDefineProperty(properties, Symbol.toStringTag, {
			value: { value: 'Error', configurable: true },
			enumerable: true
		});
		if (properties.cause && 'value' in properties.cause) {
			properties.cause.value = deserializeError(properties.cause.value);
		}
		return Object.create(Constructor.prototype, properties);
	}
	case 'value':
		return record.value;
	case 'symbol':
		return Symbol.for(record.text.substring('Symbol('.length, record.text.length - 1));
	case 'custom':
	case 'circular': {
		var text = record.kind === 'custom' ? record.text : '[Circular object]';
		var object = { __proto__: null };
		object[customInspectSymbol] = function() { return text; };
		return object;
	}
	}
	return record.text;
}

// --- The worker's side ---

var isMainThread = selfInfo === null;
var threadId = isMainThread ? 0 : selfInfo[0];
var threadName = isMainThread ? '' : selfInfo[2];
var parentPort = null;
var workerData = null;
var parentEnd = 0;
var startData = null;

if (!isMainThread) {
	parentEnd = selfInfo[3];

	// An exception or a rejection that nothing handled ends the worker, as
	// Node's workerOnGlobalUncaughtException does, once onUncaught
	// (nodecompat.go) emitted exit: its parent's Worker gets it as an error
	// event, and the worker exits with code.
	var workerEnd = function(error, fromPromise, code) {
		if (selfNatives.halted()) return;
		try {
			postTo(parentEnd, 'error', messaging.serialize(serializeError(error), []));
		} catch (_) {
			postTo(parentEnd, 'fail', {
				data: JSON.stringify({ message: 'Serializing an uncaught exception failed', code: 'ERR_WORKER_UNSERIALIZABLE_ERROR' }),
				ports: '[]',
				buffers: []
			});
		}
		selfNatives.exit(code);
	};

	objectDefineProperty(globalThis, '__ramuneWorker', {
		value: {
			// start(kind, name, argvName) starts the worker's program
			// (program.go), whose entry is name, of kind 'eval' or 'main',
			// and process.argv[1] argvName. The worker's first message,
			// which start takes once the Runtime is installed, gives argv,
			// workerData and the environment data.
			start: function(kind, name, argvName) {
				parentPort = messaging.adoptPort(selfInfo[1]);
				var startItem = messaging.receiveNow(parentPort);
				if (startItem !== undefined && !startItem.messageError) {
					startData = startItem.data;
					workerData = startData.workerData;
					startData.environmentData.forEach(function(value, key) {
						environmentData.set(key, value);
					});
				}
				var process = globalThis.process;
				if (startData !== null) {
					process.argv = [startData.argv0, argvName].concat(startData.argv);
				}
				ramuneUtil.program.start(kind, name, { end: workerEnd, stopped: selfNatives.halted, worker: true });
				// A first message that could not be deserialized is
				// uncaught, before the script runs.
				if (startItem !== undefined && startItem.messageError) {
					web.reportException(startItem.data);
				}
			}
		},
		writable: false, enumerable: false, configurable: false
	});
}

// --- Worker ---

var SHARE_ENV = Symbol.for('nodejs.worker_threads.SHARE_ENV');
var workerStates = new WeakMap();

// workerEnv is how the Worker's env option makes the worker's process.env
// (lib/internal/worker.js and Worker::New): the own enumerable entries of an
// object, the values as strings, without the names that are array indices
// (KVStore::AssignFromObject reads those as numbers and skips them); a copy
// of the parent's for undefined or null; the parent's own for SHARE_ENV.
function workerEnv(env) {
	if (typeof env === 'object' && env !== null) {
		var copy = { __proto__: null };
		var entries = objectEntries(env);
		for (var i = 0; i < entries.length; i++) {
			copy[entries[i][0]] = reflectApply(stringConcat, '', [entries[i][1]]);
		}
		var keys = objectKeys(copy);
		var pairs = [];
		for (var j = 0; j < keys.length; j++) {
			var index = keys[j] >>> 0;
			if ('' + index === keys[j] && index !== 4294967295) continue;
			pairs[pairs.length] = [keys[j], copy[keys[j]]];
		}
		return { ownEnv: true, env: pairs };
	}
	if (env == null) return {};
	if (env !== SHARE_ENV) {
		throw new (errorCodes().ERR_INVALID_ARG_TYPE)('options.env', ['object', 'undefined', 'null', 'worker_threads.SHARE_ENV'], env);
	}
	return { shareEnv: true };
}

function isURL(value) {
	return value !== null && value !== undefined && typeof value.href === 'string' &&
		typeof value.protocol === 'string' && value.auth === undefined && value.path === undefined;
}

// workerConstructorTransferList is the transfer list of the Worker
// constructor: Node.js appends ...new SafeArrayIterator(options.transferList)
// to it (lib/internal/worker.js), an array iterator over the option, which
// reads it as an array-like object (a string's characters, nothing of an
// object without a length) and ignores a falsy option.
function workerConstructorTransferList(value) {
	var result = [];
	if (!value) return result;
	var iterator = reflectApply(arrayPrototypeValues, value, []);
	for (;;) {
		var step = reflectApply(arrayIteratorNext, iterator, []);
		if (step.done) return result;
		result[result.length] = step.value;
	}
}

function workerStateOf(worker) {
	var state = workerStates.get(worker);
	if (state === undefined) throw new TypeError('Illegal invocation');
	return state;
}

function pipeWithoutWarning(source, destination) {
	var sourceMaxListeners = source._maxListeners;
	var destinationMaxListeners = destination._maxListeners;
	source.setMaxListeners(Infinity);
	destination.setMaxListeners(Infinity);
	source.pipe(destination);
	source._maxListeners = sourceMaxListeners;
	destination._maxListeners = destinationMaxListeners;
}

function workerReceiver(worker, state) {
	return function receive(kind, data, portsJSON, code, buffers, shared) {
		switch (kind) {
		case '': {
			var type = 'message';
			var value;
			try {
				value = messaging.deserialize(data, portsJSON, buffers, shared).value;
			} catch (error) {
				type = 'messageerror';
				value = error;
			}
			queueTask(function() {
				if (!state.exited) worker.emit(type, value);
			}, state.source);
			return;
		}
		case 'stdout':
		case 'stderr': {
			var chunk = buffers[0];
			queueTask(function() {
				var stream = state.stdio[kind];
				if (!stream.readableEnded) stream.push(chunk);
			}, state.source);
			return;
		}
		case 'online':
			queueTask(function() {
				state.online = true;
				worker.emit('online');
			}, state.source);
			return;
		case 'error': {
			var error = deserializeError(messaging.deserialize(data, portsJSON, buffers, shared).value);
			queueTask(function() { worker.emit('error', error); }, state.source);
			return;
		}
		case 'fail': {
			var description = JSON.parse(data);
			var failure = new Error(description.message);
			if (description.code) {
				failure.code = description.code;
				if (description.code === 'MODULE_NOT_FOUND') failure.requireStack = [];
			}
			queueTask(function() { worker.emit('error', failure); }, state.source);
			return;
		}
		case 'exit':
			queueTask(function() { workerExited(worker, state, code); }, state.source);
			return;
		}
		// close: the worker's parentPort was closed; its control messages
		// still come.
	};
}

function workerExited(worker, state, code) {
	if (state.exited) return;
	state.exited = true;
	messaging.deleteReceiver(state.parentEnd);
	hubNatives.close(state.parentEnd);
	workerNatives.done(state.threadId);
	worker.removeAllListeners('message');
	worker.removeAllListeners('messageerror');
	var stdout = state.stdio.stdout;
	var stderr = state.stdio.stderr;
	if (!stdout.readableEnded) stdout.push(null);
	if (!stderr.readableEnded) stderr.push(null);
	worker.emit('exit', code);
	worker.removeAllListeners();
}

// makeWorkerClass makes Worker once Node.js's events module is loaded.
function makeWorkerClass(EventEmitter) {
	class Worker extends EventEmitter {
		constructor(filename, options = {}) {
			super();
			var codes = errorCodes();
			var validate = validators();
			var path = nodeModule('path');
			if (options.execArgv) validate.validateArray(options.execArgv, 'options.execArgv');
			var argv = [];
			if (options.argv) {
				validate.validateArray(options.argv, 'options.argv');
				argv = options.argv.map(String);
			}

			var isEval = false;
			if (options.eval) {
				if (typeof filename !== 'string') {
					throw new codes.ERR_INVALID_ARG_VALUE('options.eval', options.eval, "must be false when 'filename' is not a string");
				}
				isEval = true;
			} else if (isURL(filename) && filename.protocol === 'data:') {
				throw new Error('Workers from data: URLs are not supported');
			} else if (isURL(filename)) {
				filename = nodeModule('url').fileURLToPath(filename);
			} else if (typeof filename !== 'string') {
				throw new codes.ERR_INVALID_ARG_TYPE('filename', ['string', 'URL'], filename);
			} else if (path.isAbsolute(filename) || /^\.\.?[\\/]/.test(filename)) {
				filename = path.resolve(filename);
			} else {
				throw new codes.ERR_WORKER_PATH(filename);
			}

			var env = workerEnv(options.env);
			var name = 'WorkerThread';
			if (options.name) {
				validate.validateString(options.name, 'options.name');
				name = options.name.trim();
			}

			var process = globalThis.process;
			var argv0 = process && process.argv && typeof process.argv[0] === 'string' ? process.argv[0] : 'ramune';
			var start = messaging.serialize({
				argv: argv,
				argv0: argv0,
				eval: isEval,
				filename: isEval ? null : filename,
				workerData: options.workerData,
				environmentData: environmentData
			}, workerConstructorTransferList(options.transferList));

			var created = reflectApply(workerNatives.create, undefined, [JSON.stringify({
				filename: isEval ? '' : filename,
				code: isEval ? filename : '',
				eval: isEval,
				name: name,
				shareEnv: env.shareEnv === true,
				ownEnv: env.ownEnv === true,
				env: env.env
			}), '', start.data, start.ports, messaging.packShared(start.shared)].concat(start.buffers));

			var Readable = nodeModule('stream').Readable;
			var stdout = new Readable({ read: function() {} });
			var stderr = new Readable({ read: function() {} });
			if (!options.stdout) pipeWithoutWarning(stdout, process.stdout);
			if (!options.stderr) pipeWithoutWarning(stderr, process.stderr);

			var state = {
				threadId: created[0],
				parentEnd: created[1],
				name: name,
				online: false,
				exited: false,
				stdio: { stdin: null, stdout: stdout, stderr: stderr },
				// The event loop's source of the worker's events, as the
				// MessagePort a Node.js Worker gets them through.
				source: createTaskSource()
			};
			workerStates.set(this, state);
			messaging.setReceiver(state.parentEnd, workerReceiver(this, state));
			this.performance = {
				eventLoopUtilization: function eventLoopUtilization() {
					return { idle: 0, active: 0, utilization: 0 };
				}
			};
			var worker = this;
			process.nextTick(function() { process.emit('worker', worker); });
		}

		postMessage(value, transferList) {
			var state = workerStateOf(this);
			if (state.exited) return;
			if (arguments.length === 0) {
				// The error of the MessagePort Node.js posts through.
				var error = new TypeError('Not enough arguments to MessagePort.postMessage');
				error.code = 'ERR_MISSING_ARGS';
				throw error;
			}
			var transfer = messaging.transferArgument(transferList);
			var message = messaging.serialize(value, transfer);
			reflectApply(hubNatives.post, undefined, [state.parentEnd, '', message.data, message.ports, messaging.packShared(message.shared)].concat(message.buffers));
		}

		terminate() {
			var state = workerStateOf(this);
			this.ref();
			if (state.exited) return Promise.resolve();
			workerNatives.terminate(state.threadId);
			var worker = this;
			return new Promise(function(resolve) { worker.once('exit', resolve); });
		}

		async [Symbol.asyncDispose]() {
			await this.terminate();
		}

		ref() {
			var state = workerStateOf(this);
			if (!state.exited) workerNatives.ref(state.threadId, true);
		}

		unref() {
			var state = workerStateOf(this);
			if (!state.exited) workerNatives.ref(state.threadId, false);
		}

		get threadId() {
			var state = workerStateOf(this);
			return state.exited ? -1 : state.threadId;
		}

		get threadName() {
			var state = workerStateOf(this);
			return state.exited ? null : state.name;
		}

		get stdin() { return workerStateOf(this).stdio.stdin; }
		get stdout() { return workerStateOf(this).stdio.stdout; }
		get stderr() { return workerStateOf(this).stdio.stderr; }

		get resourceLimits() {
			workerStateOf(this);
			return {};
		}
	}
	return Worker;
}

// internal/locks reads Node's internal/worker for the thread id in a
// lock's clientId. The runtime's worker implementation already knows it
// here; the lazy graph's small fallback does not.
ramuneUtil.provideNodeModule('internal/worker', function() {
	return {
		__proto__: null,
		isMainThread: isMainThread,
		ownsProcessState: isMainThread,
		threadId: threadId,
		threadName: threadName
	};
});

ramuneUtil.defineBuiltinModule('worker_threads', function() {
	var Worker = makeWorkerClass(nodeModule('events'));
	var internalBuffer = nodeModule('internal/buffer');
	// lib/internal/worker.js wraps the main thread's process.chdir when it
	// loads, to count the chdirs that its workers' process.cwd() checks. The
	// count is the process's here (processdir.go), so the wrapper only calls
	// through.
	if (isMainThread && typeof process.chdir === 'function') {
		var originalChdir = process.chdir;
		process.chdir = function(path) {
			originalChdir(path);
		};
	}
	var exports = {
		isInternalThread: false,
		isMainThread: isMainThread,
		MessagePort: MessagePortConstructor,
		MessageChannel: MessageChannelConstructor,
		markAsUncloneable: globalThis.__ramuneWebInternal.markAsUncloneable,
		markAsUntransferable: internalBuffer.markAsUntransferable,
		isMarkedAsUntransferable: internalBuffer.isMarkedAsUntransferable,
		receiveMessageOnPort: receiveMessageOnPort,
		resourceLimits: {},
		threadId: threadId,
		threadName: threadName,
		SHARE_ENV: SHARE_ENV,
		Worker: Worker,
		parentPort: parentPort,
		workerData: workerData,
		BroadcastChannel: BroadcastChannelConstructor,
		setEnvironmentData: setEnvironmentData,
		getEnvironmentData: getEnvironmentData
	};
	// As Node's lib/worker_threads.js: the Web Locks API loads once locks is
	// used.
	nodeModule('internal/util').defineLazyProperties(exports, 'internal/locks', ['locks']);
	return exports;
});
})();
`
