package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

func sourceMayContainConditionalRstestExpect(sourceFile *ast.SourceFile) bool {
	if sourceFile == nil || sourceFile.AsNode().Kind != ast.KindSourceFile {
		return true
	}
	ok := sourceFile.HasIdentifier("expect")
	return ok
}

var NoConditionalExpectRule = shared.NewRule_no_conditional_expect(shared.Config_no_conditional_expect{
	Name: "rstest/no-conditional-expect",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_no_conditional_expect {
		if !sourceMayContainConditionalRstestExpect(ctx.SourceFile) {
			return shared.Runtime_no_conditional_expect{Skip: true}
		}
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		return shared.Runtime_no_conditional_expect{
			TestCallbackFunctions: analysis.Callbacks().Functions,
			IsTestCall: func(node *ast.Node) bool {
				return analysis.ParseTestCall(node) != nil
			},
			IsExpectCall: func(node *ast.Node) bool {
				return analysis.IsExpectCall(node)
			},
		}
	},
})
