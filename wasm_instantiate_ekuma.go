//go:build !jsc

package ramune

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hajimehoshi/ekuma"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
)

func wasmTypeString(t byte) string {
	switch t {
	case wasmI32:
		return "i32"
	case wasmI64:
		return "i64"
	case wasmF32:
		return "f32"
	case wasmF64:
		return "f64"
	case wasmV128:
		return "v128"
	case wasmExternRef:
		return "externref"
	case wasmFuncRef:
		return "anyfunc"
	}
	return "unknown"
}

func wasmTypesToJS(types []byte) []any {
	out := make([]any, len(types))
	for i, t := range types {
		out[i] = wasmTypeString(t)
	}
	return out
}

func sameTypes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (s *wasmState) validateImport(info *wasmModuleInfo, imp wasmImport, entity any) error {
	switch imp.Kind {
	case wasmKindFunc:
		fs, ok := entity.(*wasmFuncState)
		if !ok {
			return &wasmLinkError{msg: "import is not a function"}
		}
		if int(imp.TypeIndex) >= len(info.Types) {
			return &wasmLinkError{msg: "function import type missing"}
		}
		want := info.Types[imp.TypeIndex]
		if !sameTypes(want.Params, fs.params) || !sameTypes(want.Results, fs.results) {
			return &wasmLinkError{msg: fmt.Sprintf("imported function signature mismatch: %s != %s", wasmSignatureString(want), wasmSignatureString(wasmFuncType{Params: fs.params, Results: fs.results}))}
		}
	case wasmKindMemory:
		ms, ok := entity.(*wasmMemoryState)
		if !ok {
			return &wasmLinkError{msg: "import is not a memory"}
		}
		pages := wasmMemoryPages(ms.mem)
		if imp.Memory.Min > pages {
			return &wasmLinkError{msg: "memory import minimum is larger than the memory"}
		}
		if imp.Memory.HasMax {
			actualMax := uint64(65536)
			if ms.hasMax {
				actualMax = ms.max
			}
			if imp.Memory.Max < actualMax {
				return &wasmLinkError{msg: "memory import maximum is smaller than the memory maximum"}
			}
		}
	case wasmKindTable:
		ts, ok := entity.(*wasmTableState)
		if !ok {
			return &wasmLinkError{msg: "import is not a table"}
		}
		if ts.elem != imp.Table.Element {
			return &wasmLinkError{msg: "table element type mismatch"}
		}
		size, err := s.tableSize(ts)
		if err != nil {
			return err
		}
		if imp.Table.Limits.Min > size {
			return &wasmLinkError{msg: "table import minimum is larger than the table"}
		}
		if imp.Table.Limits.HasMax {
			actualMax := uint64(0xffffffff)
			if ts.hasMax {
				actualMax = ts.max
			}
			if imp.Table.Limits.Max < actualMax {
				return &wasmLinkError{msg: "table import maximum is smaller than the table maximum"}
			}
		}
	case wasmKindGlobal:
		gs, ok := entity.(*wasmGlobalState)
		if !ok {
			return &wasmLinkError{msg: "import is not a global"}
		}
		if gs.mutable != imp.Global.Mutable || gs.typeOf != imp.Global.Value {
			return &wasmLinkError{msg: "global type mismatch"}
		}
	case wasmKindTag:
		return &wasmLinkError{msg: "tag imports are not exposed by wazero's public API"}
	}
	return nil
}

func wasmSignatureString(t wasmFuncType) string {
	return fmt.Sprint(t.Params) + "->" + fmt.Sprint(t.Results)
}

