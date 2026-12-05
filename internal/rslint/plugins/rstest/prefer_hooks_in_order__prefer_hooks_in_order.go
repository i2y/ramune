package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferHooksInOrderRule = shared.NewRule_prefer_hooks_in_order(shared.Config_prefer_hooks_in_order{
	Name: "rstest/prefer-hooks-in-order",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_prefer_hooks_in_order {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		return shared.Runtime_prefer_hooks_in_order{
			Parse: func(node *ast.Node) *shared.ParsedCall_prefer_hooks_in_order {
				parsed := analysis.ParseFnCall(node)
				if parsed == nil {
					return nil
				}
				return &parsed.ParsedCall
			},
		}
	},
})
