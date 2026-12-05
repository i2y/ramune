package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var NoDuplicateHooksRule = shared.NewRule_no_duplicate_hooks(shared.Config_no_duplicate_hooks{
	Name: "rstest/no-duplicate-hooks",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_no_duplicate_hooks {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		return shared.Runtime_no_duplicate_hooks{
			Parse: func(node *ast.Node) *shared.ParsedCall_no_duplicate_hooks {
				parsed := analysis.ParseFnCall(node)
				if parsed == nil {
					return nil
				}
				return &parsed.ParsedCall
			},
		}
	},
})