func (s *wasmState) hostModuleFunction(fs *wasmFuncState) api.GoModuleFunction {
	return api.GoModuleFunc(func(ctx context.Context, mod api.Module, stack []uint64) {
		// Convert the wasm arguments to JavaScript values, call the conversion
		// wrapper JavaScript made for the import, and encode its result. This
		// callback runs on Ramune's engine goroutine because wasm only runs there.
		args := make([]any, len(fs.params))
		for i, typ := range fs.params {
			args[i] = s.decodeOutput(stack[i], typ)
		}
		// JavaScript runs only here and once the outermost wasm call returns,
		// so detaching the buffers of memories wasm grew before the import
		// runs means no script sees a buffer of the old size.
		// https://webassembly.github.io/spec/js-api/#refresh-the-memory-buffer
		s.refreshMemories()
		ret, err := fs.js.Invoke(ctx, args...)
		if err != nil {
			var se *ekuma.ScriptError
			if errors.As(err, &se) {
				s.pendingException = se.Value
			} else {
				s.pendingException = s.r.vm.ValueOf(err.Error())
			}
			s.havePendingException = true
			panic(wasmJSExceptionPanic)
		}
		if len(fs.results) == 0 {
			return
		}
		values := make([]ekuma.Value, len(fs.results))
		if len(fs.results) == 1 {
			values[0] = ret
		} else {
			for i := range values {
				v, e := ret.Index(ctx, i)
				if e != nil {
					s.pendingException = s.r.vm.ValueOf(e.Error())
					s.havePendingException = true
					panic(wasmJSExceptionPanic)
				}
				values[i] = v
			}
		}
		for i, typ := range fs.results {
			x, e := s.encodeInput(values[i], typ)
			if e != nil {
				s.pendingException = s.r.vm.ValueOf(e.Error())
				s.havePendingException = true
				panic(wasmJSExceptionPanic)
			}
			stack[i] = x
		}
	})
}

type wasmGlueItem struct {
	importIndex uint32
	imp         wasmImport
	entity      any
}

func (s *wasmState) instantiateGlue(module *wasmModuleState, namespace string, items []wasmGlueItem, hostModule string) (api.Module, error) {
	info := module.info
	types := make([]wasmFuncType, len(info.Types))
	copy(types, info.Types)
	imports := make([]wasmImport, 0, len(items))
	exports := make([]wasmExport, 0, len(items))
	counts := map[byte]uint32{}
	for n, item := range items {
		imp := item.imp
		gimp := wasmImport{Kind: imp.Kind, TypeIndex: imp.TypeIndex, Table: imp.Table, Memory: imp.Memory, Global: imp.Global, IndexPerType: counts[imp.Kind]}
		counts[imp.Kind]++
		internal := fmt.Sprintf("i%d", n)
		switch ent := item.entity.(type) {
		case *wasmFuncState:
			if ent.owner == "" {
				return nil, &wasmLinkError{msg: "function cannot be imported mechanically by wazero"}
			}
			gimp.Module, gimp.Name = ent.owner, ent.exportName
		case *wasmMemoryState:
			gimp.Module, gimp.Name = ent.owner, ent.exportName
		case *wasmTableState:
			gimp.Module, gimp.Name = ent.owner, ent.exportName
		case *wasmGlobalState:
			gimp.Module, gimp.Name = ent.owner, ent.exportName
		default:
			return nil, &wasmLinkError{msg: "unsupported import"}
		}
		imports = append(imports, gimp)
		exports = append(exports, wasmExport{Name: imp.Name, Kind: imp.Kind, Index: gimp.IndexPerType})
		_ = hostModule
		_ = internal
	}
	bin := encodeWasmModule(func(e *wasmEncoder) {
		encodeTypes(e, types)
		encodeImports(e, imports)
		encodeExports(e, exports)
	})
	return s.instantiateGenerated(bin, fmt.Sprintf("__ramune_wasm_glue_%d", s.alloc()))
}

func (s *wasmState) prepareHostFunctions(entries map[uint32]any, info *wasmModuleInfo) (string, map[uint32]*wasmFuncState, error) {
	hostFuncs := map[uint32]*wasmFuncState{}
	for idx, ent := range entries {
		if fs, ok := ent.(*wasmFuncState); ok && fs.host {
			hostFuncs[idx] = fs
		}
	}
	if len(hostFuncs) == 0 {
		return "", hostFuncs, nil
	}
	name := fmt.Sprintf("__ramune_wasm_host_%d", s.alloc())
	wz, err := s.ensureRuntime()
	if err != nil {
		return "", nil, err
	}
	builder := wz.NewHostModuleBuilder(name)
	keys := make([]int, 0, len(hostFuncs))
	for idx := range hostFuncs {
		keys = append(keys, int(idx))
	}
	// Import indices are small; a simple insertion-order-independent sort is
	// enough and keeps host module shape deterministic.
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	for n, k := range keys {
		idx := uint32(k)
		fs := hostFuncs[idx]
		export := fmt.Sprintf("f%d", n)
		builder.NewFunctionBuilder().WithGoModuleFunction(s.hostModuleFunction(fs), fs.params, fs.results).Export(export)
		fs.owner, fs.exportName = name, export
	}
	s.mu.Lock()
	_, err = builder.Instantiate(context.Background())
	s.mu.Unlock()
	if err != nil {
		return "", nil, &wasmLinkError{msg: err.Error()}
	}
	return name, hostFuncs, nil
}

