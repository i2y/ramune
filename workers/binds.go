package workers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/i2y/ramune"
	"github.com/i2y/ramune/internal/namedscript"
)

// installedRuntimes tracks which Runtimes have had the bindings
// installed so Register can be called multiple times with different
// modules on the same Runtime. Later Register calls reuse the Go
// callbacks and only re-exec ExtraEnvJS / refresh SecretsPrefix.
var installedRuntimes sync.Map // *ramune.Runtime → *installedBinds

type installedBinds struct {
	// secretsPrefix is read by __env_list_secrets on every request.
	// Held by pointer so Register calls can update it in place.
	secretsPrefix string
}

// installBindings registers the Go callback functions and JS helpers
// that every Workers-style module depends on. Safe to call repeatedly
// on the same Runtime.
func installBindings(rt *ramune.Runtime, cfg *Config) error {
	if prior, ok := installedRuntimes.Load(rt); ok {
		prior.(*installedBinds).secretsPrefix = cfg.SecretsPrefix
		if cfg.ExtraEnvJS != "" {
			if err := rt.Exec(cfg.ExtraEnvJS); err != nil {
				return fmt.Errorf("workers: re-install extra env JS: %w", err)
			}
		}
		return nil
	}

	b := &installedBinds{secretsPrefix: cfg.SecretsPrefix}
	installedRuntimes.Store(rt, b)

	if err := registerRequestBinds(rt); err != nil {
		return err
	}
	if err := registerResponseBinds(rt); err != nil {
		return err
	}
	if err := registerEnvBinds(rt, b); err != nil {
		return err
	}
	if err := namedscript.ExecInternal(rt, namedscript.Internal, envJSCode); err != nil {
		return fmt.Errorf("workers: install env JS: %w", err)
	}
	// The dispatcher runs as a Workers runtime's native one, which leaves no
	// frames under a handler's.
	if err := namedscript.ExecInternal(rt, namedscript.Dispatcher, fetchDispatchJS); err != nil {
		return fmt.Errorf("workers: install fetch dispatch JS: %w", err)
	}
	// SQLite installs both KV + DB backends; WithKVBackend/WithDBBackend
	// install the relevant one independently. SQLitePath is mutually
	// exclusive with the typed options (validated in Register).
	if cfg.SQLitePath != "" {
		if err := installSQLiteBinds(rt, cfg); err != nil {
			return fmt.Errorf("workers: install sqlite binds: %w", err)
		}
	}
	if cfg.KVBackend != nil {
		if err := installKVBackend(rt, cfg.KVBackend); err != nil {
			return fmt.Errorf("workers: install KV backend: %w", err)
		}
	}
	if cfg.DBBackend != nil {
		if err := installDBBackend(rt, cfg.DBBackend); err != nil {
			return fmt.Errorf("workers: install DB backend: %w", err)
		}
	}
	if cfg.BlobBackend != nil {
		if err := installBlobBackend(rt, cfg.BlobBackend); err != nil {
			return fmt.Errorf("workers: install Blob backend: %w", err)
		}
	}
	if cfg.ExtraEnvJS != "" {
		if err := rt.Exec(cfg.ExtraEnvJS); err != nil {
			return fmt.Errorf("workers: install extra env JS: %w", err)
		}
	}
	return nil
}

// regFunc wraps RegisterFunc with a uniform error prefix used by every
// workers callback installation site.
func regFunc(rt *ramune.Runtime, name string, fn ramune.GoFunc) error {
	if err := rt.RegisterFunc(name, fn); err != nil {
		return fmt.Errorf("workers: RegisterFunc %s: %w", name, err)
	}
	return nil
}

// registerRequestBinds installs the read-side request helpers.
func registerRequestBinds(rt *ramune.Runtime) error {
	if err := regFunc(rt, "__readGoRequestBody", func(args []any) (any, error) {
		state, err := stateFromArgs(args, "__readGoRequestBody")
		if err != nil {
			return nil, err
		}
		if state.r.Body == nil {
			return nil, nil
		}
		data, err := io.ReadAll(state.r.Body)
		if err != nil {
			return nil, fmt.Errorf("__readGoRequestBody: %w", err)
		}
		// Return raw bytes — Ramune marshals []byte to a JS Uint8Array.
		// The dispatch JS hands this directly to the Request constructor,
		// whose BodyInit branch covers Uint8Array. Returning a string
		// here would force the body through UTF-8 decoding and corrupt
		// any non-text payload (image upload, gzip, ...).
		return data, nil
	}); err != nil {
		return err
	}

	// null once the request is gone (its client went away while the
	// request waited for the runtime): the dispatch then skips it.
	return regFunc(rt, "__getGoRequestHeaders", func(args []any) (any, error) {
		state, err := stateFromArgs(args, "__getGoRequestHeaders")
		if err != nil {
			return nil, nil
		}
		headers := make(map[string]any, len(state.r.Header)+1)
		for k, v := range state.r.Header {
			switch len(v) {
			case 0:
			case 1:
				headers[k] = v[0]
			default:
				// Separate Cookie fields (HTTP/2 splits them) are joined with
				// "; " (RFC 9113 section 8.2.3); other fields with ", ".
				sep := ", "
				if k == "Cookie" {
					sep = "; "
				}
				headers[k] = strings.Join(v, sep)
			}
		}
		// Go's net/http parses the Host header into r.Host instead of
		// leaving it in r.Header. Expose it back to JS so workers can
		// match on the Host header the way Cloudflare Workers do.
		if _, exists := headers["Host"]; !exists && state.r.Host != "" {
			headers["Host"] = state.r.Host
		}
		return headers, nil
	})
}

