package jest

import (
	jestUtils "github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferEachRule = shared.NewRule_prefer_each(shared.Config_prefer_each{
	Name: "jest/prefer-each",
	// Jest exposes `it` and `test` everywhere; a single registered test is
	// always recommended as `it.each`, whichever spelling the loop used.
	SingleTestFn: func(string) string { return "it" },
	Prepare: func(ctx rule.RuleContext) shared.Runtime_prefer_each {
		analysis := jestUtils.GetJestCallAnalysis(ctx)
		return shared.Runtime_prefer_each{
			Parse: func(node *ast.Node) *testFramework.ParsedCall {
				parsed := analysis.ParseFnCall(node)
				if parsed == nil {
					return nil
				}
				return &parsed.ParsedCall
			},
		}
	},
})
