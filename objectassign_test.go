package ramune_test

import (
	"testing"

	"github.com/i2y/ramune"
)

// Object.assign as ECMA-262 has it, on both engines. On Ekuma v0.5.0 the
// engine's Object.assign crashed the process when an empty object whose
// prototype is null took the properties of another such object; the
// runtime replaces it (objectassign_ekuma.js).
func TestObjectAssignNullPrototype(t *testing.T) {
	r, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	defer r.Close()

	for _, c := range []struct{ name, code, want string }{
		{"null prototypes", `(() => {
			const o = Object.assign(Object.create(null), { __proto__: null, x: 1 });
			return JSON.stringify([Object.getPrototypeOf(o), Object.keys(o), o.x]);
		})()`, `[null,["x"],1]`},
		{"sources in order", `(() => {
			const sym = Symbol('s');
			const src = Object.create(null, {
				a: { value: 1, enumerable: true },
				hidden: { value: 2, enumerable: false },
				g: { get() { return this === src ? 'this' : 'other'; }, enumerable: true },
			});
			src[sym] = 3;
			const out = Object.assign({ __proto__: null }, null, undefined, src, { __proto__: null, b: 4, a: 5 }, 'xy');
			return JSON.stringify([Reflect.ownKeys(out).map(String), out.a, out.g, out.b, out[0], out[1], out[sym], 'hidden' in out]);
		})()`, `[["0","1","a","g","b","Symbol(s)"],5,"this",4,"x","y",3,false]`},
		{"trap order of a Proxy source", `(() => {
			const log = [];
			const p = new Proxy({ a: 1, b: 2 }, {
				ownKeys(t) { log.push('ownKeys'); return Reflect.ownKeys(t); },
				getOwnPropertyDescriptor(t, k) { log.push('gopd ' + k); return Reflect.getOwnPropertyDescriptor(t, k); },
				get(t, k, receiver) { log.push('get ' + k + ' ' + (receiver === p)); return Reflect.get(t, k, receiver); },
			});
			const o = Object.assign(Object.create(null), p);
			return JSON.stringify([log, o.a + o.b]);
		})()`, `[["ownKeys","gopd a","get a true","gopd b","get b true"],3]`},
		{"a target that cannot take the property", `(() => {
			const results = [];
			for (const target of [Object.preventExtensions(Object.create(null)), Object.freeze(Object.assign(Object.create(null), { x: 0 }))]) {
				try { Object.assign(target, { __proto__: null, x: 1 }); results.push('no error'); }
				catch (e) { results.push(e instanceof TypeError); }
			}
			return JSON.stringify(results);
		})()`, `[true,true]`},
		{"other targets", `(() => {
			const s = Object.assign('ab', { x: 1 });
			let thrown;
			try { Object.assign(undefined, {}); } catch (e) { thrown = e instanceof TypeError; }
			return JSON.stringify([Object.assign({ a: 1 }, { b: 2 }, { c: 3 }), typeof s, s.x, s.length, Object.assign([1, 2], [3]), thrown]);
		})()`, `[{"a":1,"b":2,"c":3},"object",1,2,[3,2],true]`},
		{"the function", `(() => {
			const d = Object.getOwnPropertyDescriptor(Object, 'assign');
			let constructed;
			try { new Object.assign({}); constructed = true; } catch (e) { constructed = !(e instanceof TypeError); }
			return JSON.stringify([Object.assign.name, Object.assign.length, Object.getOwnPropertyNames(Object.assign),
				Function.prototype.toString.call(Object.assign).includes('[native code]'),
				d.writable, d.enumerable, d.configurable, constructed]);
		})()`, `["assign",2,["length","name"],true,true,false,true,false]`},
		{"traces leave the runtime's script out", `(() => {
			let stack;
			Object.assign(Object.create(null), { get x() { stack = new Error('in getter').stack; return 1; } });
			return JSON.stringify([stack.includes('object_assign'), stack.includes('internal/ramune')]);
		})()`, `[false,false]`},
		{"in a vm context", `require('vm').runInNewContext(
			"const o = Object.assign(Object.create(null), { __proto__: null, x: 1 }); Object.keys(o).join() + ':' + o.x")`, `x:1`},
	} {
		t.Run(c.name, func(t *testing.T) {
			v, err := r.Eval(c.code)
			if err != nil {
				t.Fatal(err)
			}
			if got := v.String(); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}
