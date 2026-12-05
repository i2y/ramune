package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferEachRule = shared.NewRule_prefer_each(shared.Config_prefer_each{
	Name: "rstest/prefer-each",
	// @rstest/playwright has no `it` and globals can be disabled, so a single
	// registered test is recommended under the API name it actually resolved to.
	SingleTestFn: func(name string) string {
		if name == "it" {
			return "it"
		}
		return "test"
	},
	Prepare: func(ctx rule.RuleContext) shared.Runtime_prefer_each {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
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
