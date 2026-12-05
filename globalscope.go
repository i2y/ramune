package ramune

// userAgent is navigator.userAgent. ECMA-429 (WinterTC Minimum Common Web
// API) §7 recommends a single product token without a version, so that code
// identifies the runtime rather than parsing a version out of it.
const userAgent = "Ramune"

// installGlobalScope defines the global scope members that ECMA-429 §5.2
// lists and no other installer provides: self, and navigator when Node.js
// compatibility (which has its own navigator) is off. Must be called with
// rt.mu held.
func (r *Runtime) installGlobalScope() error {
	return r.execLocked(`(function() {
	// self is the global object. Like Window's [Replaceable] self, assigning
	// to it replaces the accessor with a data property.
	if (!Object.prototype.hasOwnProperty.call(globalThis, 'self')) {
		Object.defineProperty(globalThis, 'self', {
			get: function() { return globalThis; },
			set: function(v) {
				Object.defineProperty(globalThis, 'self', { value: v, writable: true, enumerable: true, configurable: true });
			},
			enumerable: true,
			configurable: true
		});
	}
	if (typeof globalThis.navigator === 'undefined') {
		globalThis.navigator = { userAgent: ` + jsQuoteName(userAgent) + ` };
	}
})();`)
}
