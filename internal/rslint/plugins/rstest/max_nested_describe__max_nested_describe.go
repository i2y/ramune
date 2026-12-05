package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var MaxNestedDescribeRule = shared.NewRule_max_nested_describe(shared.Config_max_nested_describe{
	Name: "rstest/max-nested-describe",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_max_nested_describe {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		depth := rstestUtils.GetRstestDescribeDepth(ctx, analysis)
		return shared.Runtime_max_nested_describe{
			IsDescribeCall: func(node *ast.Node) bool {
				parsed := analysis.ParseFnCall(node)
				return parsed != nil && parsed.Kind == testFramework.FnKindDescribe
			},
			DescribeDepth: depth.Depth,
		}
	},
})
