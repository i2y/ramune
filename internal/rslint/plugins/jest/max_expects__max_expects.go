package jest

import (
	"github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

// isCountedExpectCall excludes calls through a static `expect` member, such as
// `expect.hasAssertions()`.
func isCountedExpectCall(jestFnCall *utils.ParsedJestFnCall) bool {
	if jestFnCall == nil || jestFnCall.Kind != utils.JestFnTypeExpect {
		return false
	}

	headNode := jestFnCall.Head.Local.Node
	return headNode == nil || !utils.IsMemberAccessNode(headNode.Parent)
}

var MaxExpectsRule = shared.NewRule_max_expects(shared.Config_max_expects{
	Name: "jest/max-expects",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_max_expects {
		analysis := utils.GetJestCallAnalysis(ctx)
		return shared.Runtime_max_expects{
			Classify: func(node *ast.Node) shared.CallKind {
				parsed := analysis.ParseFnCall(node)
				if parsed == nil {
					return shared.CallNone
				}
				switch parsed.Kind {
				case utils.JestFnTypeTest:
					return shared.CallTest
				case utils.JestFnTypeHook:
					return shared.CallHook
				}
				if isCountedExpectCall(parsed) {
					return shared.CallAssertion
				}
				return shared.CallNone
			},
			TestCallbacks: func() map[*ast.Node]bool {
				return analysis.Callbacks().Functions
			},
			HookCallbacks: analysis.HookCallbacks,
		}
	},
})
