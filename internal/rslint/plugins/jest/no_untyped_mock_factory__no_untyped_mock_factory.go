package jest

import (
	jestUtils "github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/utils"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

// Source: eslint-plugin-jest v29.16.6, no-untyped-mock-factory.
var NoUntypedMockFactoryRule = shared.NewRule_no_untyped_mock_factory(shared.Config_no_untyped_mock_factory{
	Name: "jest/no-untyped-mock-factory",
	CanFixCallee: func(ctx rule.RuleContext, node *ast.Node) bool {
		parsed := jestUtils.GetJestCallAnalysis(ctx).ParseFnCall(node)
		if parsed == nil || parsed.Head.Local.Node == nil || ctx.Refs == nil {
			return false
		}
		symbol := ctx.Refs.Resolve(parsed.Head.Local.Node)
		if symbol == nil {
			return true
		}
		if testFramework.IsNamedESMImportSymbolModules(
			symbol,
			[]string{"@jest/globals"},
			[]string{"jest"},
		) {
			return true
		}
		return !utils.IsSymbolDeclaredInFile(symbol, ctx.SourceFile)
	},
	Candidates: func(ctx rule.RuleContext) func(*ast.Node) bool {
		analysis := jestUtils.GetJestCallAnalysis(ctx)
		return func(node *ast.Node) bool {
			// The upstream parser reports only the outer call, including when a
			// mock call is an argument to another call. Keep this rule's contract
			// local rather than changing the parser for its other consumers.
			parent := ast.WalkUpParenthesizedExpressions(node.Parent)
			if parent != nil && (parent.Kind == ast.KindCallExpression || parent.Kind == ast.KindPropertyAccessExpression || parent.Kind == ast.KindElementAccessExpression) {
				return false
			}

			callee := ast.SkipParentheses(node.AsCallExpression().Expression)
			if callee == nil || (callee.Kind != ast.KindPropertyAccessExpression && callee.Kind != ast.KindElementAccessExpression) {
				return false
			}
			parsed := analysis.ParseFnCall(node)
			if parsed == nil || parsed.Kind != jestUtils.JestFnTypeJest || len(parsed.Members) == 0 {
				return false
			}
			member := parsed.Members[len(parsed.Members)-1]
			return member == "mock" || member == "doMock"
		}
	},
})
