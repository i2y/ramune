package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferCalledWithRule = shared.NewRule_prefer_called_with(shared.Config_prefer_called_with{
	Name: "rstest/prefer-called-with",
	Replacements: map[string]string{
		"toBeCalled":           "toBeCalledWith",
		"toHaveBeenCalled":     "toHaveBeenCalledWith",
		"toHaveBeenCalledOnce": "toHaveBeenCalledExactlyOnceWith",
	},
	Autofix: true,
	Prepare: func(ctx rule.RuleContext) shared.Runtime_prefer_called_with {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		return shared.Runtime_prefer_called_with{Parse: func(node *ast.Node) *shared.ExpectCall_prefer_called_with {
			parsed := analysis.ParseExpectCall(node)
			if parsed == nil || parsed.Head == nil || len(parsed.Matchers) == 0 ||
				parsed.Matchers[0].Kind != rstestUtils.RstestExpectMatcherCall {
				return nil
			}
			return &shared.ExpectCall_prefer_called_with{
				Matcher:      parsed.Matcher,
				MatcherEntry: parsed.Matchers[0].Entry,
				Modifiers:    parsed.Modifiers,
			}
		}}
	},
})
