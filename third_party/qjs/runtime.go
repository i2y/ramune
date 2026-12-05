package qjs

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	wsp1 "github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

//go:embed qjs.wasm
var wasmBytes []byte

// wasmBytesHash is the hash of the embedded qjs.wasm. Hashing its 1.3 MB costs
// about a millisecond, so it is computed once instead of on every New.
var wasmBytesHash = sync.OnceValue(func() uint64 { return hashBytes(wasmBytes) })

// sharedEngine is a wazero Runtime hosting every QuickJS instance created with
// the same wasm bytes and runtime-level options, each instance an anonymous
// module of one CompiledModule. A CompiledModule only works in the wazero
// Runtime that compiled it (since wazero v1.12, imports are matched by
// per-Runtime type IDs), and one shared Runtime also saves decoding and
// validating qjs.wasm again for every instance.
type sharedEngine struct {
	wrt      wazero.Runtime
	compiled wazero.CompiledModule
}

type engineKey struct {
	wasmHash           uint64
	closeOnContextDone bool
	cacheDir           string
}

var (
	enginesMu sync.Mutex
	engines   = map[engineKey]*sharedEngine{}
	caches    = map[string]wazero.CompilationCache{} // by CacheDir, "" = in-memory

	// moduleProxies maps the module of each instance in a shared engine to its
	// Runtime's proxy, for the engine's single env.jsFunctionProxy import.
	moduleProxies sync.Map // api.Module -> JsFunctionProxy
)

// Runtime wraps a QuickJS WebAssembly runtime with memory management.
type Runtime struct {
	wrt      wazero.Runtime
	ownsWrt  bool // wrt belongs to this Runtime rather than a shared engine
	module   api.Module
	malloc   api.Function
	free     api.Function
	mem      *Mem
	option   Option
	handle   *Handle
	context  *Context
	registry *ProxyRegistry
}

// runtimeConfig returns the wazero configuration for option. Runtimes share
// one compilation cache per cache directory unless the build cache is
// disabled. enginesMu must be held.
func runtimeConfig(option Option) (wazero.RuntimeConfig, error) {
	config := wazero.NewRuntimeConfig().WithCloseOnContextDone(option.CloseOnContextDone)
	if option.DisableBuildCache {
		return config, nil
	}

	cache, ok := caches[option.CacheDir]
	if !ok {
		if option.CacheDir == "" {
			cache = wazero.NewCompilationCache()
		} else {
			var err error
			if cache, err = wazero.NewCompilationCacheWithDir(option.CacheDir); err != nil {
				return nil, fmt.Errorf("failed to create compilation cache with dir %s: %w", option.CacheDir, err)
			}
		}
		caches[option.CacheDir] = cache
	}

	return config.WithCompilationCache(cache), nil
}

// instantiateHostModules adds the imports of qjs.wasm to wrt: WASI and
// env.jsFunctionProxy.
func instantiateHostModules(ctx context.Context, wrt wazero.Runtime, proxy any) error {
	if _, err := wsp1.Instantiate(ctx, wrt); err != nil {
		return fmt.Errorf("failed to instantiate WASI: %w", err)
	}

	if _, err := wrt.NewHostModuleBuilder("env").
		NewFunctionBuilder().
		WithFunc(proxy).
		Export("jsFunctionProxy").
		Instantiate(ctx); err != nil {
		return fmt.Errorf("failed to setup host module: %w", err)
	}

	return nil
}

// dispatchProxy is the env.jsFunctionProxy of shared engines. It forwards
// each call to the proxy of the Runtime whose module made it.
func dispatchProxy(
	ctx context.Context,
	module api.Module,
	jsCtx uint32,
	thisVal uint64,
	argc uint32,
	argv uint32,
) uint64 {
	proxy, ok := moduleProxies.Load(module)
	if !ok {
		panic(errors.New("jsFunctionProxy called from a module without a QJS runtime"))
	}

	return proxy.(JsFunctionProxy)(ctx, module, jsCtx, thisVal, argc, argv)
}

