//go:build !jsc

package ramune

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/hajimehoshi/ekuma"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	experimentaltable "github.com/tetratelabs/wazero/experimental/table"
)

var wasmJSExceptionPanic = struct{}{}

// wasmInvokeContext is the context passed to wazero. Unlike entry(), it
// intentionally follows the context of the evaluation in progress even for a
// nested host callback: wazero can only interrupt running wasm through the
// context it was explicitly given.
func wasmInvokeContext(r *Runtime) (context.Context, func()) {
	ctx := r.jsCtx
	if r.currentCtx != nil {
		ctx = r.currentCtx
	}
	r.depth++
	return ctx, r.leave
}

func (s *wasmState) instantiateGenerated(bin []byte, name string) (api.Module, error) {
	wz, err := s.ensureRuntime()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	mod, err := wz.InstantiateWithConfig(context.Background(), bin,
		wazero.NewModuleConfig().WithName(name).WithStartFunctions())
	s.mu.Unlock()
	return mod, err
}

func wasmMemoryPages(mem api.Memory) uint64 {
	pages, _ := mem.Grow(0)
	return uint64(pages)
}

func (s *wasmState) newMemory(initial, maximum uint64, hasMax bool) (id uint64, err error) {
	if hasMax && initial > maximum {
		return 0, &wasmRangeError{msg: "initial memory size exceeds maximum"}
	}
	if initial > 65536 || (hasMax && maximum > 65536) {
		return 0, &wasmRangeError{msg: "memory size exceeds the implementation limit"}
	}
	lim := wasmLimits{Min: initial, Max: maximum, HasMax: hasMax}
	bin := encodeWasmModule(func(e *wasmEncoder) {
		encodeMemorySection(e, []wasmLimits{lim})
		encodeExports(e, []wasmExport{{Name: "m", Kind: wasmKindMemory, Index: 0}})
	})
	name := fmt.Sprintf("__ramune_wasm_memory_%d", s.alloc())
	var mod api.Module
	func() {
		defer func() {
			if x := recover(); x != nil {
				err = &wasmRangeError{msg: fmt.Sprint(x)}
			}
		}()
		mod, err = s.instantiateGenerated(bin, name)
	}()
	if err != nil {
		return 0, err
	}
	mem := mod.ExportedMemory("m")
	if mem == nil {
		return 0, errors.New("generated memory export missing")
	}
	id = s.alloc()
	ms := &wasmMemoryState{id: id, mem: mem, owner: name, exportName: "m", min: initial, max: maximum, hasMax: hasMax}
	if err := s.refreshMemory(ms, true); err != nil {
		return 0, err
	}
	s.memories[id] = ms
	return id, nil
}

func (s *wasmState) refreshMemory(ms *wasmMemoryState, force bool) (err error) {
	pages := wasmMemoryPages(ms.mem)
	size := pages * wasmPageSize
	if !force && size == ms.bufferLen {
		return nil
	}
	if size > math.MaxInt32 {
		return &wasmRangeError{msg: "memory is too large for an ArrayBuffer"}
	}
	bytes, ok := ms.mem.Read(0, uint32(size))
	if !ok && size != 0 {
		return &wasmRangeError{msg: "memory is not readable"}
	}
	defer func() {
		if x := recover(); x != nil {
			err = &wasmRangeError{msg: fmt.Sprint(x)}
		}
	}()
	if !ms.buffer.IsUndefined() {
		s.r.vm.DetachArrayBuffer(ms.buffer)
	}
	ms.buffer = s.r.vm.NewArrayBuffer(bytes)
	ms.bufferLen = size
	return nil
}

func (s *wasmState) refreshMemories() {
	for _, ms := range s.memories {
		_ = s.refreshMemory(ms, false)
	}
}

func encodeAccessorBody(codes ...byte) []byte {
	// No locals, then the instructions and end.
	body := append([]byte{0}, codes...)
	return append(body, 0x0b)
}

