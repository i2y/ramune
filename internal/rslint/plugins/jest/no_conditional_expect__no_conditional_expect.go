package jest

import (
	jestUtils "github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var NoConditionalExpectRule = shared.NewRule_no_conditional_expect(shared.Config_no_conditional_expect{
	Name: "jest/no-conditional-expect",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_no_conditional_expect {
		analysis := jestUtils.GetJestCallAnalysis(ctx)
		callbacks := analysis.Callbacks()
		return shared.Runtime_no_conditional_expect{
			TestCallbackFunctions: callbacks.Functions,
			IsTestCall: func(node *ast.Node) bool {
				return analysis.ParseTestCall(node) != nil
			},
			IsExpectCall: func(node *ast.Node) bool {
				return analysis.ParseExpectCall(node) != nil
			},
		}
	},
})