// getSharedEngine returns the engine for wasm and option, compiling the module
// the first time.
func getSharedEngine(option Option, wasm []byte, wasmHash uint64) (*sharedEngine, error) {
	key := engineKey{
		wasmHash:           wasmHash,
		closeOnContextDone: option.CloseOnContextDone,
		cacheDir:           option.CacheDir,
	}

	enginesMu.Lock()
	defer enginesMu.Unlock()

	if engine, ok := engines[key]; ok {
		return engine, nil
	}

	config, err := runtimeConfig(option)
	if err != nil {
		return nil, err
	}

	// The engine outlives the New call that creates it, so it must not hold
	// on to that call's context.
	ctx := context.Background()
	wrt := wazero.NewRuntimeWithConfig(ctx, config)

	if err := instantiateHostModules(ctx, wrt, dispatchProxy); err != nil {
		_ = wrt.Close(ctx)
		return nil, err
	}

	compiled, err := wrt.CompileModule(ctx, wasm)
	if err != nil {
		_ = wrt.Close(ctx)
		return nil, fmt.Errorf("failed to compile qjs module: %w", err)
	}

	engine := &sharedEngine{wrt: wrt, compiled: compiled}
	engines[key] = engine

	return engine, nil
}

// New creates a QuickJS runtime with optional configuration.
func New(options ...Option) (runtime *Runtime, err error) {
	defer func() {
		rerr := AnyToError(recover())
		if rerr != nil {
			if runtime != nil {
				runtime.closeWasm()
			}
			runtime = nil
			err = fmt.Errorf("failed to create QJS runtime: %w", rerr)
		}
	}()

	proxyRegistry := NewProxyRegistry()

	option, err := getRuntimeOption(proxyRegistry, options...)
	if err != nil {
		return nil, fmt.Errorf("failed to get runtime options: %w", err)
	}

	runtime = &Runtime{
		option:   option,
		context:  &Context{Context: option.Context},
		registry: proxyRegistry,
	}

	if err := runtime.instantiate(); err != nil {
		runtime.closeWasm()
		return nil, err
	}

	runtime.initializeRuntime()

	return runtime, nil
}

// instantiate creates the Runtime's module instance. It goes into the shared
// engine for its wasm bytes and options, or into a wazero Runtime of its own
// when the proxy has a custom signature or the build cache is disabled.
func (r *Runtime) instantiate() (err error) {
	option := r.option

	wasm := wasmBytes
	if len(option.QuickJSWasmBytes) > 0 {
		wasm = option.QuickJSWasmBytes
	}

	fsConfig := wazero.NewFSConfig()
	if !option.DisableFS {
		fsConfig = fsConfig.WithDirMount(option.CWD, "/")
	}

	moduleConfig := wazero.NewModuleConfig().
		WithName(""). // anonymous: one CompiledModule, many instances per Runtime
		WithStartFunctions(option.StartFunctionName).
		WithSysWalltime().
		WithSysNanotime().
		WithSysNanosleep().
		WithFSConfig(fsConfig).
		WithStdout(option.Stdout).
		WithStderr(option.Stderr)

	if proxy, ok := option.ProxyFunction.(JsFunctionProxy); ok && !option.DisableBuildCache {
		wasmHash := wasmBytesHash()
		if len(option.QuickJSWasmBytes) > 0 {
			wasmHash = hashBytes(wasm)
		}

		engine, err := getSharedEngine(option, wasm, wasmHash)
		if err != nil {
			return fmt.Errorf("failed to create global compiled module: %w", err)
		}

		r.wrt = engine.wrt
		if r.module, err = engine.wrt.InstantiateModule(option.Context, engine.compiled, moduleConfig); err != nil {
			return fmt.Errorf("failed to instantiate module: %w", err)
		}
		moduleProxies.Store(r.module, proxy)

		return nil
	}

	enginesMu.Lock()
	config, err := runtimeConfig(option)
	enginesMu.Unlock()
	if err != nil {
		return fmt.Errorf("failed to create global compiled module: %w", err)
	}

	r.wrt = wazero.NewRuntimeWithConfig(option.Context, config)
	r.ownsWrt = true

	if err := instantiateHostModules(option.Context, r.wrt, option.ProxyFunction); err != nil {
		return err
	}

	compiled, err := r.wrt.CompileModule(option.Context, wasm)
	if err != nil {
		return fmt.Errorf("failed to create global compiled module: failed to compile qjs module: %w", err)
	}

	if r.module, err = r.wrt.InstantiateModule(option.Context, compiled, moduleConfig); err != nil {
		return fmt.Errorf("failed to instantiate module: %w", err)
	}

	return nil
}