func (s *wasmState) tableAccessors(ts *wasmTableState) (api.Module, error) {
	if ts.access != nil {
		return ts.access, nil
	}
	if ts.owner == "" {
		return nil, errors.New("table has no importable export")
	}
	elem := ts.elem
	types := []wasmFuncType{
		{Params: nil, Results: []byte{wasmI32}},                   // size
		{Params: []byte{wasmI32}, Results: []byte{elem}},          // get
		{Params: []byte{wasmI32, elem}, Results: nil},             // set
		{Params: []byte{elem, wasmI32}, Results: []byte{wasmI32}}, // grow
	}
	bodies := [][]byte{
		encodeAccessorBody(0xfc, 0x10, 0),                   // table.size 0
		encodeAccessorBody(0x20, 0, 0x25, 0),                // local.get 0; table.get 0
		encodeAccessorBody(0x20, 0, 0x20, 1, 0x26, 0),       // local.get 0; local.get 1; table.set 0
		encodeAccessorBody(0x20, 0, 0x20, 1, 0xfc, 0x0f, 0), // local.get 0; local.get 1; table.grow 0
	}
	bin := encodeWasmModule(func(e *wasmEncoder) {
		encodeTypes(e, types)
		encodeImports(e, []wasmImport{{Module: ts.owner, Name: ts.exportName, Kind: wasmKindTable,
			Table: wasmTableType{Element: elem, Limits: wasmLimits{Min: 0}}}})
		encodeFunctionSection(e, []uint32{0, 1, 2, 3})
		encodeExports(e, []wasmExport{
			{Name: "size", Kind: wasmKindFunc, Index: 0},
			{Name: "get", Kind: wasmKindFunc, Index: 1},
			{Name: "set", Kind: wasmKindFunc, Index: 2},
			{Name: "grow", Kind: wasmKindFunc, Index: 3},
		})
		encodeCodeSection(e, bodies)
	})
	mod, err := s.instantiateGenerated(bin, fmt.Sprintf("__ramune_wasm_table_access_%d", s.alloc()))
	if err != nil {
		return nil, err
	}
	ts.access = mod
	return mod, nil
}

func (s *wasmState) newTable(initial, maximum uint64, hasMax bool, elem byte) (uint64, error) {
	if hasMax && initial > maximum {
		return 0, &wasmRangeError{msg: "initial table size exceeds maximum"}
	}
	if initial > math.MaxUint32 || (hasMax && maximum > math.MaxUint32) {
		return 0, &wasmRangeError{msg: "table size exceeds the implementation limit"}
	}
	tt := wasmTableType{Element: elem, Limits: wasmLimits{Min: initial, Max: maximum, HasMax: hasMax}}
	bin := encodeWasmModule(func(e *wasmEncoder) {
		encodeTableSection(e, []wasmTableType{tt})
		encodeExports(e, []wasmExport{{Name: "t", Kind: wasmKindTable, Index: 0}})
	})
	name := fmt.Sprintf("__ramune_wasm_table_%d", s.alloc())
	mod, err := s.instantiateGenerated(bin, name)
	if err != nil {
		return 0, err
	}
	id := s.alloc()
	ts := &wasmTableState{id: id, elem: elem, min: initial, max: maximum, hasMax: hasMax,
		owner: name, exportName: "t", mod: mod, index: 0, shadow: map[uint64]uint64{}}
	s.tables[id] = ts
	return id, nil
}

func (s *wasmState) tableSize(ts *wasmTableState) (uint64, error) {
	access, err := s.tableAccessors(ts)
	if err != nil {
		return 0, err
	}
	ctx, leave := wasmInvokeContext(s.r)
	defer leave()
	res, err := access.ExportedFunction("size").Call(ctx)
	if err != nil {
		return 0, &wasmRuntimeError{msg: err.Error()}
	}
	return uint64(uint32(res[0])), nil
}