func (r *Runtime) wasmInstantiate(module *wasmModuleState, token uint64) (ekuma.Value, error) {
	s := r.ensureWasmState()
	entries := s.prepares[token]
	delete(s.prepares, token)
	if entries == nil {
		entries = map[uint32]any{}
	}
	info := module.info
	// Validate before doing mechanical work so the error is the LinkError the
	// JS API requires rather than wazero's internal instantiation error.
	for i, imp := range info.Imports {
		ent, ok := entries[uint32(i)]
		if !ok {
			return ekuma.Undefined(), &wasmTypeError{msg: "import object is missing an entry"}
		}
		if err := s.validateImport(info, imp, ent); err != nil {
			return ekuma.Undefined(), err
		}
	}
	hostName, _, err := s.prepareHostFunctions(entries, info)
	if err != nil {
		return ekuma.Undefined(), err
	}

	byNamespace := map[string][]wasmGlueItem{}
	var namespaces []string
	for i, imp := range info.Imports {
		if _, ok := byNamespace[imp.Module]; !ok {
			namespaces = append(namespaces, imp.Module)
		}
		byNamespace[imp.Module] = append(byNamespace[imp.Module], wasmGlueItem{importIndex: uint32(i), imp: imp, entity: entries[uint32(i)]})
	}
	glues := map[string]api.Module{}
	for _, ns := range namespaces {
		glue, err := s.instantiateGlue(module, ns, byNamespace[ns], hostName)
		if err != nil {
			return ekuma.Undefined(), err
		}
		glues[ns] = glue
	}
	wz, err := s.ensureRuntime()
	if err != nil {
		return ekuma.Undefined(), err
	}
	ctx, leave := wasmInvokeContext(r)
	ctx = experimental.WithImportResolver(ctx, func(name string) api.Module { return glues[name] })
	name := fmt.Sprintf("__ramune_wasm_instance_%d", s.alloc())
	s.mu.Lock()
	mod, instErr := wz.InstantiateModule(ctx, module.compiled, wazero.NewModuleConfig().WithName(name).WithStartFunctions())
	s.mu.Unlock()
	leave()
	s.refreshMemories()
	if s.havePendingException {
		v := s.pendingException
		s.pendingException = ekuma.Undefined()
		s.havePendingException = false
		return ekuma.Undefined(), &ekuma.ScriptError{Value: v}
	}
	if instErr != nil {
		if wasmInterrupted(instErr) {
			return ekuma.Undefined(), instErr
		}
		msg := instErr.Error()
		if strings.Contains(msg, "signature mismatch") || strings.Contains(msg, "not exported") || strings.Contains(msg, "mismatch") || strings.Contains(msg, "is not exported") {
			return ekuma.Undefined(), &wasmLinkError{msg: msg}
		}
		return ekuma.Undefined(), &wasmRuntimeError{msg: msg}
	}
	iid := s.alloc()
	inst := &wasmInstanceState{id: iid, module: module, mod: mod, name: name,
		importFuncs: map[uint32]*wasmFuncState{}, importMems: map[uint32]*wasmMemoryState{}, importTabs: map[uint32]*wasmTableState{}, importGlobs: map[uint32]*wasmGlobalState{}}
	s.instances[iid] = inst
	// Build the canonical import maps in index-per-kind space. Exporting an
	// imported entity then preserves JavaScript object identity.
	var funcI, tableI, memI, globI uint32
	for i, imp := range info.Imports {
		switch imp.Kind {
		case wasmKindFunc:
			if fs, ok := entries[uint32(i)].(*wasmFuncState); ok {
				inst.importFuncs[funcI] = fs
			}
			funcI++
		case wasmKindTable:
			if ts, ok := entries[uint32(i)].(*wasmTableState); ok {
				inst.importTabs[tableI] = ts
			}
			tableI++
		case wasmKindMemory:
			if ms, ok := entries[uint32(i)].(*wasmMemoryState); ok {
				inst.importMems[memI] = ms
			}
			memI++
		case wasmKindGlobal:
			if gs, ok := entries[uint32(i)].(*wasmGlobalState); ok {
				inst.importGlobs[globI] = gs
			}
			globI++
		}
	}

	exports := make([]any, 0, len(info.Exports))
	for _, x := range info.Exports {
		switch x.Kind {
		case wasmKindFunc:
			var fs *wasmFuncState
			if imp, ok := inst.importFuncs[x.Index]; ok {
				fs = imp
			} else {
				key := fmt.Sprintf("%d:%d", iid, x.Index)
				if id, ok := s.funcIDs[key]; ok {
					fs = s.funcs[id]
				} else {
					typ, ok := wasmTypeOfFunction(info, x.Index)
					if !ok {
						return ekuma.Undefined(), &wasmRuntimeError{msg: "exported function type missing"}
					}
					id := s.alloc()
					fs = &wasmFuncState{id: id, params: append([]byte(nil), typ.Params...), results: append([]byte(nil), typ.Results...),
						fn: mod.ExportedFunction(x.Name), index: x.Index, owner: name, exportName: x.Name}
					s.funcs[id] = fs
					s.funcIDs[key] = id
				}
			}
			exports = append(exports, []any{x.Name, "function", fs.id, wasmTypesToJS(fs.params), wasmTypesToJS(fs.results), int(fs.index)})
		case wasmKindMemory:
			var ms *wasmMemoryState
			if imp, ok := inst.importMems[x.Index]; ok {
				ms = imp
			} else {
				mem := mod.ExportedMemory(x.Name)
				if mem == nil {
					return ekuma.Undefined(), &wasmRuntimeError{msg: "exported memory missing"}
				}
				id := s.alloc()
				ms = &wasmMemoryState{id: id, mem: mem, owner: name, exportName: x.Name}
				max, has := mem.Definition().Max()
				ms.max, ms.hasMax, ms.min = uint64(max), has, uint64(mem.Definition().Min())
				_, _, memImports, _ := wasmCounts(info)
				if di := int(x.Index - memImports); di >= 0 && di < len(info.Memories) {
					ms.min, ms.max, ms.hasMax = info.Memories[di].Min, info.Memories[di].Max, info.Memories[di].HasMax
				}
				if err := s.refreshMemory(ms, true); err != nil {
					return ekuma.Undefined(), err
				}
				s.memories[id] = ms
			}
			exports = append(exports, []any{x.Name, "memory", ms.id})
		case wasmKindTable:
			var ts *wasmTableState
			if imp, ok := inst.importTabs[x.Index]; ok {
				ts = imp
			} else {
				id := s.alloc()
				elem := wasmFuncRef
				var lim wasmLimits
				_, tableImports, _, _ := wasmCounts(info)
				if di := int(x.Index - tableImports); di >= 0 && di < len(info.Tables) {
					elem, lim = info.Tables[di].Element, info.Tables[di].Limits
				}
				ts = &wasmTableState{id: id, elem: elem, owner: name, exportName: x.Name, mod: mod, index: x.Index, min: lim.Min, max: lim.Max, hasMax: lim.HasMax, shadow: map[uint64]uint64{}}
				s.tables[id] = ts
			}
			exports = append(exports, []any{x.Name, "table", ts.id})
		case wasmKindGlobal:
			var gs *wasmGlobalState
			if imp, ok := inst.importGlobs[x.Index]; ok {
				gs = imp
			} else {
				g := mod.ExportedGlobal(x.Name)
				if g == nil {
					return ekuma.Undefined(), &wasmRuntimeError{msg: "exported global missing"}
				}
				id := s.alloc()
				gs = &wasmGlobalState{id: id, global: g, typeOf: g.Type(), mutable: false, owner: name, exportName: x.Name}
				if _, ok := g.(api.MutableGlobal); ok {
					gs.mutable = true
				}
				_, _, _, globImports := wasmCounts(info)
				if di := int(x.Index - globImports); di >= 0 && di < len(info.Globals) {
					gs.typeOf, gs.mutable = info.Globals[di].Value, info.Globals[di].Mutable
				}
				s.globals[id] = gs
			}
			exports = append(exports, []any{x.Name, "global", gs.id})
		case wasmKindTag:
			return ekuma.Undefined(), &wasmLinkError{msg: "tag exports are not exposed by wazero's public API"}
		}
	}
	v := r.vm.ValueOf([]any{int(iid), exports})
	return v, nil
}
