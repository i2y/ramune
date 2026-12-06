package ramune

// vmJSSource is the JavaScript side of the vm module. Each backend registers
// __go_vm_create_context, __go_vm_run_in_context and __go_vm_close_context:
// a context is a separate global environment, identified by a number, and
// the result of runInContext comes back as a boolean, a number, a string,
// or for an object its JSON, which the JavaScript side parses.
func vmJSSource() string {
	return `
(function() {
	var vm = {
		createContext: function(sandbox) {
			var id = __go_vm_create_context();
			return { _vmContextId: id, _sandbox: sandbox || {} };
		},

		runInContext: function(code, context, opts) {
			if (!context || !context._vmContextId) {
				throw new TypeError('vm.runInContext: invalid context (use vm.createContext())');
			}
			var result = __go_vm_run_in_context(String(code), context._vmContextId);
			if (typeof result === 'string') {
				try { var parsed = JSON.parse(result); if (typeof parsed === 'object' && parsed !== null) return parsed; } catch(e) {}
			}
			return result;
		},

		runInNewContext: function(code, sandbox, opts) {
			var ctx = vm.createContext(sandbox);
			try {
				return vm.runInContext(code, ctx, opts);
			} finally {
				__go_vm_close_context(ctx._vmContextId);
			}
		},

		Script: function(code) {
			this._code = code;
		}
	};

	vm.Script.prototype.runInContext = function(context, opts) {
		return vm.runInContext(this._code, context, opts);
	};
	vm.Script.prototype.runInNewContext = function(sandbox, opts) {
		return vm.runInNewContext(this._code, sandbox, opts);
	};

	var ramuneUtil = globalThis.__ramuneUtil;
	if (ramuneUtil && typeof ramuneUtil.setBuiltinModule === 'function') ramuneUtil.setBuiltinModule('vm', vm);
})();
`
}
