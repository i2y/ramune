package jest

import (
	jestUtils "github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferLowercaseTitleRule = shared.NewRule_prefer_lowercase_title(shared.Config_prefer_lowercase_title{
	Name: "jest/prefer-lowercase-title",
	DescribeAliases: []string{
		"describe", "fdescribe", "xdescribe", "context",
	},
	TestAliases: []string{
		"test", "xtest",
	},
	ItAliases: []string{
		"it", "xit", "fit",
	},
	Prepare: func(ctx rule.RuleContext) shared.Runtime_prefer_lowercase_title {
		analysis := jestUtils.GetJestCallAnalysis(ctx)
		return shared.Runtime_prefer_lowercase_title{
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
