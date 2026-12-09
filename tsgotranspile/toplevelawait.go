package tsgotranspile

import (
	"strings"

	"github.com/i2y/ramune/internal/tsgo/ast"
	"github.com/i2y/ramune/internal/tsgo/core"
	"github.com/i2y/ramune/internal/tsgo/parser"
	"github.com/i2y/ramune/internal/tsgo/scanner"
	"github.com/i2y/ramune/internal/tsgo/tspath"
)

// HasTopLevelAwait reports whether source has an await at its top level:
// an await expression, a for-await loop, or an await-using declaration that
// is not inside a function, method, accessor, constructor, class static
// block, or class field initializer. The source is parsed as a module even
// when it has no import or export declarations.
func HasTopLevelAwait(source, fileName string) bool {
	_, _, found := TopLevelAwaitLocation(source, fileName)
	return found
}

// TopLevelAwaitLocation returns the line (from 1) and UTF-16 column of the
// first top-level await of source, where Node's module machinery would
// report one that never settles. The boolean is false when source has no
// top-level await.
func TopLevelAwaitLocation(source, fileName string) (line, column int, found bool) {
	node, file := findTopLevelAwait(source, fileName)
	if node == nil {
		return 0, 0, false
	}
	pos := scanner.GetTokenPosOfNode(node, file, false)
	line0, character := scanner.GetECMALineAndUTF16CharacterOfPosition(file, pos)
	return line0 + 1, int(character), true
}

// findTopLevelAwait returns the first top-level await node of source, or
// nil. The source is parsed as a module even when it has no import or
// export declarations.
func findTopLevelAwait(source, fileName string) (*ast.Node, *ast.SourceFile) {
	// Each form contains the keyword, which cannot be written with escapes,
	// so a source without it needs no parse.
	if !strings.Contains(source, "await") {
		return nil, nil
	}
	scriptKind := core.GetScriptKindFromFileName(fileName)
	if scriptKind == core.ScriptKindJSON {
		return nil, nil
	}
	if scriptKind == core.ScriptKindUnknown {
		// The CLI's stdin entry is named "-". It is treated as JavaScript by
		// the rest of the run path, which has no way to spell a TS extension
		// for stdin.
		scriptKind = core.ScriptKindJS
	}
	if fileName == "" {
		fileName = "input.js"
	}
	absoluteName := tspath.GetNormalizedAbsolutePath(fileName, "/")

	file := parser.ParseSourceFile(ast.SourceFileParseOptions{
		FileName: absoluteName,
		Path:     tspath.Path(absoluteName),
		ExternalModuleIndicatorOptions: ast.ExternalModuleIndicatorOptions{
			Force: true,
		},
	}, source, scriptKind)
	if len(file.Diagnostics()) != 0 {
		return nil, nil
	}

	var found *ast.Node
	var visit func(*ast.Node) bool
	visitOuterMemberParts := func(node *ast.Node) bool {
		if modifiers := node.Modifiers(); modifiers != nil {
			for _, modifier := range modifiers.Nodes {
				if visit(modifier) {
					return true
				}
			}
		}
		if name := node.Name(); name != nil {
			return visit(name)
		}
		return false
	}

	visit = func(node *ast.Node) bool {
		if node == nil || found != nil {
			return found != nil
		}

		if node.Kind == ast.KindAwaitExpression || ast.IsVarAwaitUsing(node) {
			found = node
			return true
		}
		if node.Kind == ast.KindForOfStatement && node.AsForInOrOfStatement().AwaitModifier != nil {
			found = node.AsForInOrOfStatement().AwaitModifier
			return true
		}

		switch node.Kind {
		case ast.KindMethodDeclaration, ast.KindGetAccessor, ast.KindSetAccessor:
			// A computed method or accessor name is evaluated with the class
			// or object literal itself, but its type parameters, parameters,
			// and body belong to the function boundary.
			return visitOuterMemberParts(node)
		case ast.KindPropertyDeclaration:
			// Likewise, a computed class-field name is outside the field's
			// initializer boundary. The initializer itself is not top level.
			return visitOuterMemberParts(node)
		case ast.KindClassStaticBlockDeclaration:
			return false
		default:
			if ast.IsFunctionLike(node) {
				return false
			}
		}

		return node.ForEachChild(visit)
	}

	visit(file.AsNode())
	return found, file
}
