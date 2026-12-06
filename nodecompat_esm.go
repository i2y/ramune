package ramune

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/i2y/ramune/internal/cjslexer"
	"github.com/i2y/ramune/internal/importcall"
	"github.com/i2y/ramune/internal/tsgo/core"
	"github.com/i2y/ramune/tsgotranspile"
)

var esmImportRe = regexp.MustCompile(`(?m)^\s*(import\s+|export\s+(default\s+|const\s+|function\s+|class\s+|let\s+|var\s+|\{))`)

func isESMSource(filename, source string) bool {
	if strings.HasSuffix(filename, ".mjs") {
		return true
	}
	if strings.HasSuffix(filename, ".cjs") {
		return false
	}
	// Walk parent directories for package.json "type": "module".
	dir := filepath.Dir(filename)
	for {
		pkgJSON := filepath.Join(dir, "package.json")
		if data, err := os.ReadFile(pkgJSON); err == nil {
			var pkg struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &pkg) == nil && pkg.Type == "module" {
				return true
			}
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return esmImportRe.MatchString(source)
}

// transformSource runs tsgo's TS->JS emit on source. When commonJS is
// true, ESM syntax is converted to CJS (module.exports / require); when
// false, module shape is preserved. tsgo's CommonJS emit makes import()
// calls require() calls, so a caller that wants Node's import() rewrites
// them first (internal/importcall).
func transformSource(filename, source string, commonJS bool) (string, error) {
	module := core.ModuleKindPreserve
	feedName := filepath.Base(filename)
	if commonJS {
		module = core.ModuleKindCommonJS
		// .mjs / .cjs force their module kind regardless of CompilerOptions.
		// Rename the feed so tsgo treats it as ambiguous .js and honours
		// Module=CommonJS. The source content is plain JS in either case.
		switch strings.ToLower(filepath.Ext(feedName)) {
		case ".mjs", ".cjs":
			feedName = strings.TrimSuffix(feedName, filepath.Ext(feedName)) + ".js"
		}
	}
	r, err := tsgotranspile.Transpile(source, tsgotranspile.Options{
		FileName:               feedName,
		Target:                 tsgoTarget(),
		Module:                 module,
		ExperimentalDecorators: true,
	})
	if err != nil {
		return "", fmt.Errorf("transform %s: %w", filepath.Base(filename), err)
	}
	if e := tsgotranspile.FirstError(r.Diagnostics); e != nil {
		return "", fmt.Errorf("transform %s: %w", filepath.Base(filename), e)
	}
	return r.JS, nil
}

// goLoadModuleFunc returns __go_load_module(path), which reads the file of a
// module and compiles it for the module wrapper (nodecompat.go): TypeScript
// loses its types and an ES module becomes CommonJS, and import() calls
// become calls of the module's import function (internal/importcall). It
// returns [code, format], where format is "json", "commonjs", "module" (an
// ES module) or "module-async" (one with top-level await, which its
// CommonJS keeps, for an async module wrapper).
func (r *Runtime) goLoadModuleFunc() GoFunc {
	return func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("load: path required")
		}
		absPath, _ := args[0].(string)

		if err := r.perms.CheckRead(absPath); err != nil {
			return nil, err
		}
		data, err := os.ReadFile(absPath)
		if err != nil {
			return nil, err
		}
		source := string(data)

		ext := filepath.Ext(absPath)
		if ext == ".json" {
			return []any{source, "json"}, nil
		}

		isTS := ext == ".ts" || ext == ".tsx"
		isESM := isESMSource(absPath, source)
		format := "commonjs"
		if isESM {
			format = "module"
			if tsgotranspile.HasTopLevelAwait(source, absPath) {
				format = "module-async"
			}
		}

		// import() calls are rewritten before tsgo, whose CommonJS emit would
		// make them require() calls.
		source = importcall.Rewrite(source, absPath)
		// One tsgo pass covers both TS type-stripping and ESM->CJS conversion.
		// require() is a CJS context, so any TS file loaded here must emit CJS
		// regardless of whether the source happens to use ESM syntax.
		if isTS || isESM {
			source, err = transformSource(absPath, source, isTS || isESM)
			if err != nil {
				return nil, err
			}
		}

		// The code is a function body in the module wrapper, where a
		// hashbang is not valid syntax.
		return []any{hashbangToComment(source), format}, nil
	}
}

// goCJSParseFunc returns __go_cjs_parse(path, imported), which reads the file
// of a CommonJS module and returns [exports, reexports]: the names of the
// exports and the specifiers of the re-exported modules that Node's lexer
// (internal/cjslexer) finds in its source, for the namespace import() makes
// of the module (cjsPreparseModuleExports in Node's translators.js). A source
// the lexer cannot parse has neither.
//
// The source is what Node lexes. The module import() loads (imported is true)
// is decoded as Node's ESM loader decodes it, with TextDecoder, which drops a
// byte order mark, and a TypeScript module loses its types. A module it
// re-exports is read as require reads files, the byte order mark kept, and
// as it is.
func (r *Runtime) goCJSParseFunc() GoFunc {
	return func(args []any) (any, error) {
		if len(args) < 2 {
			return nil, fmt.Errorf("cjs parse: path and imported required")
		}
		absPath, _ := args[0].(string)
		imported, _ := args[1].(bool)

		if err := r.perms.CheckRead(absPath); err != nil {
			return nil, err
		}
		data, err := os.ReadFile(absPath)
		if err != nil {
			return nil, err
		}
		if imported {
			data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
		}
		source := wellFormedUTF8(data)
		if ext := filepath.Ext(absPath); imported && (ext == ".ts" || ext == ".tsx") {
			source, err = transformSource(absPath, source, true)
			if err != nil {
				return nil, err
			}
		}

		exports, reexports, ok := cjslexer.Parse(source)
		if !ok {
			return []any{[]any{}, []any{}}, nil
		}
		return []any{lexedNames(exports), lexedNames(reexports)}, nil
	}
}

// wellFormedUTF8 returns data as UTF-8 with each ill-formed sequence replaced
// by U+FFFD, as V8 and TextDecoder decode it.
func wellFormedUTF8(data []byte) string {
	if utf8.Valid(data) {
		return string(data)
	}
	text, _, _ := decodeUTF8WHATWG(data, true)
	return text
}

// lexedNames returns the strings V8 makes of names, which the lexer gives as
// bytes: an escape in a string literal can make one that is not UTF-8.
func lexedNames(names []string) []any {
	out := make([]any, len(names))
	for i, name := range names {
		out[i] = wellFormedUTF8([]byte(name))
	}
	return out
}
