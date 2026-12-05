package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var NoDisabledTestsRule = shared.NewRule_no_disabled_tests(shared.Config_no_disabled_tests{
	Name: "rstest/no-disabled-tests",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_no_disabled_tests {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		return shared.Runtime_no_disabled_tests{
			Parse: func(node *ast.Node) *shared.ParsedCall_no_disabled_tests {
				parsed := analysis.ParseFnCall(node)
				if parsed == nil {
					return nil
				}
				return &shared.ParsedCall_no_disabled_tests{
					Call: &parsed.ParsedCall,
					// Semantic fields rather than Members, so aliases retain
					// modifiers consumed while resolving their declarations.
					HasSkip: parsed.Skipped,
					HasTodo: parsed.Todo,
				}
			},
		}
	},
	// `TestCall` accepts `(description, options, fn?)`.
	HasOptionsOverload: true,
})
