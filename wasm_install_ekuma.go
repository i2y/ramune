//go:build !jsc

package ramune

import (
	"context"
	"fmt"

	"github.com/hajimehoshi/ekuma"
)

func (r *Runtime) wasmHostResult(v any, err error) []any { return r.wasmResult(v, err) }

func (r *Runtime) installWebAssembly() error {
	s := r.ensureWasmState()
	if r.wasmMgr == nil {
		r.wasmMgr = &wasmManager{r: r}
		r.customTickMgrs = append(r.customTickMgrs, r.wasmMgr)
	}
	global := r.vm.Global()
	ctx := context.Background()
	set := func(name string, f ekuma.Func) {
		global.Set(ctx, name, r.vm.FuncOf(name, f))
	}

	set("__wasmValidate", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		if len(args) == 0 {
			return false, nil
		}
		b, err := wasmBytes(r, args[0])
		if err != nil {
			return r.wasmHostResult(nil, err), nil
		}
		if _, perr := parseWasmModule(b); perr != nil {
			return false, nil
		}
		wz, err := s.ensureRuntime()
		if err != nil {
			return false, nil
		}
		s.mu.Lock()
		c, err := wz.CompileModule(context.Background(), stripWasmCustomSections(b))
		s.mu.Unlock()
		if c != nil {
			_ = c.Close(context.Background())
		}
		return err == nil, nil
	})
	set("__wasmCompileSync", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		if len(args) == 0 {
			return r.wasmHostResult(nil, &wasmTypeError{msg: "missing bytes"}), nil
		}
		b, err := wasmBytes(r, args[0])
		if err != nil {
			return r.wasmHostResult(nil, err), nil
		}
		id, err := r.wasmCompileSync(b)
		return r.wasmHostResult(id, err), nil
	})
	set("__wasmCompileAsync", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		promise, resolver := r.vm.NewPromise()
		if len(args) == 0 {
			_ = resolver.Reject(context.Background(), r.wasmErrorValue("type", "missing bytes"))
			return promise, nil
		}
		b, err := wasmBytes(r, args[0])
		if err != nil {
			_ = resolver.Reject(context.Background(), r.wasmErrorValue("type", err.Error()))
			return promise, nil
		}
		r.wasmMgr.mu.Lock()
		r.wasmMgr.pending++
		r.wasmMgr.mu.Unlock()
		// The bytes are a copy, so the script cannot change them meanwhile.
		go func() {
			info, compiled, err := s.compileModuleBytes(context.Background(), b)
			r.wasmMgr.queueCompile(wasmCompileEvent{promise: resolver, bytes: b, info: info, compiled: compiled, err: err})
		}()
		return promise, nil
	})
	set("__wasmPrepare", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		id := s.alloc()
		s.prepares[id] = map[uint32]any{}
		return id, nil
	})
	set("__wasmAddImport", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		if len(args) < 5 {
			return r.wasmHostResult(nil, &wasmTypeError{msg: "missing import arguments"}), nil
		}
		token, idx := uint64(args[0].Int()), uint32(args[1].Int())
		moduleID, kind := uint64(args[2].Int()), uint32(args[3].Int())
		m := s.modules[moduleID]
		if m == nil || int(idx) >= len(m.info.Imports) {
			return r.wasmHostResult(nil, &wasmLinkError{msg: "import index out of range"}), nil
		}
		imp := m.info.Imports[idx]
		var ent any
		switch byte(kind) {
		case wasmKindFunc:
			if args[4].Type() == ekuma.TypeObject {
				idv, _ := args[4].Get(context.Background(), "id")
				ent = s.funcs[uint64(idv.Int())]
			} else if args[4].Type() == ekuma.TypeFunction {
				if int(imp.TypeIndex) >= len(m.info.Types) {
					return r.wasmHostResult(nil, &wasmLinkError{msg: "function import type missing"}), nil
				}
				typ := m.info.Types[imp.TypeIndex]
				id := s.alloc()
				fs := &wasmFuncState{id: id, params: append([]byte(nil), typ.Params...), results: append([]byte(nil), typ.Results...), js: args[4], host: true}
				s.funcs[id] = fs
				ent = fs
			}
		case wasmKindMemory:
			idv, _ := args[4].Get(context.Background(), "id")
			ent = s.memories[uint64(idv.Int())]
		case wasmKindTable:
			idv, _ := args[4].Get(context.Background(), "id")
			ent = s.tables[uint64(idv.Int())]
		case wasmKindGlobal:
			idv, _ := args[4].Get(context.Background(), "id")
			ent = s.globals[uint64(idv.Int())]
		}
		if ent == nil {
			return r.wasmHostResult(nil, &wasmLinkError{msg: "import kind mismatch"}), nil
		}
		if err := s.validateImport(m.info, imp, ent); err != nil {
			return r.wasmHostResult(nil, err), nil
		}
		s.prepares[token][idx] = ent
		return r.wasmHostResult(nil, nil), nil
	})
	set("__wasmInstantiate", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		if len(args) < 2 {
			return r.wasmHostResult(nil, &wasmTypeError{msg: "missing instantiate arguments"}), nil
		}
		m := s.modules[uint64(args[0].Int())]
		if m == nil {
			return r.wasmHostResult(nil, &wasmTypeError{msg: "not a module"}), nil
		}
		v, err := r.wasmInstantiate(m, uint64(args[1].Int()))
		if err != nil {
			var se *ekuma.ScriptError
			if errorsAs(err, &se) {
				return nil, se
			}
			if wasmInterrupted(err) {
				return nil, err
			}
			return r.wasmHostResult(nil, err), nil
		}
		return r.wasmHostResult(v, nil), nil
	})
	set("__wasmModuleImports", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		m := s.modules[uint64(args[0].Int())]
		if m == nil {
			return nil, fmt.Errorf("not a module")
		}
		out := make([]any, 0, len(m.info.Imports))
		for _, x := range m.info.Imports {
			d := []any{x.Module, x.Name, wasmKindString(x.Kind)}
			switch x.Kind {
			case wasmKindFunc:
				if int(x.TypeIndex) < len(m.info.Types) {
					t := m.info.Types[x.TypeIndex]
					d = append(d, wasmTypesToJS(t.Params), wasmTypesToJS(t.Results))
				}
			case wasmKindGlobal:
				d = append(d, wasmTypeString(x.Global.Value), x.Global.Mutable)
			}
			out = append(out, d)
		}
		return out, nil
	})
	set("__wasmModuleExports", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		m := s.modules[uint64(args[0].Int())]
		if m == nil {
			return nil, fmt.Errorf("not a module")
		}
		out := make([]any, 0, len(m.info.Exports))
		for _, x := range m.info.Exports {
			out = append(out, []any{x.Name, wasmKindString(x.Kind)})
		}
		return out, nil
	})
	set("__wasmModuleCustomSections", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		m := s.modules[uint64(args[0].Int())]
		if m == nil || len(args) < 2 {
			return []any{}, nil
		}
		name := args[1].String()
		out := []any{}
		for _, c := range m.info.Custom {
			if c.Name == name {
				out = append(out, r.vm.NewArrayBuffer(append([]byte(nil), c.Data...)))
			}
		}
		return out, nil
	})
	set("__wasmNewMemory", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		id, err := s.newMemory(uint64(args[0].Float()), uint64(args[1].Float()), args[2].Truthy())
		return r.wasmHostResult(id, err), nil
	})
	set("__wasmMemoryBuffer", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		ms := s.memories[uint64(args[0].Int())]
		if ms == nil {
			return ekuma.Undefined(), nil
		}
		if err := s.refreshMemory(ms, false); err != nil {
			return r.wasmHostResult(nil, err), nil
		}
		return ms.buffer, nil
	})
	set("__wasmMemoryGrow", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		ms := s.memories[uint64(args[0].Int())]
		if ms == nil {
			return r.wasmHostResult(nil, &wasmTypeError{msg: "not a memory"}), nil
		}
		old, ok := ms.mem.Grow(uint32(args[1].Float()))
		if !ok {
			return r.wasmHostResult(nil, &wasmRangeError{msg: "memory could not grow"}), nil
		}
		if err := s.refreshMemory(ms, false); err != nil {
			return r.wasmHostResult(nil, err), nil
		}
		return r.wasmHostResult(int(old), nil), nil
	})
	set("__wasmNewTable", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		elem := wasmFuncRef
		if len(args) > 3 && args[3].String() == "externref" {
			elem = wasmExternRef
		}
		id, err := s.newTable(uint64(args[0].Float()), uint64(args[1].Float()), args[2].Truthy(), elem)
		return r.wasmHostResult(id, err), nil
	})
	set("__wasmTableLength", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		n, err := s.tableSize(s.tables[uint64(args[0].Int())])
		return r.wasmHostResult(int(n), err), nil
	})
	set("__wasmTableGet", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		v, err := s.tableGet(s.tables[uint64(args[0].Int())], uint64(args[1].Float()))
		if err != nil {
			return r.wasmHostResult(nil, err), nil
		}
		return r.wasmHostResult(v, nil), nil
	})
	set("__wasmTableSet", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		err := s.tableSet(s.tables[uint64(args[0].Int())], uint64(args[1].Float()), args[2])
		return r.wasmHostResult(nil, err), nil
	})
	set("__wasmTableGrow", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		var v ekuma.Value = ekuma.Null()
		if len(args) > 2 {
			v = args[2]
		}
		n, err := s.tableGrow(s.tables[uint64(args[0].Int())], uint64(args[1].Float()), v)
		return r.wasmHostResult(int(n), err), nil
	})
	set("__wasmNewGlobal", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		var typ byte = wasmF64
		switch args[0].String() {
		case "i32":
			typ = wasmI32
		case "i64":
			typ = wasmI64
		case "f32":
			typ = wasmF32
		case "externref":
			typ = wasmExternRef
		case "anyfunc", "funcref":
			typ = wasmFuncRef
		}
		var xv ekuma.Value = ekuma.Undefined()
		if len(args) > 3 {
			xv = args[3]
		}
		x, err := s.encodeInput(xv, typ)
		if err != nil {
			return r.wasmHostResult(nil, err), nil
		}
		id, err := s.newGlobal(typ, args[1].Truthy(), x)
		return r.wasmHostResult(id, err), nil
	})
	set("__wasmGlobalGet", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		gs := s.globals[uint64(args[0].Int())]
		if gs == nil {
			return ekuma.Undefined(), nil
		}
		return s.decodeOutput(gs.global.Get(), gs.typeOf), nil
	})
	set("__wasmGlobalSet", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		gs := s.globals[uint64(args[0].Int())]
		if gs == nil {
			return r.wasmHostResult(nil, &wasmTypeError{msg: "not a global"}), nil
		}
		mg, ok := gs.global.(apiMutableGlobal)
		if !ok {
			return r.wasmHostResult(nil, &wasmTypeError{msg: "global is immutable"}), nil
		}
		x, err := s.encodeInput(args[1], gs.typeOf)
		if err != nil {
			return r.wasmHostResult(nil, err), nil
		}
		mg.Set(x)
		return r.wasmHostResult(nil, nil), nil
	})
	set("__wasmInvoke", func(_ context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
		fs := s.funcs[uint64(args[0].Int())]
		if fs == nil {
			return r.wasmHostResult(nil, &wasmTypeError{msg: "not a function"}), nil
		}
		arr := args[1]
		vals := make([]ekuma.Value, len(fs.params))
		for i := range vals {
			v, err := arr.Index(context.Background(), i)
			if err != nil {
				return nil, err
			}
			vals[i] = v
		}
		res, err := s.invokeFunction(fs, vals)
		if err != nil {
			var se *ekuma.ScriptError
			if errorsAs(err, &se) {
				return nil, se
			}
			if wasmInterrupted(err) {
				return nil, err
			}
			return r.wasmHostResult(nil, err), nil
		}
		out := make([]any, len(res))
		for i := range res {
			out[i] = res[i]
		}
		return r.wasmHostResult(out, nil), nil
	})

	if err := r.execLocked(wasmJS); err != nil {
		return err
	}
	// Remove the host functions from the user-visible global object. The JS
	// closure captured them first.
	_, _ = r.evaluate("for (const n of Object.getOwnPropertyNames(globalThis).filter(n => n.startsWith('__wasm') && n !== '__wasmErrors' && n !== '__wasmMake')) delete globalThis[n]; true")
	return nil
}

type apiMutableGlobal interface{ Set(uint64) }

func errorsAs(err error, target any) bool {
	switch t := target.(type) {
	case **ekuma.ScriptError:
		for err != nil {
			if se, ok := err.(*ekuma.ScriptError); ok {
				*t = se
				return true
			}
			type unwrapper interface{ Unwrap() error }
			u, ok := err.(unwrapper)
			if !ok {
				return false
			}
			err = u.Unwrap()
		}
	}
	return false
}
