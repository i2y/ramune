package ramune

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os/exec"
	"strings"
	"sync"
	"syscall"
)

// asyncChildOptions are childOptions with the asynchronous spawn protocol's
// whole argv: args[0] is argv0, as Node's normalizeSpawnArguments makes it.
type asyncChildOptions struct {
	Cwd                      string           `json:"cwd"`
	EnvPairs                 []string         `json:"envPairs"`
	ArgsAreArgv              bool             `json:"argsAreArgv"`
	Stdio                    []childStdioSpec `json:"stdio"`
	WindowsVerbatimArguments bool             `json:"windowsVerbatimArguments"`
}

// asyncProcess represents a running subprocess managed by the Runtime.
type asyncProcess struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser

	mu       sync.Mutex
	events   []processEvent // pending events to deliver to JS
	exited   bool
	closed   bool // the last event, "close", is queued
	exitCode int
	// killSignal is the signal of the last kill that succeeded (0 for a
	// check that the process runs), which libuv reports as the signal of a
	// Windows process's exit.
	killSignal int
}

type processEvent struct {
	Kind      string // "stdout", "stderr", "exit", "close", "error"
	Data      string
	PayloadID int
	Code      int
	// Errno is libuv's error of a spawn that failed (an "error" event).
	Errno int
	// Signal is the name of the signal that ended the process (libuv's
	// term_signal, as Node's signo_string names it), or "".
	Signal string
}

// processManager tracks all async processes for a Runtime.
type processManager struct {
	mu        sync.Mutex
	processes map[int]*asyncProcess
	nextID    int
	wakeFn    func() // wakes event loop when events arrive
	payloads  *bytePayloadStore
}

func newProcessManager(payloads *bytePayloadStore) *processManager {
	return &processManager{
		processes: make(map[int]*asyncProcess),
		nextID:    1,
		payloads:  payloads,
	}
}

// spawnProcess starts a new async subprocess: its number in pm, and its
// process id.
func (pm *processManager) spawnProcess(command string, args []string, opts asyncChildOptions) (int, int, error) {
	cmd := childCommand(command, args, childOptions{Cwd: opts.Cwd, EnvPairs: opts.EnvPairs})
	if opts.ArgsAreArgv && len(args) != 0 {
		cmd.Args = append([]string(nil), args...)
	}
	setChildCommandLine(cmd, opts.WindowsVerbatimArguments)

	setup, err := setupChildStdio(cmd, opts.Stdio)
	if err != nil {
		return 0, 0, err
	}

	startErr := cmd.Start()
	setup.closeAfterStart()

	proc := &asyncProcess{
		cmd:    cmd,
		stdin:  setup.stdin,
		stdout: setup.outputs[1],
		stderr: setup.outputs[2],
	}

	pm.mu.Lock()
	id := pm.nextID
	pm.nextID++
	pm.processes[id] = proc
	pm.mu.Unlock()

	if startErr != nil {
		// A file that cannot be exec'd is a runtime error of the ChildProcess,
		// as Node's ChildProcess.spawn reports it: 'error', then 'close' with
		// the libuv error as its code, not an exception of spawn().
		errno := childStartErrno(startErr)
		setup.closeParentPipes()
		proc.mu.Lock()
		proc.exited = true
		proc.closed = true
		proc.exitCode = errno
		proc.events = append(proc.events,
			processEvent{Kind: "error", Code: errno, Errno: errno},
			processEvent{Kind: "close", Code: errno},
		)
		proc.mu.Unlock()
		if pm.wakeFn != nil {
			pm.wakeFn()
		}
		return id, 0, nil
	}

	// The readers close their pipe at the end of the output.
	var ioWg sync.WaitGroup
	outputCount := 0
	if proc.stdout != nil {
		outputCount++
	}
	if proc.stderr != nil {
		outputCount++
	}
	ioWg.Add(outputCount)

	// Read stdout and stderr in background goroutines. The chunks are the
	// pipe's, not lines: a child that never writes a newline still has its
	// output read and can be killed once maxBuffer is exceeded.
	readOutput := func(pipe io.ReadCloser, kind string) {
		defer ioWg.Done()
		defer pipe.Close()
		buf := make([]byte, 64*1024)
		for {
			n, err := pipe.Read(buf)
			if n > 0 {
				payload := append([]byte(nil), buf[:n]...)
				proc.mu.Lock()
				proc.events = append(proc.events, processEvent{Kind: kind, PayloadID: pm.payloads.add(payload)})
				proc.mu.Unlock()
				if pm.wakeFn != nil {
					pm.wakeFn()
				}
			}
			if err != nil {
				break
			}
		}
	}
	if proc.stdout != nil {
		go readOutput(proc.stdout, "stdout")
	}
	if proc.stderr != nil {
		go readOutput(proc.stderr, "stderr")
	}

	// Reap the process when it exits ("exit"), and end with "close" once
	// both outputs have ended, as Node's ChildProcess emits them. The
	// process is waited for with Process.Wait, not Cmd.Wait: Cmd.Wait closes
	// the pipes as soon as the process exits, which loses the output the
	// readers have not read yet (os/exec: it is incorrect to call Wait
	// before all reads from the pipe have completed).
	go func() {
		state, waitErr := cmd.Process.Wait()
		// The process can read no more of its input.
		if proc.stdin != nil {
			proc.stdin.Close()
		}
		proc.mu.Lock()
		exitCode, signal := 0, 0
		if waitErr == nil {
			exitCode, signal = childExit(state, proc.killSignal)
		}
		proc.exited = true
		proc.exitCode = exitCode
		proc.events = append(proc.events, processEvent{Kind: "exit", Code: exitCode, Signal: signoString(signal)})
		proc.mu.Unlock()
		if pm.wakeFn != nil {
			pm.wakeFn()
		}
		ioWg.Wait()
		proc.mu.Lock()
		proc.closed = true
		proc.events = append(proc.events, processEvent{Kind: "close", Code: exitCode})
		proc.mu.Unlock()
		if pm.wakeFn != nil {
			pm.wakeFn()
		}
	}()

	return id, cmd.Process.Pid, nil
}

