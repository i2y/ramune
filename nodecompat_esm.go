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
	if strings.HasSuffix(filename, ".cjs") || strings.HasSuffix(filename, ".cts") {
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
	// Node's module syntax detection takes import.meta too.
	return esmImportRe.MatchString(source) || importcall.UsesImportMeta(source, filename)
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
		// .mjs, .cjs, .mts and .cts force their module kind regardless of
		// CompilerOptions. Rename the feed so tsgo treats it as ambiguous
		// .js or .ts and honours Module=CommonJS.
		switch strings.ToLower(filepath.Ext(feedName)) {
		case ".mjs", ".cjs":
			feedName = strings.TrimSuffix(feedName, filepath.Ext(feedName)) + ".js"
		case ".mts", ".cts":
			feedName = strings.TrimSuffix(feedName, filepath.Ext(feedName)) + ".ts"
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

// goModuleReadFunc returns __go_module_read(path), the source of the file of
// a module, as the CommonJS loader reads it (Node's defaultLoadImpl:
// fs.readFileSync(filename, 'utf8')).
func (r *Runtime) goModuleReadFunc() GoFunc {
	return func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("module read: path required")
		}
		absPath, _ := args[0].(string)
		if err := r.perms.CheckRead(absPath); err != nil {
			return nil, err
		}
		data, err := os.ReadFile(absPath)
		if err != nil {
			return nil, err
		}
		return string(data), nil
	}
}

// goModuleCompileFunc returns __go_module_compile(source, filename, format),
// which compiles the source of a module for the module wrapper, as
// Module.prototype._compile is given it (nodecompat.go). format is the
// format the loader found for the file, or undefined:
//
//   - "commonjs": the source is CommonJS as it is;
//   - "module": an ES module, which becomes CommonJS;
//   - "typescript", "commonjs-typescript", "module-typescript": TypeScript,
//     which loses its types; tsgo's CommonJS emit makes its ESM syntax
//     CommonJS whatever the format says, as Ramune runs TypeScript;
//   - undefined: an ES module if it has ESM syntax, else CommonJS.
//
// In each, import() calls become calls of the module's import function
// (internal/importcall). It returns [code, format], where format is
// "commonjs", "module" (an ES module) or "module-async" (one with top-level
// await, which its CommonJS keeps, for an async module wrapper).
func (r *Runtime) goModuleCompileFunc() GoFunc {
	return func(args []any) (any, error) {
		if len(args) < 2 {
			return nil, fmt.Errorf("module compile: source and filename required")
		}
		source, _ := args[0].(string)
		filename, _ := args[1].(string)
		format := ""
		if len(args) > 2 {
			format, _ = args[2].(string)
		}
		isTS := false
		var isESM bool
		switch format {
		case "commonjs":
		case "module":
			isESM = true
		case "module-typescript":
			isTS, isESM = true, true
		case "commonjs-typescript":
			isTS = true
		case "typescript":
			isTS = true
			isESM = esmImportRe.MatchString(source) || importcall.UsesImportMeta(source, filename)
		default:
			isESM = esmImportRe.MatchString(source) || importcall.UsesImportMeta(source, filename)
		}
		outFormat := "commonjs"
		if isESM {
			outFormat = "module"
			if tsgotranspile.HasTopLevelAwait(source, filename) {
				outFormat = "module-async"
			}
		}

		// import() calls are rewritten before tsgo, whose CommonJS emit would
		// make them require() calls, and so is an ES module's import.meta,
		// which the module's wrapper binds (compileModuleFunction).
		var code string
		if isESM {
			code = importcall.RewriteModule(source, filename, "")
		} else {
			code = importcall.Rewrite(source, filename)
		}
		// One tsgo pass covers both TS type-stripping and ESM->CJS conversion.
		if isTS || isESM {
			var err error
			code, err = transformSource(filename, code, true)
			if err != nil {
				return nil, err
			}
		}

		// The code is a function body in the module wrapper, where a
		// hashbang is not valid syntax.
		return []any{hashbangToComment(code), outFormat}, nil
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
