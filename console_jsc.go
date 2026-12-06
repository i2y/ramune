//go:build !ekuma

package ramune

// installConsoleHooksLocked installs the backend-specific inspection hooks.
// The JavaScriptCore C API does not expose a Promise's state. The backend
// marker lets the inspect port convert JavaScriptCore's native stack syntax;
// the port reads and deletes it during installation.
func (r *Runtime) installConsoleHooksLocked() error {
	return r.execLocked("globalThis.__go_console_backend = 'jsc';")
}