// childStartErrno is the libuv error of exec'ing a child that failed to
// start. lookCommand reports a missing command and one that may not be
// executed without their errno; they are uv_spawn's ENOENT and EACCES.
func childStartErrno(err error) int {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return uvErrorCode(errno)
	}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return uvErrorCode(syscall.ENOENT)
	}
	if errors.Is(err, fs.ErrPermission) {
		return uvErrorCode(syscall.EACCES)
	}
	return uvErrorCode(syscall.EINVAL)
}

// drainEvents returns and clears pending events for a process.
func (pm *processManager) drainEvents(id int) []processEvent {
	pm.mu.Lock()
	proc, ok := pm.processes[id]
	pm.mu.Unlock()
	if !ok {
		return nil
	}

	proc.mu.Lock()
	events := proc.events
	proc.events = nil
	closed := proc.closed
	proc.mu.Unlock()

	// A process whose last event is in this batch is done.
	if closed {
		pm.mu.Lock()
		delete(pm.processes, id)
		pm.mu.Unlock()
	}

	return events
}

// writeStdin writes data to the process's stdin.
func (pm *processManager) writeStdin(id int, data []byte) error {
	pm.mu.Lock()
	proc, ok := pm.processes[id]
	pm.mu.Unlock()
	if !ok {
		return fmt.Errorf("process %d not found", id)
	}
	if proc.stdin == nil {
		return fmt.Errorf("process %d stdin is not a pipe", id)
	}
	_, err := proc.stdin.Write(data)
	return err
}

// closeStdin closes the process's stdin.
func (pm *processManager) closeStdin(id int) error {
	pm.mu.Lock()
	proc, ok := pm.processes[id]
	pm.mu.Unlock()
	if !ok {
		return fmt.Errorf("process %d not found", id)
	}
	if proc.stdin == nil {
		return nil
	}
	return proc.stdin.Close()
}

// closeOutput closes the parent's end of one of the process's output pipes,
// as destroying the stream of a Node ChildProcess does. Closing it also ends
// the reader when a descendant keeps its own copy of the pipe open.
func (pm *processManager) closeOutput(id int, stderr bool) error {
	pm.mu.Lock()
	proc, ok := pm.processes[id]
	pm.mu.Unlock()
	if !ok {
		return fmt.Errorf("process %d not found", id)
	}
	if stderr {
		if proc.stderr == nil {
			return nil
		}
		return proc.stderr.Close()
	}
	if proc.stdout == nil {
		return nil
	}
	return proc.stdout.Close()
}

// killProcess is uv_process_kill: it sends the process sig, 0 or libuv's
// error. A process that was reaped is gone (ESRCH).
func (pm *processManager) killProcess(id, sig int) int {
	pm.mu.Lock()
	proc, ok := pm.processes[id]
	pm.mu.Unlock()
	if !ok {
		return uvErrorCode(syscall.ESRCH)
	}
	proc.mu.Lock()
	exited := proc.exited
	proc.mu.Unlock()
	if exited {
		return uvErrorCode(syscall.ESRCH)
	}
	err := signalChild(proc.cmd.Process, sig)
	if err == 0 {
		proc.mu.Lock()
		proc.killSignal = sig
		proc.mu.Unlock()
	}
	return err
}

// hasActive returns true if any process is still running.
func (pm *processManager) hasActive() bool {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	return len(pm.processes) > 0
}

// processEvents drains events from all processes and delivers them to JS.
// Must be called on the dedicated JSC goroutine.
func (pm *processManager) processEvents(r *Runtime) {
	if pm == nil {
		return
	}
	pm.mu.Lock()
	if len(pm.processes) == 0 {
		pm.mu.Unlock()
		return
	}
	// Collect events from all processes.
	type pidEvents struct {
		id     int
		events []processEvent
	}
	var all []pidEvents
	var closed []int
	for id, proc := range pm.processes {
		proc.mu.Lock()
		if len(proc.events) > 0 {
			all = append(all, pidEvents{id, proc.events})
			proc.events = nil
			if proc.closed {
				closed = append(closed, id)
			}
		}
		proc.mu.Unlock()
	}
	for _, id := range closed {
		delete(pm.processes, id)
	}
	pm.mu.Unlock()

	if len(all) == 0 {
		return
	}

	// Deliver events to JS via __processDeliverEvents.
	evMap := make(map[string][]map[string]any, len(all))
	for _, pe := range all {
		key := itoa(pe.id)
		evs := make([]map[string]any, len(pe.events))
		for i, e := range pe.events {
			evs[i] = map[string]any{"Kind": e.Kind, "Data": e.Data, "PayloadID": e.PayloadID, "Code": e.Code, "Signal": e.Signal, "Errno": e.Errno}
		}
		evMap[key] = evs
	}
	data, _ := json.Marshal(evMap)
	r.execLocked("if(typeof __processDeliverEvents==='function')__processDeliverEvents(" + string(data) + ")")
}

