// Package importcall makes the import() calls of a JavaScript or TypeScript
// source (ECMAScript's ImportCall) calls of a function, which Ramune's module
// system implements (nodecompat.go): neither engine loads a module for
// import() in a script, as Node.js's loader does for its CommonJS modules and
// scripts. In an ES module, which Ramune runs as a script, it makes each
// import.meta (ECMAScript's ImportMeta) a call of a function that returns
// the module's import.meta object.
package importcall

import (
	"regexp"
	"slices"
	"strings"

	"github.com/i2y/ramune/internal/sourcemap"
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

// MetaBinding is the name of the function each import.meta of an ES module
// becomes a call of (RewriteModule, RewriteMeta). The wrapper of a module
// that the loader compiles binds it to a function that returns the
// module's import.meta object, and the entry function of a program to one
// that returns the import.meta object of the module of the file it is
// called with (nodecompat.go).
const MetaBinding = "__ramuneMeta"

// keyword is what Rewrite replaces in each import() call.
const keyword = "import"

// candidate matches what an import() call starts with: the keyword, then
// white space, a comment or the parenthesis. A source without a match has
// no import() call, and needs no parse.
var candidate = regexp.MustCompile(`\bimport\s*(?:\(|/[/*])`)

// metaCandidate matches what an import.meta starts with: the keyword, then
// white space, a comment or the dot. A source without a match has no
// import.meta.
var metaCandidate = regexp.MustCompile(`\bimport\s*(?:\.|/[/*])`)

// Rewrite returns source, the source of the file fileName (whose extension
// says whether it is TypeScript), with the keyword of each import() call
// replaced by Binding: import(specifier) and import(specifier, options)
// become calls of Binding with the same arguments. A source that does not
// parse, or that has Binding in it, is returned as it is, so its import()
// calls stay; so does an import() call that is not valid syntax (no
// argument, more than two, or a spread argument), which the engine then
// reports as a SyntaxError, as it does without Ramune.
func Rewrite(source, fileName string) string {
	rewritten, _ := RewriteWithEdits(source, fileName)
	return rewritten
}

// RewriteWithEdits is Rewrite and reports the edits it made, in increasing
// order of offset, for mapping positions in the rewritten source back to
// the source.
func RewriteWithEdits(source, fileName string) (string, []Edit) {
	if !candidate.MatchString(source) {
		return source, nil
	}
	return rewrite(source, fileName, true, false, false, "")
}

// RewriteModule returns source, the source of the ES module of the file
// fileName, with its import() calls rewritten as Rewrite rewrites them,
// each import.meta replaced by a call of MetaBinding with metaArguments, the
// source text of the call's arguments (empty for none), and its own uses of
// the names a CommonJS module's wrapper binds (exports, require, module,
// __filename, __dirname) renamed, as an ES module has none of those
// bindings (scope.go). A source that has MetaBinding in it keeps its
// import.meta, and one that has Binding in it its import() calls; one that
// does not parse is returned as it is.
func RewriteModule(source, fileName, metaArguments string) string {
	rewritten, _ := RewriteModuleWithEdits(source, fileName, metaArguments)
	return rewritten
}

// RewriteModuleWithEdits is RewriteModule and reports its edits, as
// RewriteWithEdits does.
func RewriteModuleWithEdits(source, fileName, metaArguments string) (string, []Edit) {
	calls, meta, scope := candidate.MatchString(source), metaCandidate.MatchString(source), commonJSCandidate.MatchString(source)
	if !calls && !meta && !scope {
		return source, nil
	}
	return rewrite(source, fileName, calls, meta, scope, metaArguments)
}

// RewriteMeta returns source, the source of the ES module of the file
// fileName, with each import.meta replaced as RewriteModule replaces it,
// and its import() calls as they are: for the files of a bundle, whose
// import() calls the bundler handles.
func RewriteMeta(source, fileName, metaArguments string) string {
	if !metaCandidate.MatchString(source) {
		return source
	}
	rewritten, _ := rewrite(source, fileName, false, true, false, metaArguments)
	return rewritten
}

// UsesImportMeta reports whether source, the source of the file fileName,
// parses and has an import.meta: syntax that only a module may have, which
// makes Node.js run a file whose format nothing else decides as an ES
// module (its module syntax detection).
func UsesImportMeta(source, fileName string) bool {
	if !metaCandidate.MatchString(source) {
		return false
	}
	file := parse(source, fileName)
	if file == nil {
		return false
	}
	found := false
	var visit func(*ast.Node) bool
	visit = func(node *ast.Node) bool {
		if isImportMeta(node) {
			found = true
			return true
		}
		return node.ForEachChild(visit)
	}
	file.AsNode().ForEachChild(visit)
	return found
}

// Edit replaces source[Start:End] with Text. The offsets are byte offsets
// in the source the rewrite was given.
type Edit = sourcemap.Edit

// rewrite returns source with the keyword of each import() call replaced
// by Binding, when calls is true, each import.meta by a call of MetaBinding
// with metaArguments, when meta is true, and the module's own uses of the
// CommonJS names renamed, when scope is true; a binding's name in source
// turns its replacements off.
func rewrite(source, fileName string, calls, meta, scope bool, metaArguments string) (string, []Edit) {
	calls = calls && !strings.Contains(source, Binding)
	meta = meta && !strings.Contains(source, MetaBinding)
	var fresh map[string]string
	if scope {
		fresh = freshNames(source)
	}
	if !calls && !meta && fresh == nil {
		return source, nil
	}
	edits := findEdits(source, fileName, calls, meta, MetaBinding+"("+metaArguments+")", fresh)
	if len(edits) == 0 {
		return source, nil
	}
	var b strings.Builder
	b.Grow(len(source) + len(edits)*len(MetaBinding))
	last := 0
	for _, e := range edits {
		b.WriteString(source[last:e.Start])
		b.WriteString(e.Text)
		last = e.End
	}
	b.WriteString(source[last:])
	return b.String(), edits
}

// parse parses source, the source of the file fileName, or returns nil
// when it does not parse.
func parse(source, fileName string) *ast.SourceFile {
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
	return file
}

// findEdits returns the replacements, in increasing order of offset, of
// the keyword of each import() call, when calls is true, of each
// import.meta with metaCall, when meta is true, and of the module's own
// uses of the CommonJS names that fresh renames (scopeEdits); none when
// source does not parse.
func findEdits(source, fileName string, calls, meta bool, metaCall string, fresh map[string]string) []Edit {
	file := parse(source, fileName)
	if file == nil {
		return nil
	}
	var edits []Edit
	if fresh != nil {
		edits = scopeEdits(file, source, fresh)
	}
	var visit func(*ast.Node) bool
	visit = func(node *ast.Node) bool {
		switch {
		case calls && node.Kind == ast.KindCallExpression && node.Expression().Kind == ast.KindImportKeyword && validArguments(node.Arguments()):
			offset := scanner.GetTokenPosOfNode(node.Expression(), file, false)
			if offset >= 0 && offset+len(keyword) <= len(source) && source[offset:offset+len(keyword)] == keyword {
				edits = append(edits, Edit{Start: offset, End: offset + len(keyword), Text: Binding})
			}
		case meta && isImportMeta(node):
			// The keyword, the dot, the name, and what is between them.
			offset := scanner.GetTokenPosOfNode(node, file, false)
			end := node.End()
			if offset >= 0 && offset+len(keyword) <= end && end <= len(source) && source[offset:offset+len(keyword)] == keyword {
				edits = append(edits, Edit{Start: offset, End: end, Text: metaCall})
			}
			return false
		}
		node.ForEachChild(visit)
		return false
	}
	file.AsNode().ForEachChild(visit)
	slices.SortFunc(edits, func(a, b Edit) int { return a.Start - b.Start })
	return edits
}

// isImportMeta reports whether node is an import.meta.
func isImportMeta(node *ast.Node) bool {
	return node.Kind == ast.KindMetaProperty && node.AsMetaProperty().KeywordToken == ast.KindImportKeyword && node.Text() == "meta"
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