// registerResponseBinds installs the write-side response helpers plus
// the signal-closing __detachResponse used to release the HTTP handler.
func registerResponseBinds(rt *ramune.Runtime) error {
	if err := regFunc(rt, "__detachResponse", func(args []any) (any, error) {
		if reqID, ok := toInt64(argAt(args, 0)); ok {
			if v, ok := requestRegistry.Load(reqID); ok {
				v.(*requestState).signal()
			}
		}
		return nil, nil
	}); err != nil {
		return err
	}

	if err := regFunc(rt, "__writeWorkerResponse", func(args []any) (any, error) {
		state, err := responseState(args, "__writeWorkerResponse")
		if err != nil || state == nil {
			return false, err
		}
		applyHeaders(state, stringArg(args, 2))
		state.writeHeader(intArg(args, 1, 200))
		if body := decodeWorkerBody(argAt(args, 3)); body != "" {
			state.writeBody(body)
		}
		return true, nil
	}); err != nil {
		return err
	}

	if err := regFunc(rt, "__failWorkerResponse", func(args []any) (any, error) {
		state, err := responseState(args, "__failWorkerResponse")
		if err != nil || state == nil {
			return false, err
		}
		state.fail(stringArg(args, 1))
		return true, nil
	}); err != nil {
		return err
	}

	if err := regFunc(rt, "__writeWorkerResponseStart", func(args []any) (any, error) {
		state, err := responseState(args, "__writeWorkerResponseStart")
		if err != nil || state == nil {
			return false, err
		}
		applyHeaders(state, stringArg(args, 2))
		state.writeHeader(intArg(args, 1, 200))
		state.flush()
		return true, nil
	}); err != nil {
		return err
	}

	return regFunc(rt, "__writeWorkerResponseChunk", func(args []any) (any, error) {
		state, err := responseState(args, "__writeWorkerResponseChunk")
		if err != nil || state == nil {
			return false, err
		}
		if text := decodeWorkerBody(argAt(args, 1)); text != "" {
			state.writeBody(text)
			state.flush()
		}
		return true, nil
	})
}

// responseState resolves args[0] to the state of the request a write is
// for, or to nil once the request is gone: its client went away, and
// ServeHTTP returned. A write then returns false instead of throwing, so
// the dispatch stops writing (and cancels a streamed body, as Workers do)
// without an exception that it would report as the handler's.
func responseState(args []any, fn string) (*requestState, error) {
	reqID, ok := toInt64(argAt(args, 0))
	if !ok {
		return nil, fmt.Errorf("%s: missing or invalid reqID", fn)
	}
	v, loaded := requestRegistry.Load(reqID)
	if !loaded {
		return nil, nil
	}
	return v.(*requestState), nil
}

// decodeWorkerBody returns the bytes of a body argument from JS: a string is
// sent as UTF-8, and bytes (an ArrayBuffer or a view, which arrive as a
// []byte copy) as they are. Missing -> empty.
func decodeWorkerBody(v any) string {
	switch b := v.(type) {
	case string:
		return b
	case []byte:
		return string(b)
	}
	return ""
}

// applyHeaders sets the response headers from a JSON list of [name, value]
// pairs. The first value of a name replaces any header the Go handler chain
// set before; later values of that name (Set-Cookie) are added. Malformed
// input is ignored so a broken user-supplied object cannot prevent the
// status write from happening.
func applyHeaders(state *requestState, headersJSON string) {
	if headersJSON == "" || headersJSON == "[]" {
		return
	}
	var pairs [][2]string
	if err := json.Unmarshal([]byte(headersJSON), &pairs); err != nil {
		return
	}
	h := state.w.Header()
	set := make(map[string]bool, len(pairs))
	for _, p := range pairs {
		name := http.CanonicalHeaderKey(p[0])
		if set[name] {
			h.Add(name, p[1])
		} else {
			h.Set(name, p[1])
			set[name] = true
		}
	}
}

// stateFromArgs resolves args[0] to the requestState registered for the
// call's reqID. Used by every response-writing binding.
func stateFromArgs(args []any, fn string) (*requestState, error) {
	reqID, ok := toInt64(argAt(args, 0))
	if !ok {
		return nil, fmt.Errorf("%s: missing or invalid reqID", fn)
	}
	v, loaded := requestRegistry.Load(reqID)
	if !loaded {
		return nil, fmt.Errorf("%s: unknown request id %d", fn, reqID)
	}
	return v.(*requestState), nil
}

// ---- JS-side primitive helpers --------------------------------------

func argAt(args []any, i int) any {
	if i >= len(args) {
		return nil
	}
	return args[i]
}

func toInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int64:
		return n, true
	case int:
		return int64(n), true
	}
	return 0, false
}

func intArg(args []any, i, def int) int {
	if n, ok := toInt64(argAt(args, i)); ok {
		return int(n)
	}
	return def
}

func stringArg(args []any, i int) string {
	if s, ok := argAt(args, i).(string); ok {
		return s
	}
	return ""
}
