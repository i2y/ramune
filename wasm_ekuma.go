//go:build !jsc

package ramune

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sync"

	"github.com/hajimehoshi/ekuma"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
)

const wasmPageSize = 65536

// wasmRuntimeConfig centralizes the wazero engine configuration. Ekuma is the
// portable backend, so the interpreter is used even where wazero's compiler is
// available; a future option can select another mode here.
func wasmRuntimeConfig() wazero.RuntimeConfig {
	return wazero.NewRuntimeConfigInterpreter().
		WithCustomSections(true).
		WithCloseOnContextDone(true).
		WithCoreFeatures(api.CoreFeaturesV2 |
			experimental.CoreFeaturesExceptionHandling |
			experimental.CoreFeaturesTailCall |
			experimental.CoreFeaturesExtendedConst |
			experimental.CoreFeaturesTypedFunctionReferences)
}

type wasmModuleState struct {
	id       uint64
	bytes    []byte
	info     *wasmModuleInfo
	compiled wazero.CompiledModule
}

type wasmInstanceState struct {
	id          uint64
	module      *wasmModuleState
	mod         api.Module
	name        string
	importFuncs map[uint32]*wasmFuncState
	importMems  map[uint32]*wasmMemoryState
	importTabs  map[uint32]*wasmTableState
	importGlobs map[uint32]*wasmGlobalState
}

type wasmMemoryState struct {
	id         uint64
	mem        api.Memory
	owner      string
	exportName string
	min, max   uint64
	hasMax     bool
	buffer     ekuma.Value
	bufferLen  uint64
}

type wasmTableState struct {
	id         uint64
	elem       byte
	min, max   uint64
	hasMax     bool
	owner      string
	exportName string
	mod        api.Module
	index      uint32
	access     api.Module
	shadow     map[uint64]uint64
}

type wasmGlobalState struct {
	id         uint64
	global     api.Global
	typeOf     byte
	mutable    bool
	owner      string
	exportName string
}

type wasmFuncState struct {
	id         uint64
	params     []byte
	results    []byte
	fn         api.Function
	index      uint32
	owner      string
	exportName string
	js         ekuma.Value // for a host function implemented by JavaScript, the conversion wrapper
	host       bool
	raw        uint64
	hasRaw     bool
}

type wasmCompileEvent struct {
	promise  *ekuma.PromiseResolver
	bytes    []byte
	info     *wasmModuleInfo
	compiled wazero.CompiledModule
	err      error
}

// wasmManager hands the results of asynchronous compilations, which run on
// goroutines of their own, to the engine goroutine in the event loop's tick.
func (m *wasmManager) ProcessEvents(r *Runtime) { m.processEvents(r) }
func (m *wasmManager) HasActive() bool          { return m.hasActive() }
func (m *wasmManager) Close()                   {}

type wasmManager struct {
	r             *Runtime
	mu            sync.Mutex
	pending       int // compilations started and not yet delivered
	compileEvents []wasmCompileEvent
}

func (m *wasmManager) hasActive() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pending > 0 || len(m.compileEvents) != 0
}

func (m *wasmManager) queueCompile(ev wasmCompileEvent) {
	m.mu.Lock()
	m.compileEvents = append(m.compileEvents, ev)
	m.mu.Unlock()
	m.r.Wake()
}

func (m *wasmManager) processEvents(r *Runtime) {
	m.mu.Lock()
	compileEvents := append([]wasmCompileEvent(nil), m.compileEvents...)
	m.compileEvents = m.compileEvents[:0]
	m.mu.Unlock()
	if len(compileEvents) == 0 {
		return
	}
	ctx, leave := r.entry()
	defer leave()
	for _, ev := range compileEvents {
		if ev.err != nil {
			_ = ev.promise.Reject(ctx, r.wasmErrorValue(wasmErrorKindOf(ev.err), ev.err.Error()))
		} else {
			mod := r.ensureWasmState().addModule(ev.bytes, ev.info, ev.compiled)
			if v, err := r.wasmFactoryValue("module", mod.id); err != nil {
				_ = ev.promise.Reject(ctx, r.wasmErrorValue("runtime", err.Error()))
			} else {
				_ = ev.promise.Resolve(ctx, v)
			}
		}
		m.mu.Lock()
		m.pending--
		m.mu.Unlock()
	}
}