func (s *wasmState) tableGet(ts *wasmTableState, index uint64) (ekuma.Value, error) {
	size, err := s.tableSize(ts)
	if err != nil {
		return ekuma.Undefined(), err
	}
	if index >= size {
		return ekuma.Undefined(), &wasmRangeError{msg: "table index out of bounds"}
	}
	access, err := s.tableAccessors(ts)
	if err != nil {
		return ekuma.Undefined(), err
	}
	ctx, leave := wasmInvokeContext(s.r)
	res, err := access.ExportedFunction("get").Call(ctx, index)
	leave()
	if err != nil {
		return ekuma.Undefined(), &wasmRuntimeError{msg: err.Error()}
	}
	if ts.elem == wasmExternRef {
		return s.externValue(res[0]), nil
	}
	if res[0] == 0 {
		return ekuma.Null(), nil
	}
	if id, ok := s.rawFuncs[res[0]]; ok && s.funcs[id] != nil {
		return s.r.wasmFactoryValue("function", id)
	}
	// Resolve an internal funcref by trying the signatures known to modules in
	// this Runtime. LookupFunction is wazero's public experimental API; its
	// type mismatch panic is how it reports a wrong candidate.
	if fs := s.lookupTableFunction(ts, index, res[0]); fs != nil {
		return s.r.wasmFactoryValue("function", fs.id)
	}
	return ekuma.Null(), nil
}

func (s *wasmState) lookupTableFunction(ts *wasmTableState, index, raw uint64) (fs *wasmFuncState) {
	access, err := s.tableAccessors(ts)
	if err != nil {
		return nil
	}
	candidates := map[string]wasmFuncType{}
	for _, m := range s.modules {
		for _, t := range m.info.Types {
			candidates[fmt.Sprint(t.Params, t.Results)] = t
		}
	}
	for _, f := range s.funcs {
		candidates[fmt.Sprint(f.params, f.results)] = wasmFuncType{Params: f.params, Results: f.results}
	}
	for _, typ := range candidates {
		func() {
			defer func() { _ = recover() }()
			fn := experimentaltable.LookupFunction(access, 0, uint32(index), typ.Params, typ.Results)
			if fn == nil {
				return
			}
			id := s.alloc()
			fs = &wasmFuncState{id: id, params: append([]byte(nil), typ.Params...), results: append([]byte(nil), typ.Results...),
				fn: fn, index: fn.Definition().Index(), raw: raw, hasRaw: true}
			s.funcs[id] = fs
			s.rawFuncs[raw] = id
		}()
		if fs != nil {
			return fs
		}
	}
	return nil
}

func (s *wasmState) tableRawValue(ts *wasmTableState, v ekuma.Value) (uint64, error) {
	if ts.elem == wasmExternRef {
		return s.externHandle(v), nil
	}
	if v.IsNull() {
		return 0, nil
	}
	idv, err := v.Get(context.Background(), "id")
	if err != nil || idv.Type() != ekuma.TypeNumber {
		return 0, &wasmTypeError{msg: "value is not an Exported Function"}
	}
	fs := s.funcs[uint64(idv.Int())]
	if fs == nil {
		return 0, &wasmTypeError{msg: "value is not an Exported Function"}
	}
	if err := s.ensureFuncRaw(fs); err != nil {
		return 0, &wasmTypeError{msg: "function cannot be represented in a wazero table: " + err.Error()}
	}
	return fs.raw, nil
}

func (s *wasmState) tableSet(ts *wasmTableState, index uint64, v ekuma.Value) error {
	size, err := s.tableSize(ts)
	if err != nil {
		return err
	}
	if index >= size {
		return &wasmRangeError{msg: "table index out of bounds"}
	}
	raw, err := s.tableRawValue(ts, v)
	if err != nil {
		return err
	}
	access, err := s.tableAccessors(ts)
	if err != nil {
		return err
	}
	ctx, leave := wasmInvokeContext(s.r)
	_, err = access.ExportedFunction("set").Call(ctx, index, raw)
	leave()
	if err != nil {
		return &wasmRuntimeError{msg: err.Error()}
	}
	return nil
}

