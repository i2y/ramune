package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var NoConditionalInTestRule = shared.NewRule_no_conditional_in_test(shared.Config_no_conditional_in_test{
	Name: "rstest/no-conditional-in-test",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_no_conditional_in_test {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		return shared.Runtime_no_conditional_in_test{
			IsTestCall: func(node *ast.Node) bool {
				return analysis.ParseTestCall(node) != nil
			},
		}
	},
})
