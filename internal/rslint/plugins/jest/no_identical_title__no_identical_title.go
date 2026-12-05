package jest

import (
	"slices"

	jestUtils "github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var NoIdenticalTitleRule = shared.NewRule_no_identical_title(shared.Config_no_identical_title{
	Name: "jest/no-identical-title",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_no_identical_title {
		analysis := jestUtils.GetJestCallAnalysis(ctx)
		return shared.Runtime_no_identical_title{
			Parse: func(node *ast.Node) *shared.ParsedCall_no_identical_title {
				parsed := analysis.ParseFnCall(node)
				if parsed == nil {
					return nil
				}
				return &shared.ParsedCall_no_identical_title{
					Call:          &parsed.ParsedCall,
					Parameterized: slices.Contains(parsed.Members, "each"),
				}
			},
		}
	},
})
