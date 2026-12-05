package jest

import (
	"slices"
	"strings"

	"github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

func isPendingCall(node *ast.Node, ctx rule.RuleContext) bool {
	if node == nil || node.Kind != ast.KindCallExpression {
		return false
	}

	callExpr := node.AsCallExpression()
	if callExpr == nil || callExpr.Expression == nil || callExpr.Expression.Kind != ast.KindIdentifier {
		return false
	}

	identifier := callExpr.Expression.AsIdentifier()
	if identifier == nil || identifier.Text != "pending" {
		return false
	}

	if ctx.TypeChecker == nil {
		return true
	}

	symbol := ctx.TypeChecker.GetSymbolAtLocation(callExpr.Expression)
	if symbol == nil {
		return true
	}

	for _, decl := range symbol.Declarations {
		if decl == nil {
			continue
		}
		if decl.Kind != ast.KindImportSpecifier {
			return false
		}

		importDecl := utils.FindImportDeclaration(decl)
		if importDecl == nil || importDecl.ModuleSpecifier == nil {
			return false
		}

		return importDecl.ModuleSpecifier.Text() == "@jest/globals"
	}

	return true
}

var NoDisabledTestsRule = shared.NewRule_no_disabled_tests(shared.Config_no_disabled_tests{
	Name: "jest/no-disabled-tests",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_no_disabled_tests {
		analysis := utils.GetJestCallAnalysis(ctx)
		return shared.Runtime_no_disabled_tests{
			Parse: func(node *ast.Node) *shared.ParsedCall_no_disabled_tests {
				parsed := analysis.ParseFnCall(node)
				if parsed == nil {
					return nil
				}
				return &shared.ParsedCall_no_disabled_tests{
					Call: &parsed.ParsedCall,
					HasSkip: strings.HasPrefix(parsed.Name, "x") ||
						slices.Contains(parsed.Members, "skip"),
					HasTodo: slices.Contains(parsed.Members, "todo"),
				}
			},
			IsStandaloneSkippedCall: func(node *ast.Node) bool {
				return isPendingCall(node, ctx)
			},
		}
	},
})