// closeWasm closes the module instance and, if the Runtime has a wazero
// Runtime of its own, that Runtime with its host modules and compiled code.
func (r *Runtime) closeWasm() {
	if r.module != nil {
		moduleProxies.Delete(r.module)
		_ = r.module.Close(r.option.Context)
		r.module = nil
	}

	if r.ownsWrt && r.wrt != nil {
		_ = r.wrt.Close(r.option.Context)
	}

	r.wrt = nil
}

func (r *Runtime) Raw() uint64 {
	return r.handle.raw
}

// FreeQJSRuntime frees the QJS runtime.
func (r *Runtime) FreeQJSRuntime() {
	defer func() {
		err := AnyToError(recover())
		if err != nil {
			panic(fmt.Errorf("failed to free QJS runtime: %w", err))
		}
	}()

	r.Call("QJS_Free", r.handle.raw)
}

// Mem returns the WebAssembly memory interface for this runtime.
func (r *Runtime) Mem() *Mem {
	return r.mem
}

// String returns a string representation of the runtime.
func (r *Runtime) String() string {
	return fmt.Sprintf("QJSRuntime: %p", r)
}

// Close cleanly shuts down the runtime and frees all associated resources.
func (r *Runtime) Close() {
	if r == nil {
		return
	}

	// Free QJS runtime handle
	if r.handle != nil {
		r.FreeQJSRuntime()
		r.handle = nil
	}

	// Close the WASM module, and the wazero Runtime if it is this Runtime's own
	r.closeWasm()

	// Clear references
	if r.context != nil {
		r.context = nil
	}

	if r.registry != nil {
		r.registry.Clear()
		r.registry = nil
	}

	// Clear function references
	r.malloc = nil
	r.free = nil
	r.mem = nil
}

// Load executes a JavaScript file in the runtime's context.
func (r *Runtime) Load(file string, flags ...EvalOptionFunc) (*Value, error) {
	return r.context.Load(file, flags...)
}

// Eval executes JavaScript code in the runtime's context.
func (r *Runtime) Eval(file string, flags ...EvalOptionFunc) (*Value, error) {
	return r.context.Eval(file, flags...)
}

// Compile compiles JavaScript code to bytecode without executing it.
func (r *Runtime) Compile(file string, flags ...EvalOptionFunc) ([]byte, error) {
	return r.context.Compile(file, flags...)
}

// Context returns the JavaScript execution context for this runtime.
func (r *Runtime) Context() *Context {
	return r.context
}

// Call invokes a WebAssembly function by name with the given arguments.
func (r *Runtime) Call(name string, args ...uint64) *Handle {
	return NewHandle(r, r.call(name, args...))
}

// CallUnPack calls a WebAssembly function and unpacks the returned pointer.
func (r *Runtime) CallUnPack(name string, args ...uint64) (uint32, uint32) {
	return r.mem.UnpackPtr(r.Call(name, args...).raw)
}

// Malloc allocates memory in the WebAssembly linear memory and return a pointer to it.
func (r *Runtime) Malloc(size uint64) uint64 {
	ptrs, err := r.malloc.Call(r.context, size)
	if err != nil {
		panic(fmt.Errorf("failed to allocate memory: %w", err))
	}

	return ptrs[0]
}

// FreeHandle releases memory allocated in WebAssembly linear memory.
func (r *Runtime) FreeHandle(ptr uint64) {
	if _, err := r.free.Call(r.context, ptr); err != nil {
		panic(fmt.Errorf("failed to free memory: %w", err))
	}
}

// FreeJsValue frees a JavaScript value in the QuickJS runtime.
func (r *Runtime) FreeJsValue(val uint64) {
	r.Call("QJS_FreeValue", r.context.Raw(), val)
}

// NewBytesHandle creates a handle for byte data in WebAssembly memory.
func (r *Runtime) NewBytesHandle(b []byte) *Handle {
	if len(b) == 0 {
		return nil
	}

	ptr := r.Malloc(uint64(len(b)))
	r.mem.MustWrite(uint32(ptr), b)

	return NewHandle(r, ptr)
}