// --- Go callbacks for JS ---

func goAsyncSpawn(pm *processManager) GoFunc {
	return func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("spawn: command required")
		}
		command, _ := args[0].(string)

		var cmdArgs []string
		if len(args) > 1 {
			if s, ok := args[1].(string); ok && s != "" {
				json.Unmarshal([]byte(s), &cmdArgs)
			}
		}

		var opts asyncChildOptions
		if len(args) > 2 {
			if s, ok := args[2].(string); ok && s != "" {
				json.Unmarshal([]byte(s), &opts)
			}
		}

		id, pid, err := pm.spawnProcess(command, cmdArgs, opts)
		var spawnErr *childSpawnError
		if errors.As(err, &spawnErr) {
			// uv_spawn's error for the stdio, which spawn throws: the third
			// element.
			return jsArray{float64(0), float64(0), float64(spawnErr.errno)}, nil
		}
		if err != nil {
			return nil, err
		}
		// The process's number here, and its process id.
		return jsArray{float64(id), float64(pid)}, nil
	}
}

func goAsyncSpawnWrite(pm *processManager) GoFunc {
	return func(args []any) (any, error) {
		if len(args) < 2 {
			return nil, fmt.Errorf("write: pid and data required")
		}
		id, _ := args[0].(float64)
		data, _ := args[1].([]byte)
		return nil, pm.writeStdin(int(id), data)
	}
}

func goAsyncSpawnCloseStdin(pm *processManager) GoFunc {
	return func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("closeStdin: pid required")
		}
		id, _ := args[0].(float64)
		return nil, pm.closeStdin(int(id))
	}
}

func goAsyncSpawnCloseOutput(pm *processManager) GoFunc {
	return func(args []any) (any, error) {
		if len(args) < 2 {
			return nil, fmt.Errorf("closeOutput: pid and stream required")
		}
		id, _ := args[0].(float64)
		stream, _ := args[1].(string)
		return nil, pm.closeOutput(int(id), stream == "stderr")
	}
}

// goAsyncSpawnKill is kill(id, signal): 0 or libuv's error.
func goAsyncSpawnKill(pm *processManager) GoFunc {
	return func(args []any) (any, error) {
		return float64(pm.killProcess(goFuncIntArg(args, 0), goFuncIntArg(args, 1))), nil
	}
}

func goAsyncSpawnDrain(pm *processManager) GoFunc {
	return func(args []any) (any, error) {
		if len(args) < 1 {
			return "[]", nil
		}
		id, _ := args[0].(float64)
		events := pm.drainEvents(int(id))
		if len(events) == 0 {
			return "[]", nil
		}
		out, _ := json.Marshal(events)
		return string(out), nil
	}
}

func goAsyncSpawnHasActive(pm *processManager) GoFunc {
	return func(args []any) (any, error) {
		return pm.hasActive(), nil
	}
}

// installAsyncSpawn registers the async spawn callbacks.
// Must be called with rt.mu held.
func (r *Runtime) installAsyncSpawn() error {
	pm := newProcessManager(r.bytePayloads)
	pm.wakeFn = r.Wake
	r.procMgr = pm

	if err := r.registerFuncLocked("__go_async_spawn", r.withRunCheck(goAsyncSpawn(pm))); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_async_spawn_write", goAsyncSpawnWrite(pm)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_async_spawn_close_stdin", goAsyncSpawnCloseStdin(pm)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_async_spawn_close_output", goAsyncSpawnCloseOutput(pm)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_async_spawn_kill", goAsyncSpawnKill(pm)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_async_spawn_drain", goAsyncSpawnDrain(pm)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_async_spawn_has_active", goAsyncSpawnHasActive(pm)); err != nil {
		return err
	}

	return r.execLocked(asyncSpawnJSSource())
}

