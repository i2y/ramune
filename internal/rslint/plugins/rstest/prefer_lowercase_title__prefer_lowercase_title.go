package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferLowercaseTitleRule = shared.NewRule_prefer_lowercase_title(shared.Config_prefer_lowercase_title{
	Name: "rstest/prefer-lowercase-title",
	DescribeAliases: []string{
		"describe",
	},
	TestAliases: []string{
		"test",
	},
	ItAliases: []string{
		"it",
	},
	Prepare: func(ctx rule.RuleContext) shared.Runtime_prefer_lowercase_title {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		depth := rstestUtils.GetRstestDescribeDepth(ctx, analysis)
		return shared.Runtime_prefer_lowercase_title{
			Parse: func(node *ast.Node) *testFramework.ParsedCall {
				parsed := analysis.ParseFnCall(node)
				if parsed == nil {
					return nil
				}
				return &parsed.ParsedCall
			},
			IsTodo: func(node *ast.Node) bool {
				parsed := analysis.ParseFnCall(node)
				return parsed != nil && parsed.Todo
			},
			DescribeDepth: depth.Depth,
		}
	},
})