// NewStringHandle creates a handle for string data with null termination.
func (r *Runtime) NewStringHandle(v string) *Handle {
	// Allocate len+1 for null terminator
	ptr := r.Malloc(uint64(len(v) + 1))

	// Write string data
	r.mem.MustWrite(uint32(ptr), []byte(v))
	// Add null terminator
	r.mem.MustWrite(uint32(ptr)+uint32(len(v)), []byte{0})

	return NewHandle(r, ptr)
}

// initializeRuntime sets up the runtime components after module instantiation.
func (r *Runtime) initializeRuntime() {
	r.malloc = r.module.ExportedFunction("malloc")
	r.free = r.module.ExportedFunction("free")
	r.mem = &Mem{mem: r.module.Memory()}
	r.handle = r.Call(
		"New_QJS",
		uint64(r.option.MemoryLimit),
		uint64(r.option.MaxStackSize),
		uint64(r.option.MaxExecutionTime),
		uint64(r.option.GCThreshold),
	)

	r.context.handle = r.Call("QJS_GetContext", r.handle.raw)
	r.context.runtime = r
}

func (r *Runtime) call(name string, args ...uint64) uint64 {
	fn := r.module.ExportedFunction(name)
	if fn == nil {
		panic(fmt.Errorf("WASM function %s not found", name))
	}

	results, err := fn.Call(r.context, args...)
	if err != nil {
		stack := debug.Stack()
		panic(fmt.Errorf("failed to call %s: %w\nstack: %s", name, err, stack))
	}

	if len(results) == 0 {
		return 0
	}

	return results[0]
}

// Pool manages a collection of reusable QuickJS runtimes.
type Pool struct {
	pools      chan *Runtime
	size       int
	option     Option
	setupFuncs []func(*Runtime) error
	mu         sync.Mutex
}

// NewPool creates a new runtime pool with the specified size and configuration.
func NewPool(size int, option Option, setupFuncs ...func(*Runtime) error) *Pool {
	if size <= 0 {
		panic("pool size must be greater than 0")
	}

	p := &Pool{
		pools:      make(chan *Runtime, size),
		size:       size,
		option:     option,
		setupFuncs: setupFuncs,
	}

	return p
}

// Get returns a runtime from the pool or creates a new one if the pool is empty.
// The caller must call Put() to return the runtime when finished.
func (p *Pool) Get() (*Runtime, error) {
	if p == nil {
		return nil, errors.New("pool is nil")
	}

	// Try to get from pool first
	select {
	case rt := <-p.pools:
		return p.prepareRuntimeForUse(rt), nil
	// Pool is empty, need to create new runtime
	default:
	}

	// Double-check with lock to avoid race conditions
	p.mu.Lock()
	defer p.mu.Unlock()

	select {
	case rt := <-p.pools:
		return p.prepareRuntimeForUse(rt), nil
	default:
		return p.createNewRuntime()
	}
}

// Put returns the runtime back to the pool for reuse.
// If the pool is full, the runtime is closed to prevent resource leaks.
func (p *Pool) Put(rt *Runtime) {
	if rt == nil {
		return
	}

	// Update stack top before returning to pool
	if rt.handle != nil {
		rt.Call("QJS_UpdateStackTop", rt.handle.raw)
	}

	select {
	case p.pools <- rt:
		// Successfully returned to pool
	default:
		// Pool is full, close the runtime
		rt.Close()
	}
}

// prepareRuntimeForUse prepares a pooled runtime for use.
func (p *Pool) prepareRuntimeForUse(rt *Runtime) *Runtime {
	if rt != nil && rt.handle != nil {
		rt.Call("QJS_UpdateStackTop", rt.handle.raw)
	}

	return rt
}

// createNewRuntime creates a new runtime with setup functions applied.
func (p *Pool) createNewRuntime() (*Runtime, error) {
	rt, err := New(p.option)
	if err != nil {
		return nil, fmt.Errorf("failed to create new runtime: %w", err)
	}

	// Apply setup functions
	for i, setupFunc := range p.setupFuncs {
		err := setupFunc(rt)
		if err != nil {
			rt.Close()

			return nil, fmt.Errorf("setup function %d failed: %w", i, err)
		}
	}

	return rt, nil
}
