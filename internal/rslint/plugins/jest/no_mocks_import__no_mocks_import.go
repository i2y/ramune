package jest

import (
	"fmt"
	"slices"
	"strings"

	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
)

var mocksDirName = "__mocks__"

// Message Builder

func buildNoManualImportErrorMessage() rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "noManualImport",
		Description: fmt.Sprintf("Mocks should not be manually imported from a %s directory. Instead use `jest.mock` and import from the original module path", mocksDirName),
	}
}

func isMocksImportPath(path string) bool {
	return slices.Contains(strings.Split(path, "/"), mocksDirName)
}

func isStringNode_no_mocks_import(node *ast.Node) bool {
	return node.Kind == ast.KindStringLiteral || node.Kind == ast.KindNoSubstitutionTemplateLiteral
}

var NoMocksImportRule = rule.Rule{
	Name: "jest/no-mocks-import",
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		return rule.RuleListeners{
			ast.KindImportDeclaration: func(node *ast.Node) {
				if isMocksImportPath(node.AsImportDeclaration().ModuleSpecifier.Text()) {
					ctx.ReportNode(node, buildNoManualImportErrorMessage())
				}
			},
			ast.KindCallExpression: func(node *ast.Node) {
				callExpr := node.AsCallExpression().Expression
				if callExpr.Kind != ast.KindIdentifier {
					return
				}

				callee := callExpr.AsIdentifier()
				if callee == nil || callee.Text != "require" {
					return
				}

				arguments := node.Arguments()
				if len(arguments) == 0 {
					return
				}

				firstArg := arguments[0]
				if firstArg != nil && isStringNode_no_mocks_import(firstArg) && isMocksImportPath(firstArg.Text()) {
					ctx.ReportNode(firstArg, buildNoManualImportErrorMessage())
				}
			},
		}
	},
}