func (s *wasmState) tableGrow(ts *wasmTableState, delta uint64, v ekuma.Value) (uint64, error) {
	old, err := s.tableSize(ts)
	if err != nil {
		return 0, err
	}
	raw, err := s.tableRawValue(ts, v)
	if err != nil {
		return 0, err
	}
	access, err := s.tableAccessors(ts)
	if err != nil {
		return 0, err
	}
	ctx, leave := wasmInvokeContext(s.r)
	res, err := access.ExportedFunction("grow").Call(ctx, raw, delta)
	leave()
	if err != nil {
		return 0, &wasmRangeError{msg: err.Error()}
	}
	if int32(res[0]) < 0 {
		return 0, &wasmRangeError{msg: "table could not grow"}
	}
	return old, nil
}

func (s *wasmState) newGlobal(valueType byte, mutable bool, value uint64) (uint64, error) {
	init := wasmConstInit(valueType, 0)
	if init == nil {
		return 0, &wasmTypeError{msg: "unsupported global value type"}
	}
	// Numeric initial values can be encoded directly. Reference values cannot:
	// wazero exposes no host API for initializing an immutable reference global.
	if valueType != wasmExternRef && valueType != wasmFuncRef {
		init = wasmConstInit(valueType, value)
	}
	bin := encodeWasmModule(func(e *wasmEncoder) {
		encodeGlobalSection(e, []struct {
			Type wasmGlobalType
			Init []byte
		}{{Type: wasmGlobalType{Value: valueType, Mutable: mutable}, Init: init}})
		encodeExports(e, []wasmExport{{Name: "g", Kind: wasmKindGlobal, Index: 0}})
	})
	name := fmt.Sprintf("__ramune_wasm_global_%d", s.alloc())
	mod, err := s.instantiateGenerated(bin, name)
	if err != nil {
		return 0, err
	}
	g := mod.ExportedGlobal("g")
	if g == nil {
		return 0, errors.New("generated global export missing")
	}
	if mutable && (valueType == wasmExternRef || valueType == wasmFuncRef) {
		if mg, ok := g.(api.MutableGlobal); ok {
			mg.Set(value)
		}
	}
	id := s.alloc()
	gs := &wasmGlobalState{id: id, global: g, typeOf: valueType, mutable: mutable, owner: name, exportName: "g"}
	s.globals[id] = gs
	return id, nil
}

func (s *wasmState) invokeFunction(fs *wasmFuncState, args []ekuma.Value) (ret []ekuma.Value, err error) {
	if len(args) != len(fs.params) {
		return nil, errors.New("wrong argument count")
	}
	if fs.host {
		argv := make([]any, len(args))
		for i := range args {
			argv[i] = args[i]
		}
		ctx, leave := wasmInvokeContext(s.r)
		v, callErr := fs.js.Invoke(ctx, argv...)
		leave()
		if callErr != nil {
			return nil, callErr
		}
		if len(fs.results) == 0 {
			return nil, nil
		}
		if len(fs.results) == 1 {
			return []ekuma.Value{v}, nil
		}
		out := make([]ekuma.Value, len(fs.results))
		for i := range out {
			out[i], err = v.Index(context.Background(), i)
			if err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	if fs.fn == nil {
		return nil, &wasmTypeError{msg: "this funcref cannot be called through wazero's public API"}
	}
	params := make([]uint64, len(args))
	for i, arg := range args {
		if params[i], err = s.encodeInput(arg, fs.params[i]); err != nil {
			return nil, err
		}
	}
	ctx, leave := wasmInvokeContext(s.r)
	results, callErr := fs.fn.Call(ctx, params...)
	leave()
	s.refreshMemories()
	if s.havePendingException {
		v := s.pendingException
		s.pendingException = ekuma.Undefined()
		s.havePendingException = false
		return nil, &ekuma.ScriptError{Value: v}
	}
	if callErr != nil {
		if errors.Is(callErr, context.Canceled) || errors.Is(callErr, context.DeadlineExceeded) {
			return nil, callErr
		}
		return nil, &wasmRuntimeError{msg: callErr.Error()}
	}
	ret = make([]ekuma.Value, len(results))
	for i, x := range results {
		if i < len(fs.results) {
			ret[i] = s.decodeOutput(x, fs.results[i])
		}
	}
	return ret, nil
}
