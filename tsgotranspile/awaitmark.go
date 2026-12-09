package tsgotranspile

import (
	"fmt"
	"sort"
	"strings"

	"github.com/i2y/ramune/internal/sourcemap"
	"github.com/i2y/ramune/internal/tsgo/ast"
	"github.com/i2y/ramune/internal/tsgo/core"
	"github.com/i2y/ramune/internal/tsgo/parser"
	"github.com/i2y/ramune/internal/tsgo/scanner"
	"github.com/i2y/ramune/internal/tsgo/tspath"
)

// MarkTopLevelAwaits rewrites each top-level await expression of source to
// call binding with the await's original line (from 1) and UTF-16 column
// before its operand evaluates: await x becomes
// await (binding(line, column), x). The module wrapper binds binding to the
// loader's pending-await recorder. A source containing binding already, or
// one that does not parse, is returned unchanged.
func MarkTopLevelAwaits(source, fileName, binding string) string {
	marked, _ := MarkTopLevelAwaitsWithEdits(source, fileName, binding)
	return marked
}

// MarkTopLevelAwaitsWithEdits is MarkTopLevelAwaits and reports its
// insertions, in increasing order of offset, for mapping positions in the
// marked source back to the source.
func MarkTopLevelAwaitsWithEdits(source, fileName, binding string) (string, []sourcemap.Edit) {
	if !strings.Contains(source, "await") || strings.Contains(source, binding) {
		return source, nil
	}
	scriptKind := core.GetScriptKindFromFileName(fileName)
	if scriptKind == core.ScriptKindUnknown || scriptKind == core.ScriptKindJSON {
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
		return source, nil
	}

	type awaitEdit struct {
		keywordEnd int
		exprStart  int
		exprEnd    int
		line       int
		column     int
	}
	var edits []awaitEdit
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
		if node == nil {
			return false
		}
		if node.Kind == ast.KindAwaitExpression {
			expression := node.AsAwaitExpression().Expression
			keywordPos := scanner.GetTokenPosOfNode(node, file, false)
			exprStart := scanner.GetTokenPosOfNode(expression, file, false)
			line0, character := scanner.GetECMALineAndUTF16CharacterOfPosition(file, keywordPos)
			edits = append(edits, awaitEdit{
				keywordEnd: keywordPos + len("await"),
				exprStart:  exprStart,
				exprEnd:    expression.End(),
				line:       line0 + 1,
				column:     int(character),
			})
			// The operand can itself contain an await (await await x), which
			// is still top-level for the module's evaluation.
			visit(expression)
			return false
		}
		switch node.Kind {
		case ast.KindMethodDeclaration, ast.KindGetAccessor, ast.KindSetAccessor:
			return visitOuterMemberParts(node)
		case ast.KindPropertyDeclaration:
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
	if len(edits) == 0 {
		return source, nil
	}

	// Apply edits from the end so positions of earlier ones stay valid. The
	// opening text goes immediately after await and the close after the
	// await expression's operand.
	sort.Slice(edits, func(i, j int) bool {
		if edits[i].exprEnd != edits[j].exprEnd {
			return edits[i].exprEnd > edits[j].exprEnd
		}
		return edits[i].keywordEnd > edits[j].keywordEnd
	})
	out := source
	positionEdits := make([]sourcemap.Edit, 0, len(edits)*2)
	for _, edit := range edits {
		if edit.keywordEnd > edit.exprStart || edit.exprStart > edit.exprEnd || edit.exprEnd > len(out) {
			return source, nil
		}
		open := " (" + binding + "(" + fmt.Sprintf("%d", edit.line) + "," + fmt.Sprintf("%d", edit.column) + "),"
		// Positions are in the original source. Applying from the end means
		// edit positions still index the current output when edits do not
		// overlap; nested awaits are handled by applying the inner close
		// before the outer insertion at the same end.
		out = out[:edit.exprEnd] + ")" + out[edit.exprEnd:]
		out = out[:edit.keywordEnd] + open + out[edit.keywordEnd:]
		positionEdits = append(positionEdits,
			sourcemap.Edit{Start: edit.keywordEnd, End: edit.keywordEnd, Text: open},
			sourcemap.Edit{Start: edit.exprEnd, End: edit.exprEnd, Text: ")"})
	}
	sort.Slice(positionEdits, func(i, j int) bool {
		if positionEdits[i].Start != positionEdits[j].Start {
			return positionEdits[i].Start < positionEdits[j].Start
		}
		return len(positionEdits[i].Text) > len(positionEdits[j].Text)
	})
	return out, positionEdits
}
