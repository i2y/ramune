package jest

import (
	"github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var NoHooksRule = shared.NewRule_no_hooks(shared.Config_no_hooks{
	Name: "jest/no-hooks",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_no_hooks {
		analysis := utils.GetJestCallAnalysis(ctx)
		return shared.Runtime_no_hooks{
			Parse: func(node *ast.Node) *shared.ParsedCall_no_hooks {
				parsed := analysis.ParseFnCall(node)
				if parsed == nil {
					return nil
				}
				return &parsed.ParsedCall
			},
		}
	},
})
