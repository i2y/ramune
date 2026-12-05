package jest

import (
	jestUtils "github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

// jestCallbackArgument returns the second argument when it is a function
// literal. Jest's only other overload puts a numeric timeout after the
// callback, so the callback never moves off this position.
func jestCallbackArgument(call *ast.CallExpression) *ast.Node {
	if call == nil || call.Arguments == nil || len(call.Arguments.Nodes) < 2 {
		return nil
	}
	callback := ast.SkipParentheses(call.Arguments.Nodes[1])
	if callback == nil || !ast.IsFunctionExpressionOrArrowFunction(callback) {
		return nil
	}
	return callback
}

var PreferEndingWithAnExpectRule = shared.NewRule_prefer_ending_with_an_expect(shared.Config_prefer_ending_with_an_expect{
	Name:                       "jest/prefer-ending-with-an-expect",
	DefaultAssertFunctionNames: []string{"expect"},
	Prepare: func(ctx rule.RuleContext) shared.Runtime_prefer_ending_with_an_expect {
		analysis := jestUtils.GetJestCallAnalysis(ctx)
		return shared.Runtime_prefer_ending_with_an_expect{
			ClassifyTest: func(node *ast.Node) shared.TestBlock {
				return shared.TestBlock{
					IsTest: analysis.ParseTestCall(node) != nil,
				}
			},
			Callback: jestCallbackArgument,
			IsAssertion: func(node *ast.Node) bool {
				return analysis.ParseExpectCall(node) != nil
			},
		}
	},
})