type wasmState struct {
	r  *Runtime
	wz wazero.Runtime
	mu sync.Mutex // serializes wazero use with asynchronous compilation

	next       uint64
	modules    map[uint64]*wasmModuleState
	instances  map[uint64]*wasmInstanceState
	memories   map[uint64]*wasmMemoryState
	tables     map[uint64]*wasmTableState
	globals    map[uint64]*wasmGlobalState
	funcs      map[uint64]*wasmFuncState
	funcIDs    map[string]uint64
	rawFuncs   map[uint64]uint64
	externs    map[uint64]ekuma.Value
	nextExtern uint64

	prepares map[uint64]map[uint32]any

	pendingException     ekuma.Value
	havePendingException bool
}

type wasmLinkError struct{ msg string }

func (e *wasmLinkError) Error() string { return e.msg }

type wasmCompileError struct{ msg string }

func (e *wasmCompileError) Error() string { return e.msg }

type wasmRuntimeError struct{ msg string }

func (e *wasmRuntimeError) Error() string { return e.msg }

type wasmRangeError struct{ msg string }

func (e *wasmRangeError) Error() string { return e.msg }

type wasmTypeError struct{ msg string }

func (e *wasmTypeError) Error() string { return e.msg }

func wasmErrorKindOf(err error) string {
	var c *wasmCompileError
	var l *wasmLinkError
	var rr *wasmRuntimeError
	var ra *wasmRangeError
	var t *wasmTypeError
	switch {
	case errors.As(err, &c):
		return "compile"
	case errors.As(err, &l):
		return "link"
	case errors.As(err, &rr):
		return "runtime"
	case errors.As(err, &ra):
		return "range"
	case errors.As(err, &t):
		return "type"
	}
	return "runtime"
}

func (r *Runtime) wasmResult(v any, err error) []any {
	if err == nil {
		return []any{0, v}
	}
	return []any{1, wasmErrorKindOf(err), err.Error()}
}

func (r *Runtime) wasmErrorValue(kind, message string) ekuma.Value {
	ctx := context.Background()
	constructors, err := r.vm.Global().Get(ctx, "__wasmErrors")
	if err == nil {
		if c, err := constructors.Get(ctx, kind); err == nil {
			if v, err := c.New(ctx, message); err == nil {
				return v
			}
		}
	}
	return r.vm.ValueOf(message)
}

