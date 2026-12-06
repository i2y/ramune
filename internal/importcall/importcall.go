// Package importcall makes the import() calls of a JavaScript or TypeScript
// source (ECMAScript's ImportCall) calls of a function, which Ramune's module
// system implements (nodecompat.go): neither engine loads a module for
// import() in a script, as Node.js's loader does for its CommonJS modules and
// scripts.
package importcall

import (
	"regexp"
	"slices"
	"strings"

	"github.com/i2y/ramune/internal/tsgo/ast"
	"github.com/i2y/ramune/internal/tsgo/core"
	"github.com/i2y/ramune/internal/tsgo/parser"
	"github.com/i2y/ramune/internal/tsgo/scanner"
	"github.com/i2y/ramune/internal/tsgo/tspath"
)

// Binding is the name of the function each import() call becomes a call of.
// The wrapper of a module binds it to the module's own import function, and
// the global object of a Runtime made with NodeCompat has one for the
// program's scripts.
const Binding = "__ramuneImport"

// keyword is what Rewrite replaces in each import() call.
const keyword = "import"

// candidate matches what an import() call starts with: the keyword, then
// white space, a comment or the parenthesis. A source without a match has
// no import() call, and needs no parse.
var candidate = regexp.MustCompile(`\bimport\s*(?:\(|/[/*])`)

// Rewrite returns source, the source of the file fileName (whose extension
// says whether it is TypeScript), with the keyword of each import() call
// replaced by Binding: import(specifier) and import(specifier, options)
// become calls of Binding with the same arguments. A source that does not
// parse, or that has Binding in it, is returned as it is, so its import()
// calls stay; so does an import() call that is not valid syntax (no
// argument, more than two, or a spread argument), which the engine then
// reports as a SyntaxError, as it does without Ramune.
func Rewrite(source, fileName string) string {
	if !candidate.MatchString(source) || strings.Contains(source, Binding) {
		return source
	}
	offsets := calls(source, fileName)
	if len(offsets) == 0 {
		return source
	}
	var b strings.Builder
	b.Grow(len(source) + len(offsets)*(len(Binding)-len(keyword)))
	last := 0
	for _, offset := range offsets {
		b.WriteString(source[last:offset])
		b.WriteString(Binding)
		last = offset + len(keyword)
	}
	b.WriteString(source[last:])
	return b.String()
}

// calls returns the byte offsets in source of the keyword of each import()
// call, in increasing order, or none when source does not parse.
func calls(source, fileName string) []int {
	scriptKind := core.GetScriptKindFromFileName(fileName)
	switch scriptKind {
	case core.ScriptKindJSON:
		return nil
	case core.ScriptKindUnknown:
		// Entries without a file name ([stdin], [worker eval]) and bundles
		// are JavaScript.
		scriptKind = core.ScriptKindJS
	}
	if fileName == "" {
		fileName = "input.js"
	}
	absoluteName := tspath.GetNormalizedAbsolutePath(fileName, "/")
	file := parser.ParseSourceFile(ast.SourceFileParseOptions{
		FileName: absoluteName,
		Path:     tspath.Path(absoluteName),
	}, source, scriptKind)
	if len(file.Diagnostics()) != 0 {
		return nil
	}

	var offsets []int
	var visit func(*ast.Node) bool
	visit = func(node *ast.Node) bool {
		if node.Kind == ast.KindCallExpression && node.Expression().Kind == ast.KindImportKeyword && validArguments(node.Arguments()) {
			offset := scanner.GetTokenPosOfNode(node.Expression(), file, false)
			if offset >= 0 && offset+len(keyword) <= len(source) && source[offset:offset+len(keyword)] == keyword {
				offsets = append(offsets, offset)
			}
		}
		node.ForEachChild(visit)
		return false
	}
	file.AsNode().ForEachChild(visit)
	slices.Sort(offsets)
	return offsets
}

// validArguments reports whether arguments are those of a valid import()
// call: a specifier and, optionally, options, none of them spread.
func validArguments(arguments []*ast.Node) bool {
	if len(arguments) < 1 || len(arguments) > 2 {
		return false
	}
	for _, argument := range arguments {
		if argument.Kind == ast.KindSpreadElement {
			return false
		}
	}
	return true
}
