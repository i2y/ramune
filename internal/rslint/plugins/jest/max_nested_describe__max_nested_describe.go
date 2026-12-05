package jest

import (
	jestUtils "github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var MaxNestedDescribeRule = shared.NewRule_max_nested_describe(shared.Config_max_nested_describe{
	Name: "jest/max-nested-describe",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_max_nested_describe {
		analysis := jestUtils.GetJestCallAnalysis(ctx)
		return shared.Runtime_max_nested_describe{
			IsDescribeCall: func(node *ast.Node) bool {
				parsed := analysis.ParseFnCall(node)
				return parsed != nil && parsed.Kind == jestUtils.JestFnTypeDescribe
			},
		}
	},
})