// wasmInterrupted reports whether err is wazero's report that the context of
// a call ended. The host functions throw such an error unchanged, so that it
// reaches Go through ScriptError.Unwrap and errors.Is matches the context's
// error, as it does when the same context stops JavaScript.
func wasmInterrupted(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func (r *Runtime) wasmFactoryValue(kind string, id uint64) (ekuma.Value, error) {
	return r.evaluate(fmt.Sprintf("globalThis.__wasmMake(%q,%d)", kind, id))
}

func (r *Runtime) ensureWasmState() *wasmState {
	if r.wasm == nil {
		r.wasm = &wasmState{
			r:          r,
			next:       1,
			modules:    map[uint64]*wasmModuleState{},
			instances:  map[uint64]*wasmInstanceState{},
			memories:   map[uint64]*wasmMemoryState{},
			tables:     map[uint64]*wasmTableState{},
			globals:    map[uint64]*wasmGlobalState{},
			funcs:      map[uint64]*wasmFuncState{},
			funcIDs:    map[string]uint64{},
			rawFuncs:   map[uint64]uint64{},
			externs:    map[uint64]ekuma.Value{},
			nextExtern: 1,
			prepares:   map[uint64]map[uint32]any{},
		}
	}
	return r.wasm
}

func (s *wasmState) ensureRuntime() (wazero.Runtime, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wz != nil {
		return s.wz, nil
	}
	if s.r.closed.Load() {
		return nil, ErrAlreadyClosed
	}
	s.wz = wazero.NewRuntimeWithConfig(context.Background(), wasmRuntimeConfig())
	return s.wz, nil
}

func (s *wasmState) close() {
	s.mu.Lock()
	wz := s.wz
	s.wz = nil
	s.mu.Unlock()
	if wz != nil {
		_ = wz.Close(context.Background())
	}
}

func (s *wasmState) alloc() uint64 {
	s.next++
	return s.next - 1
}

func wasmBytes(r *Runtime, v ekuma.Value) ([]byte, error) {
	b, err := r.bytesOf(v)
	if err != nil {
		return nil, &wasmTypeError{msg: "bytes is not a BufferSource"}
	}
	return b, nil
}

// compileModuleBytes parses and compiles the bytes of a module. It is safe on
// any goroutine: asynchronous compilation runs it on one of its own.
func (s *wasmState) compileModuleBytes(ctx context.Context, bytes []byte) (*wasmModuleInfo, wazero.CompiledModule, error) {
	info, err := parseWasmModule(bytes)
	if err != nil {
		return nil, nil, &wasmCompileError{msg: err.Error()}
	}
	wz, err := s.ensureRuntime()
	if err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	compiled, err := wz.CompileModule(ctx, stripWasmCustomSections(bytes))
	s.mu.Unlock()
	if err != nil {
		return nil, nil, &wasmCompileError{msg: err.Error()}
	}
	return info, compiled, nil
}

// addModule records a compiled module, whose bytes it keeps for
// Module.customSections. It runs on the engine goroutine.
func (s *wasmState) addModule(bytes []byte, info *wasmModuleInfo, compiled wazero.CompiledModule) *wasmModuleState {
	m := &wasmModuleState{id: s.alloc(), bytes: bytes, info: info, compiled: compiled}
	s.modules[m.id] = m
	return m
}

func wasmParseAndCompile(s *wasmState, bytes []byte, ctx context.Context) (*wasmModuleState, error) {
	info, compiled, err := s.compileModuleBytes(ctx, bytes)
	if err != nil {
		return nil, err
	}
	return s.addModule(append([]byte(nil), bytes...), info, compiled), nil
}

func (r *Runtime) wasmCompileSync(bytes []byte) (uint64, error) {
	s := r.ensureWasmState()
	ctx, leave := wasmInvokeContext(r)
	m, err := wasmParseAndCompile(s, bytes, ctx)
	leave()
	if err != nil {
		return 0, err
	}
	return m.id, nil
}

func wasmTypeIndexOfFunction(info *wasmModuleInfo, index uint32) (uint32, bool) {
	var imported uint32
	for _, imp := range info.Imports {
		if imp.Kind == wasmKindFunc {
			if index == imported {
				return imp.TypeIndex, true
			}
			imported++
		}
	}
	defined := index - imported
	if int(defined) < len(info.FunctionTypes) {
		return info.FunctionTypes[defined], true
	}
	return 0, false
}

func wasmTypeOfFunction(info *wasmModuleInfo, index uint32) (wasmFuncType, bool) {
	ti, ok := wasmTypeIndexOfFunction(info, index)
	if !ok || int(ti) >= len(info.Types) {
		return wasmFuncType{}, false
	}
	return info.Types[ti], true
}

func wasmCounts(info *wasmModuleInfo) (funcs, tables, mems, globals uint32) {
	for _, imp := range info.Imports {
		switch imp.Kind {
		case wasmKindFunc:
			funcs++
		case wasmKindTable:
			tables++
		case wasmKindMemory:
			mems++
		case wasmKindGlobal:
			globals++
		}
	}
	return
}

func (s *wasmState) externHandle(v ekuma.Value) uint64 {
	if v.IsNull() {
		return 0
	}
	for id, x := range s.externs {
		if x.Equal(v) {
			return id
		}
	}
	id := s.nextExtern
	s.nextExtern++
	s.externs[id] = v
	return id
}

func (s *wasmState) externValue(h uint64) ekuma.Value {
	if h == 0 {
		return ekuma.Null()
	}
	if v, ok := s.externs[h]; ok {
		return v
	}
	return ekuma.Null()
}

func (s *wasmState) encodeInput(v ekuma.Value, typ byte) (uint64, error) {
	if typ == wasmFuncRef && v.IsNull() {
		return 0, nil
	}
	switch typ {
	case wasmI32:
		return uint64(uint32(int32(v.Float()))), nil
	case wasmI64:
		return uint64(v.BigInt().Int64()), nil
	case wasmF32:
		return uint64(math.Float32bits(float32(v.Float()))), nil
	case wasmF64:
		return math.Float64bits(v.Float()), nil
	case wasmExternRef:
		return s.externHandle(v), nil
	case wasmFuncRef:
		// The JavaScript layer passes a canonical exported-function marker as
		// an object whose "id" property is internal. Values that cannot be
		// represented are rejected before the host call.
		idv, err := v.Get(context.Background(), "id")
		if err == nil && idv.Type() == ekuma.TypeNumber {
			if fs, ok := s.funcs[uint64(idv.Int())]; ok {
				if err := s.ensureFuncRaw(fs); err == nil {
					return fs.raw, nil
				}
			}
		}
		return 0, &wasmTypeError{msg: "funcref value cannot be represented by wazero"}
	default:
		return 0, &wasmTypeError{msg: "v128 values cannot cross the JavaScript boundary"}
	}
}

func (s *wasmState) decodeOutput(x uint64, typ byte) ekuma.Value {
	switch typ {
	case wasmI32:
		return s.r.vm.ValueOf(int32(x))
	case wasmI64:
		i := new(big.Int).SetUint64(x)
		if x&(1<<63) != 0 {
			i.Sub(i, new(big.Int).Lsh(big.NewInt(1), 64))
		}
		return s.r.vm.ValueOf(i)
	case wasmF32:
		return s.r.vm.ValueOf(math.Float32frombits(uint32(x)))
	case wasmF64:
		return s.r.vm.ValueOf(math.Float64frombits(x))
	case wasmExternRef:
		return s.externValue(x)
	case wasmFuncRef:
		if x == 0 {
			return ekuma.Null()
		}
		if id, ok := s.rawFuncs[x]; ok {
			if fs := s.funcs[id]; fs != nil {
				if v, err := s.r.wasmFactoryValue("function", fs.id); err == nil {
					return v
				}
			}
		}
		// wazero gives no public way to turn an opaque funcref back into an
		// api.Function. Keep the identity opaque and let the JavaScript layer
		// produce the best object it can for a known table lookup; unknown raw
		// references are exposed as null rather than fabricated.
		return ekuma.Null()
	}
	return ekuma.Undefined()
}

func (s *wasmState) ensureFuncRaw(fs *wasmFuncState) error {
	if fs.hasRaw {
		return nil
	}
	if fs.owner == "" {
		return errors.New("function has no importable export")
	}
	wz, err := s.ensureRuntime()
	if err != nil {
		return err
	}
	// A probe module imports the function, initializes a table with it and
	// reads that entry back. This is the only public wazero API surface that
	// exposes the opaque reference value needed when the function crosses a
	// funcref parameter or table boundary.
	exact := wasmFuncType{Params: append([]byte(nil), fs.params...), Results: append([]byte(nil), fs.results...)}
	bin := encodeWasmModule(func(e *wasmEncoder) {
		encodeTypes(e, []wasmFuncType{exact, {Results: []byte{wasmFuncRef}}})
		encodeImports(e, []wasmImport{{Module: fs.owner, Name: fs.exportName, Kind: wasmKindFunc, TypeIndex: 0}})
		encodeFunctionSection(e, []uint32{1})
		encodeTableSection(e, []wasmTableType{{Element: wasmFuncRef, Limits: wasmLimits{Min: 1, Max: 1, HasMax: true}}})
		encodeExports(e, []wasmExport{{Name: "raw", Kind: wasmKindFunc, Index: 1}})
		encodeDeclarativeActiveFuncrefElement(e)
		encodeCodeSection(e, [][]byte{encodeAccessorBody(0x41, 0, 0x25, 0)})
	})
	probeName := fmt.Sprintf("__ramune_wasm_probe_%d", s.alloc())
	s.mu.Lock()
	mod, err := wz.InstantiateWithConfig(context.Background(), bin, wazero.NewModuleConfig().WithName(probeName).WithStartFunctions())
	s.mu.Unlock()
	if err != nil {
		return err
	}
	res, err := mod.ExportedFunction("raw").Call(context.Background())
	if err != nil {
		return err
	}
	g := res[0]
	fs.raw, fs.hasRaw = g, true
	s.rawFuncs[fs.raw] = fs.id
	return nil
}

// The remainder of the backend is in wasm_runtime_ekuma.go to keep the
// binary-format helpers and the object model separate.
