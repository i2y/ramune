// Package modformat decides whether a program's entry file is an ES module
// or a CommonJS one, as the ramune command decides it for ramune run and
// ramune compile, which bundles an ES module entry as an ES module.
package modformat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"

	"github.com/i2y/ramune/internal/importcall"
)

// moduleSyntax matches the import and export statements that make a file
// an ES module by its syntax.
var moduleSyntax = regexp.MustCompile(`(?m)^\s*(import\s+|export\s+(default\s+|const\s+|function\s+|class\s+|let\s+|var\s+|\{))`)

// IsESM reports whether the file filename, of code, is an ES module: a .mjs
// file, or one that is not a .cjs or .cts file and that its package scope's
// "type": "module" or its syntax (import and export statements,
// import.meta) makes one. The filename "-" is standard input, which has no
// package scope.
func IsESM(filename string, code []byte) bool {
	switch filepath.Ext(filename) {
	case ".mjs":
		return true
	case ".cjs", ".cts":
		return false
	}
	if filename != "-" && PackageScopeType(filename) == "module" {
		return true
	}
	// Node's module syntax detection takes import.meta too.
	src := string(code)
	return moduleSyntax.MatchString(src) || importcall.UsesImportMeta(src, filename)
}

// IsTypeScriptModule reports whether the TypeScript file filename, of code,
// is an ES module: a .mts file, or one that is not a .cts file and that the
// package's type or its syntax makes one (IsESM).
func IsTypeScriptModule(filename string, code []byte) bool {
	switch filepath.Ext(filename) {
	case ".mts":
		return true
	case ".cts":
		return false
	}
	return IsESM(filename, code)
}

// PackageScopeType returns the "type" field of the package.json of the
// package scope of the file filename, which Node's GetPackageScopeConfig
// finds: the first package.json in the file's directory or a parent of it,
// up to the root, but not one directly inside a node_modules directory. It
// returns "" when there is none, or when that package.json has no "type"
// or does not parse.
func PackageScopeType(filename string) string {
	abs, err := filepath.Abs(filename)
	if err != nil {
		return ""
	}
	for dir := filepath.Dir(abs); filepath.Base(dir) != "node_modules"; {
		if data, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
			var pkg struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &pkg) != nil {
				return ""
			}
			return pkg.Type
		}
		// The root is its own parent: filepath.Dir of "/" is "/", and of
		// a volume such as `C:\` that volume.
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}