func asyncSpawnJSSource() string {
	return strings.TrimSpace(`
(function() {
	var requireNode = globalThis.__ramuneUtil.requireNode;
	var takeBytePayload = globalThis.__ramuneUtil.bytePayloadTake;
	var spawnEnvPairs = globalThis.__ramuneUtil.spawnEnvPairs;
	var processNextTick = process.nextTick;
	// Override spawn to use async process management.
	var cp = globalThis.require('child_process');
	// Node's events module loads on first use, not when the runtime starts.
	function newEventEmitter() {
		return new (requireNode('events'))();
	}
	function validators() { return requireNode('internal/validators'); }
	function errorModule() { return requireNode('internal/errors'); }
	function internalUtil() { return requireNode('internal/util'); }
	// uvErrorNumber is internalBinding('uv')'s UV_<name>. Ramune: user code
	// reaches the requireNode bridge, which does not serve the bindings, so
	// the number comes from the same constants table the binding serves.
	function uvErrorNumber(name) {
		var errors = globalThis.__ramuneUtil.nodeConstants().uv;
		for (var i = 0; i < errors.length; i++) if (errors[i][1] === name) return errors[i][0];
		return 0;
	}

	// validateArgumentNullCheck and validateArgumentsNullCheck are Node's
	// lib/child_process.js helpers of those names.
	function validateArgumentNullCheck(arg, propName) {
		if (typeof arg === 'string' && arg.indexOf('\u0000') !== -1) {
			throw new (errorModule().codes.ERR_INVALID_ARG_VALUE)(propName, arg, 'must be a string without null bytes');
		}
	}
	function validateArgumentsNullCheck(args, propName) {
		for (var i = 0; i < args.length; ++i) {
			validateArgumentNullCheck(args[i], propName + '[' + i + ']');
		}
	}
	function validateTimeout(timeout) {
		if (timeout != null) {
			validators().validateInteger(timeout, 'timeout', 0);
		}
	}
	function sanitizeKillSignal(killSignal) {
		if (typeof killSignal === 'string' || typeof killSignal === 'number') {
			return internalUtil().convertToValidSignal(killSignal);
		} else if (killSignal != null) {
			throw new (errorModule().codes.ERR_INVALID_ARG_TYPE)('options.killSignal', ['string', 'number'], killSignal);
		}
	}

	function validateMaxBuffer(maxBuffer) {
		if (maxBuffer != null) {
			validators().validateNumber(maxBuffer, 'options.maxBuffer', 0);
		}
	}

	// stdioStringToArray and getValidStdio are Node v26.14.0's
	// lib/internal/child_process.js functions, with the handle wrapping of
	// net sockets replaced by the descriptors Ramune's streams expose. The
	// objects they make translate directly into the Go child's stdio setup.
	function stdioStringToArray(stdio, channel) {
		var options = [];
		switch (stdio) {
			case 'ignore':
			case 'overlapped':
			case 'pipe': options.push(stdio, stdio, stdio); break;
			case 'inherit': options.push(0, 1, 2); break;
			default:
				throw new (errorModule().codes.ERR_INVALID_ARG_VALUE)('stdio', stdio);
		}
		if (channel) options.push(channel);
		return options;
	}
	function inspectStdioValue(value) {
		return requireNode('util').inspect(value);
	}
	function streamFD(value) {
		if (value === null || (typeof value !== 'object' && typeof value !== 'function')) return undefined;
		if (typeof value.fd === 'number') return value.fd;
		if (value._handle && typeof value._handle.fd === 'number') return value._handle.fd;
		if (value.handle && typeof value.handle.fd === 'number') return value.handle.fd;
		return undefined;
	}
	function getValidStdio(stdio, sync) {
		if (typeof stdio === 'string') {
			stdio = stdioStringToArray(stdio);
		} else if (!Array.isArray(stdio)) {
			throw new (errorModule().codes.ERR_INVALID_ARG_VALUE)('stdio', stdio);
		}
		while (stdio.length < 3) stdio.push(undefined);
		var errors = errorModule().codes;
		var result = [];
		for (var i = 0; i < stdio.length; i++) {
			// ArrayPrototypeReduce skips holes, and the entries after one move
			// down while keeping the direction flags of their original index.
			if (!(i in stdio)) continue;
			var entry = stdio[i];
			if (entry == null) entry = i < 3 ? 'pipe' : 'ignore';
			if (entry === 'ignore') {
				result.push({ type: 'ignore' });
			} else if (entry === 'pipe' || entry === 'overlapped' || (typeof entry === 'number' && entry < 0)) {
				result.push({
					type: entry === 'overlapped' ? 'overlapped' : 'pipe',
					readable: i === 0,
					writable: i !== 0
				});
			} else if (entry === 'ipc') {
				if (sync) throw new errors.ERR_IPC_SYNC_FORK();
				// Ramune has no IPC channel (no fork).
				throw new errors.ERR_FEATURE_UNAVAILABLE_ON_PLATFORM("child_process stdio 'ipc'");
			} else if (entry === 'inherit') {
				result.push({ type: 'inherit', fd: i });
			} else if (typeof entry === 'number' || streamFD(entry) !== undefined) {
				result.push({ type: 'fd', fd: typeof entry === 'number' ? entry : streamFD(entry) });
			} else if (ArrayBuffer.isView(entry) || typeof entry === 'string') {
				if (!sync) throw new errors.ERR_INVALID_SYNC_FORK_INPUT(inspectStdioValue(entry));
				// A direct input entry of a synchronous fork is not a stdio
				// entry in Node's getValidStdio either: it is skipped there.
			} else {
				throw new errors.ERR_INVALID_ARG_VALUE('stdio', entry);
			}
		}
		return { stdio: result };
	}
	function payloadBuffer(id) {
		var u8 = takeBytePayload(id);
		return requireNode('buffer').Buffer.from(u8.buffer, u8.byteOffset, u8.byteLength);
	}
	function storePayloadInput(input) {
		return globalThis.__ramuneUtil.bytePayloadPut(input);
	}

	// internalSpawnSync is the spawnSync of lib/internal/child_process.js:
	// spawn_sync.spawn returns Buffers, the encoding conversion happens here,
	// and a nonzero error becomes ErrnoException with path and spawnargs.
	function internalSpawnSync(options) {
		var nativeStdio = [];
		for (var i = 0; i < options.stdio.length; i++) {
			var entry = options.stdio[i];
			var out = {
				type: entry.type,
				fd: entry.fd || 0,
				readable: !!entry.readable,
				writable: !!entry.writable,
				inputPayload: 0
			};
			if (entry.input != null) out.inputPayload = storePayloadInput(entry.input);
			nativeStdio.push(out);
		}
		var raw = JSON.parse(__go_spawn_process_sync(
			options.file,
			JSON.stringify(options.args || []),
			JSON.stringify({
				cwd: options.cwd || '',
				envPairs: options.envPairs,
				argsAreArgv: true,
				stdio: nativeStdio,
				windowsVerbatimArguments: !!options.windowsVerbatimArguments,
				timeout: options.timeout || 0,
				maxBuffer: options.maxBuffer === Infinity ? -1 : (options.maxBuffer == null ? 1024 * 1024 : options.maxBuffer),
				killSignal: options.killSignal || internalUtil().convertToValidSignal('SIGTERM')
			})
		));
		// Build in the order of SyncProcessRunner's result object: error
		// first when there is one, then status, signal, output and pid.
		var result = {};
		if (raw.error) result.error = raw.error;
		result.status = raw.status;
		result.signal = raw.signal;
		result.output = null;
		result.pid = raw.pid;
		if (raw.outputPayload !== null) {
			result.output = [];
			for (var j = 0; j < raw.outputPayload.length; j++) {
				result.output.push(raw.outputPayload[j] === null ? null : payloadBuffer(raw.outputPayload[j]));
			}
		}
		if (result.output && options.encoding && options.encoding !== 'buffer') {
			for (var k = 0; k < result.output.length; k++) {
				if (!result.output[k]) continue;
				result.output[k] = result.output[k].toString(options.encoding);
			}
		}
		result.stdout = result.output == null ? undefined : result.output[1];
		result.stderr = result.output == null ? undefined : result.output[2];
		if (raw.error) {
			result.error = new (errorModule().ErrnoException)(raw.error, 'spawnSync ' + options.file);
			result.error.path = options.file;
			result.error.spawnargs = (options.args || []).slice(1);
		}
		return result;
	}

	// spawnSync, checkExecSyncError, execFileSync and execSync are Node's
	// lib/child_process.js functions over the synchronous runner above.
	function spawnSyncImpl(file, args, options) {
		options = {
			__proto__: null,
			maxBuffer: 1024 * 1024,
			...normalizeSpawnArguments(file, args, options)
		};
		validateTimeout(options.timeout);
		validateMaxBuffer(options.maxBuffer);
		options.killSignal = sanitizeKillSignal(options.killSignal);
		options.stdio = getValidStdio(options.stdio || 'pipe', true).stdio;
		if (options.input) {
			var stdin = options.stdio[0] = { ...options.stdio[0] };
			stdin.input = options.input;
		}
		for (var i = 0; i < options.stdio.length; i++) {
			var input = options.stdio[i] && options.stdio[i].input;
			if (input != null) {
				var pipe = options.stdio[i] = { ...options.stdio[i] };
				if (ArrayBuffer.isView(input)) {
					pipe.input = input;
				} else if (typeof input === 'string') {
					pipe.input = requireNode('buffer').Buffer.from(input, options.encoding);
				} else {
					throw new (errorModule().codes.ERR_INVALID_ARG_TYPE)('options.stdio[' + i + ']',
						['Buffer', 'TypedArray', 'DataView', 'string'], input);
				}
			}
		}
		return internalSpawnSync(options);
	}
	function checkExecSyncError(ret, args, cmd) {
		var err;
		if (ret.error) {
			err = ret.error;
			Object.assign(err, ret);
		} else if (ret.status !== 0) {
			var msg = 'Command failed: ';
			msg += cmd || (args || []).join(' ');
			if (ret.stderr && ret.stderr.length > 0)
				msg += '\n' + ret.stderr.toString();
			err = errorModule().genericNodeError(msg, ret);
		}
		return err;
	}
	function normalizeExecFileArgs(file, args, options, callback) {
		if (Array.isArray(args)) {
			args = args.slice();
		} else if (args != null && typeof args === 'object') {
			callback = options;
			options = args;
			args = null;
		} else if (typeof args === 'function') {
			callback = args;
			options = null;
			args = null;
		}
		args = args == null ? [] : args;
		if (typeof options === 'function') {
			callback = options;
		} else if (options != null) {
			validators().validateObject(options, 'options');
		}
		options = options == null ? {} : options;
		if (callback != null) validators().validateFunction(callback, 'callback');
		if (options.argv0 != null) {
			validators().validateString(options.argv0, 'options.argv0');
			validateArgumentNullCheck(options.argv0, 'options.argv0');
		}
		return { file: file, args: args, options: options, callback: callback };
	}
	function execFileSyncImpl(file, args, options) {
		var normalized = normalizeExecFileArgs(file, args, options, null);
		file = normalized.file;
		args = normalized.args;
		options = normalized.options;
		var inheritStderr = !options.stdio;
		var ret = spawnSyncImpl(file, args, options);
		if (inheritStderr && ret.stderr) process.stderr.write(ret.stderr);
		var errArgs = [options.argv0 || file];
		for (var i = 0; i < args.length; i++) errArgs.push(args[i]);
		var err = checkExecSyncError(ret, errArgs);
		if (err) throw err;
		return ret.stdout;
	}
	function normalizeExecArgs(command, options, callback) {
		validators().validateString(command, 'command');
		validateArgumentNullCheck(command, 'command');
		if (typeof options === 'function') {
			callback = options;
			options = undefined;
		}
		options = { __proto__: null, ...options };
		options.shell = typeof options.shell === 'string' ? options.shell : true;
		return { file: command, options: options, callback: callback };
	}
	function execSyncImpl(command, options) {
		var opts = normalizeExecArgs(command, options, null);
		var inheritStderr = !opts.options.stdio;
		var ret = spawnSyncImpl(opts.file, opts.options);
		if (inheritStderr && ret.stderr) process.stderr.write(ret.stderr);
		var err = checkExecSyncError(ret, undefined, command);
		if (err) throw err;
		return ret.stdout;
	}

	cp.spawnSync = spawnSyncImpl;
	cp.execSync = execSyncImpl;
	cp.execFileSync = execFileSyncImpl;

	var emittedDEP0190Already = false;
	// normalizeSpawnArguments is Node v26.14.0's lib/child_process.js
	// function. Ramune: the z/OS and permission-model variables do not exist,
	// and the stdio, detached, uid and gid it validates are not implemented by
	// the asynchronous process backend.
	function normalizeSpawnArguments(file, args, options) {
		var validate = validators();
		var errors = errorModule();
		validate.validateString(file, 'file');
		validateArgumentNullCheck(file, 'file');

		if (file.length === 0)
			throw new errors.codes.ERR_INVALID_ARG_VALUE('file', file, 'cannot be empty');

		if (Array.isArray(args)) {
			args = args.slice();
		} else if (args == null) {
			args = [];
		} else if (typeof args !== 'object') {
			throw new errors.codes.ERR_INVALID_ARG_TYPE('args', 'object', args);
		} else {
			options = args;
			args = [];
		}

		validateArgumentsNullCheck(args, 'args');

		if (options === undefined)
			options = {};
		else
			validate.validateObject(options, 'options');

		options = { __proto__: null, ...options };
		var cwd = options.cwd;

		// Validate the cwd, if present.
		if (cwd != null) {
			cwd = requireNode('internal/fs/utils').getValidatedPath(cwd, 'options.cwd');
		}

		// Validate detached, if present.
		if (options.detached != null) {
			validate.validateBoolean(options.detached, 'options.detached');
		}

		// Validate the uid, if present.
		if (options.uid != null) {
			validate.validateInt32(options.uid, 'options.uid');
		}

		// Validate the gid, if present.
		if (options.gid != null) {
			validate.validateInt32(options.gid, 'options.gid');
		}

		// Validate the shell, if present.
		if (options.shell != null &&
			typeof options.shell !== 'boolean' &&
			typeof options.shell !== 'string') {
			throw new errors.codes.ERR_INVALID_ARG_TYPE('options.shell', ['boolean', 'string'], options.shell);
		}

		// Validate argv0, if present.
		if (options.argv0 != null) {
			validate.validateString(options.argv0, 'options.argv0');
			validateArgumentNullCheck(options.argv0, 'options.argv0');
		}

		// Validate windowsHide, if present.
		if (options.windowsHide != null) {
			validate.validateBoolean(options.windowsHide, 'options.windowsHide');
		}

		// Validate windowsVerbatimArguments, if present.
		var windowsVerbatimArguments = options.windowsVerbatimArguments;
		if (windowsVerbatimArguments != null) {
			validate.validateBoolean(windowsVerbatimArguments, 'options.windowsVerbatimArguments');
		}

		if (options.shell) {
			validateArgumentNullCheck(options.shell, 'options.shell');
			if (args.length > 0 && !emittedDEP0190Already) {
				process.emitWarning(
					'Passing args to a child process with shell option true can lead to security ' +
					'vulnerabilities, as the arguments are not escaped, only concatenated.',
					'DeprecationWarning',
					'DEP0190');
				emittedDEP0190Already = true;
			}

			var command = args.length > 0 ? file + ' ' + args.join(' ') : file;
			// Set the shell, switches, and commands.
			if (process.platform === 'win32') {
				if (typeof options.shell === 'string')
					file = options.shell;
				else
					file = process.env.comspec || 'cmd.exe';
				// '/d /s /c' is used only for cmd.exe.
				if (/^(?:.*\\)?cmd(?:\.exe)?$/i.exec(file) !== null) {
					args = ['/d', '/s', '/c', '"' + command + '"'];
					windowsVerbatimArguments = true;
				} else {
					args = ['-c', command];
				}
			} else {
				if (typeof options.shell === 'string')
					file = options.shell;
				else if (process.platform === 'android')
					file = '/system/bin/sh';
				else
					file = '/bin/sh';
				args = ['-c', command];
			}
		}

		if (typeof options.argv0 === 'string') {
			args.unshift(options.argv0);
		} else {
			args.unshift(file);
		}

		// Ramune: spawnEnvPairs is normalizeSpawnArguments' environment pairs
		// (its process_wrap native does not make them itself here); z/OS's
		// variables and the permission model's NODE_OPTIONS do not exist.
		var envPairs = spawnEnvPairs(options);

		return {
			// Make a shallow copy so we don't clobber the user's options object.
			__proto__: null,
			...options,
			args: args,
			cwd: cwd,
			detached: !!options.detached,
			envPairs: envPairs,
			file: file,
			windowsHide: !!options.windowsHide,
			windowsVerbatimArguments: !!windowsVerbatimArguments,
		};
	}

	// A child's stdout or stderr emits Buffers, or strings after
	// setEncoding, a character split between chunks waiting for the rest.
	// Ramune: this is the small EventEmitter stream of the asynchronous
	// backend rather than a net.Socket; destroy closes the Go pipe so a
	// descendant cannot keep the ChildProcess's close event open.
	function childOutput(closeOutput) {
		var out = newEventEmitter();
		out._decoder = null;
		out._closeOutput = closeOutput;
		out._closeScheduled = false;
		out.readable = true;
		out.destroyed = false;
		out.readableEncoding = null;
		out.setEncoding = function(encoding) {
			out._decoder = new (requireNode('string_decoder').StringDecoder)(encoding);
			out.readableEncoding = internalUtil().normalizeEncoding(encoding);
			return out;
		};
		out.destroy = function() {
			if (out.destroyed) return out;
			out.destroyed = true;
			out.readable = false;
			if (out._closeOutput !== null) {
				try { out._closeOutput(); } catch(e) {}
			}
			scheduleChildOutputClose(out);
			return out;
		};
		return out;
	}
	function scheduleChildOutputClose(out) {
		if (out._closeScheduled) return;
		out._closeScheduled = true;
		processNextTick(function() { out.emit('close'); });
	}
	function emitChildOutput(out, u8) {
		if (out.destroyed) return;
		var buf = requireNode('buffer').Buffer.from(u8.buffer, u8.byteOffset, u8.byteLength);
		if (out._decoder === null) { out.emit('data', buf); return; }
		var text = out._decoder.write(buf);
		if (text.length !== 0) out.emit('data', text);
	}
	function endChildOutput(out) {
		if (out.destroyed) return;
		if (out._decoder !== null) {
			var rest = out._decoder.end();
			if (rest.length !== 0) out.emit('data', rest);
		}
		out.emit('end');
		out.destroyed = true;
		out.readable = false;
		scheduleChildOutputClose(out);
	}

	function abortChildProcess(child, killSignal, reason) {
		if (!child)
			return;
		try {
			if (child.kill(killSignal)) {
				child.emit('error', new (errorModule().AbortError)(undefined, { cause: reason }));
			}
		} catch (err) {
			child.emit('error', err);
		}
	}

	var origSpawn = cp.spawn;
	cp.spawn = function spawn(file, args, options) {
		var normalized = normalizeSpawnArguments(file, args, options);
		validateTimeout(normalized.timeout);
		validators().validateAbortSignal(normalized.signal, 'options.signal');
		var killSignal = sanitizeKillSignal(normalized.killSignal);

		var validStdio = getValidStdio(normalized.stdio || 'pipe', false).stdio;
		for (var stdioIndex = 3; stdioIndex < validStdio.length; stdioIndex++) {
			var stdioEntry = validStdio[stdioIndex];
			// The child's stdin, stdout and stderr are the only streams
			// Ramune's ChildProcess has; Node's would be a socket.
			if (stdioEntry.type === 'pipe' || stdioEntry.type === 'overlapped') {
				throw new (errorModule().codes.ERR_FEATURE_UNAVAILABLE_ON_PLATFORM)('child_process stdio pipes past the third');
			}
		}
		var optsJSON = JSON.stringify({
			cwd: normalized.cwd || '',
			envPairs: normalized.envPairs,
			argsAreArgv: true,
			stdio: validStdio,
			windowsVerbatimArguments: normalized.windowsVerbatimArguments
		});

		// The process's number in the runtime, and its process id. The first
		// argument of normalized.args is argv0; the Go backend execs
		// normalized.file and passes the whole vector to it.
		var spawned;
		try {
			spawned = __go_async_spawn(normalized.file, JSON.stringify(normalized.args), optsJSON);
		} catch(e) {
			// The permission policy refuses the command, as Node's
			// permission model does, at once.
			if (String(e).indexOf('PermissionDenied') === 0) throw e;
			// Fall back to deferred sync spawn if the pipes or the process
			// object could not be made, as the earlier backend did.
			if (typeof console !== 'undefined' && console.error) {
				console.error('[ramune] async spawn failed for ' + normalized.file + ': ' + String(e) + ', falling back to sync');
			}
			return origSpawn(file, args, options);
		}
		// A third element is the libuv error of a stdio entry uv_spawn
		// could not give the child (EBADF for a descriptor that is not
		// open), which ChildProcess.prototype.spawn throws.
		if (spawned.length > 2) throw new (errorModule().ErrnoException)(spawned[2], 'spawn');
		var id = spawned[0], pid = spawned[1];

		var child = newEventEmitter();
		child.pid = pid === 0 ? undefined : pid;
		child.killed = false;
		child.exitCode = null;
		child.signalCode = null;
		child.timedOut = false;
		child.spawnfile = normalized.file;
		child.spawnargs = normalized.args.slice();
		child.connected = false;
		var exited = false;

		child.stdin = null;
		child.stdout = null;
		child.stderr = null;
		if (validStdio[0] && (validStdio[0].type === 'pipe' || validStdio[0].type === 'overlapped')) {
			child.stdin = newEventEmitter();
			child.stdin.writable = true;
			child.stdin.destroyed = false;
			child.stdin.write = function(data) {
				try { var B = requireNode('buffer').Buffer; __go_async_spawn_write(id, typeof data === 'string' ? B.from(data) : data); } catch(e) {}
				return true;
			};
			child.stdin.end = function(data) {
				if (data) child.stdin.write(data);
				try { __go_async_spawn_close_stdin(id); } catch(e) {}
			};
			child.stdin.destroy = function() {
				if (child.stdin.destroyed) return child.stdin;
				child.stdin.destroyed = true;
				child.stdin.writable = false;
				try { __go_async_spawn_close_stdin(id); } catch(e) {}
				processNextTick(function() { child.stdin.emit('close'); });
				return child.stdin;
			};
		}
		if (validStdio[1] && (validStdio[1].type === 'pipe' || validStdio[1].type === 'overlapped')) {
			child.stdout = childOutput(function() { __go_async_spawn_close_output(id, 'stdout'); });
			child.stdout.pipe = function(dest) {
				child.stdout.on('data', function(chunk) { dest.write(chunk); });
				child.stdout.on('end', function() { dest.end(); });
				return dest;
			};
		}
		if (validStdio[2] && (validStdio[2].type === 'pipe' || validStdio[2].type === 'overlapped')) {
			child.stderr = childOutput(function() { __go_async_spawn_close_output(id, 'stderr'); });
			child.stderr.pipe = function(dest) {
				child.stderr.on('data', function(chunk) { dest.write(chunk); });
				child.stderr.on('end', function() { dest.end(); });
				return dest;
			};
		}
		child.stdio = [];
		for (var stdioStreamIndex = 0; stdioStreamIndex < validStdio.length; stdioStreamIndex++) {
			child.stdio.push(stdioStreamIndex === 0 ? child.stdin :
				stdioStreamIndex === 1 ? child.stdout :
				stdioStreamIndex === 2 ? child.stderr : null);
		}

		// ChildProcess.prototype.kill (lib/internal/child_process.js): a
		// signal Node knows, sent as uv_process_kill sends it, until the
		// process exits.
		child.kill = function kill(sig) {
			var signal = sig === 0 ? sig :
				internalUtil().convertToValidSignal(sig === undefined ? 'SIGTERM' : sig);
			if (!exited) {
				var err = __go_async_spawn_kill(id, signal);
				if (err === 0) {
					/* Success. */
					child.killed = true;
					return true;
				}
				var errors = errorModule();
				if (err === uvErrorNumber('ESRCH')) {
					/* Already dead. */
				} else if (err === uvErrorNumber('EINVAL') || err === uvErrorNumber('ENOSYS')) {
					/* The underlying platform doesn't support this signal. */
					throw new errors.ErrnoException(err, 'kill');
				} else {
					/* Other error, almost certainly EPERM. */
					child.emit('error', new errors.ErrnoException(err, 'kill'));
				}
			}
			/* Kill didn't succeed. */
			return false;
		};
		child.ref = function() {};
		child.unref = function() {};

		// Register in process registry for event delivery. spawnfile and
		// spawnargs make the ErrnoException of a spawn that failed.
		__activeProcesses[String(id)] = {
			child: child,
			file: normalized.file,
			spawnargs: normalized.args,
			onExit: function() {
				exited = true;
				if (child.stdin) child.stdin.destroy();
			}
		};

		// A process that started emits spawn in the next tick, after the
		// caller has had the ChildProcess.
		if (pid !== 0) {
			processNextTick(function() { child.emit('spawn'); });
		}

		if (normalized.timeout > 0) {
			var timeoutId = setTimeout(function() {
				if (timeoutId) {
					try {
						// The child may have exited already, with a descendant keeping
						// its stdio open: kill() reports whether the signal was sent.
						child.timedOut = child.kill(killSignal);
					} catch (err) {
						child.emit('error', err);
					}
					timeoutId = null;
				}
			}, normalized.timeout);

			// 'close' always fires after 'exit', or after 'error' on a spawn failure.
			child.once('close', function() {
				if (timeoutId) {
					clearTimeout(timeoutId);
					timeoutId = null;
				}
			});
		}

		if (normalized.signal) {
			var signal = normalized.signal;
			var onAbortListener = function() {
				abortChildProcess(child, killSignal, signal.reason);
			};
			if (signal.aborted) {
				processNextTick(onAbortListener);
			} else {
				var disposable = requireNode('internal/events/abort_listener').addAbortListener(signal, onAbortListener);
				child.once('exit', function() { disposable[Symbol.dispose](); });
			}
		}

		return child;
	};

	// Registry of active child processes by their number: each child, the
	// file and argv for a spawn error, and what marks it as exited.
	var __activeProcesses = {};

	// Called by Go during event loop tick to deliver events.
	globalThis.__processDeliverEvents = function(eventsMap) {
		var keys = Object.keys(eventsMap);
		for (var p = 0; p < keys.length; p++) {
			var key = keys[p];
			var entry = __activeProcesses[key];
			var child = entry && entry.child;
			var events = eventsMap[key];
			if (!child) {
				for (var d = 0; d < events.length; d++) if (events[d].PayloadID) takeBytePayload(events[d].PayloadID);
				continue;
			}
			for (var i = 0; i < events.length; i++) {
				var ev = events[i];
				if (ev.Kind === 'stdout') {
					if (child.stdout) emitChildOutput(child.stdout, takeBytePayload(ev.PayloadID)); else takeBytePayload(ev.PayloadID);
				} else if (ev.Kind === 'stderr') {
					if (child.stderr) emitChildOutput(child.stderr, takeBytePayload(ev.PayloadID)); else takeBytePayload(ev.PayloadID);
				} else if (ev.Kind === 'exit') {
					// The process's onexit (lib/internal/child_process.js):
					// the signal that ended it, or its exit code.
					if (ev.Signal) {
						child.signalCode = ev.Signal;
					} else {
						child.exitCode = ev.Code;
					}
					entry.onExit();
					child.emit('exit', child.exitCode, child.signalCode);
				} else if (ev.Kind === 'close') {
					if (child.stdout) endChildOutput(child.stdout);
					if (child.stderr) endChildOutput(child.stderr);
					child.emit('close', child.exitCode, child.signalCode);
					delete __activeProcesses[key];
				} else if (ev.Kind === 'error') {
					// A spawn error is onexit of a negative libuv error: no
					// 'exit', and 'close' reports the error as its code.
					child.exitCode = ev.Code;
					entry.onExit();
					var err = new (errorModule().ErrnoException)(ev.Errno, 'spawn ' + entry.file);
					err.path = entry.file;
					err.spawnargs = entry.spawnargs.slice(1);
					child.emit('error', err);
				}
			}
		}
	};
})();
`)
}
