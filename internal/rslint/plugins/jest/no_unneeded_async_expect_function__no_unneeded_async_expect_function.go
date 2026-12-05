package jest

import (
	"slices"

	jestUtils "github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

func hasPromiseExpectModifier(jestFnCall *jestUtils.ParsedJestFnCall) bool {
	return slices.Contains(jestFnCall.Modifiers, "resolves") ||
		slices.Contains(jestFnCall.Modifiers, "rejects")
}

var NoUnneededAsyncExpectFunctionRule = shared.NewRule_no_unneeded_async_expect_function(shared.Config_no_unneeded_async_expect_function{
	Name: "jest/no-unneeded-async-expect-function",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_no_unneeded_async_expect_function {
		analysis := jestUtils.GetJestCallAnalysis(ctx)
		return shared.Runtime_no_unneeded_async_expect_function{ParseExpect: func(node *ast.Node) *ast.Node {
			jestFnCall := analysis.ParseExpectCall(node)
			if jestFnCall == nil ||
				!hasPromiseExpectModifier(jestFnCall) {
				return nil
			}

			headCall := jestFnCall.Head.Local.Node.Parent
			if headCall == nil || headCall.Kind != ast.KindCallExpression {
				return nil
			}
			return headCall
		}}
	},
	// The fix is withheld when the unwrapped call would not mean the same
	// thing; the wrapper is still reported.
	Report: func(ctx rule.RuleContext, match shared.Match_no_unneeded_async_expect_function) {
		ctx.ReportNodeWithDeferredFixes(
			match.Wrapper,
			shared.Message,
			func() []rule.RuleFix {
				if fix := shared.UnwrapFix(ctx, match); fix != nil {
					return []rule.RuleFix{*fix}
				}
				return nil
			},
		)
	},
})
