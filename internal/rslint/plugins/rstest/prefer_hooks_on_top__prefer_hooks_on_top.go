package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferHooksOnTopRule = shared.NewRule_prefer_hooks_on_top(shared.Config_prefer_hooks_on_top{
	Name: "rstest/prefer-hooks-on-top",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_prefer_hooks_on_top {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		return shared.Runtime_prefer_hooks_on_top{
			Parse: func(node *ast.Node) *shared.ParsedCall_prefer_hooks_on_top {
				parsed := analysis.ParseFnCall(node)
				if parsed == nil {
					return nil
				}
				return &parsed.ParsedCall
			},
		}
	},
})
