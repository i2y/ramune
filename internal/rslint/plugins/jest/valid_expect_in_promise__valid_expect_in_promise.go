package jest

import (
	"slices"

	jestUtils "github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var ValidExpectInPromiseRule = shared.NewRule_valid_expect_in_promise(shared.Config_valid_expect_in_promise{
	Name:               "jest/valid-expect-in-promise",
	MessageDescription: "This promise should either be returned or awaited to ensure the expects in its chain are called",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_valid_expect_in_promise {
		analysis := jestUtils.GetJestCallAnalysis(ctx)
		callbacks := analysis.Callbacks()
		return shared.Runtime_valid_expect_in_promise{
			TestCallbackFunctions:    callbacks.Functions,
			IgnoredCallbackFunctions: callbacks.IgnoredDone,
			IsAssertionCall: func(node *ast.Node) bool {
				return analysis.ParseExpectCall(node) != nil
			},
			IsAsyncAssertionSink: func(callNode, value *ast.Node) bool {
				if callNode == nil || callNode.Kind != ast.KindCallExpression {
					return false
				}
				top := shared.TopMostCallExpressionOnCallee(callNode)
				parsed := analysis.ParseExpectCall(top)
				if parsed == nil ||
					(!slices.Contains(parsed.Modifiers, "resolves") &&
						!slices.Contains(parsed.Modifiers, "rejects")) {
					return false
				}
				head := shared.LeftMostCallExpression(top)
				if head == nil || head.AsCallExpression().Arguments == nil ||
					len(head.AsCallExpression().Arguments.Nodes) == 0 {
					return false
				}
				return ast.SkipParentheses(head.AsCallExpression().Arguments.Nodes[0]) ==
					ast.SkipParentheses(value)
			},
		}
	},
})
