package jest

import (
	"github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var RequireTopLevelDescribeRule = shared.NewRule_require_top_level_describe(shared.Config_require_top_level_describe{
	Name: "jest/require-top-level-describe",
	Messages: shared.Messages{
		UnexpectedTestCase: "All test cases must be wrapped in a describe block.",
		UnexpectedHook:     "All hooks must be wrapped in a describe block.",
	},
	Prepare: func(ctx rule.RuleContext) shared.Runtime_require_top_level_describe {
		analysis := utils.GetJestCallAnalysis(ctx)
		return shared.Runtime_require_top_level_describe{
			Parse: func(node *ast.Node) *shared.ParsedCall_require_top_level_describe {
				parsed := analysis.ParseFnCall(node)
				if parsed == nil {
					return nil
				}
				return &parsed.ParsedCall
			},
		}
	},
})
