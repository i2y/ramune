package jest

import (
	jestUtils "github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferCalledWithRule = shared.NewRule_prefer_called_with(shared.Config_prefer_called_with{
	Name: "jest/prefer-called-with",
	Replacements: map[string]string{
		"toBeCalled":       "toBeCalledWith",
		"toHaveBeenCalled": "toHaveBeenCalledWith",
	},
	Autofix: false,
	Prepare: func(ctx rule.RuleContext) shared.Runtime_prefer_called_with {
		analysis := jestUtils.GetJestCallAnalysis(ctx)
		return shared.Runtime_prefer_called_with{Parse: func(node *ast.Node) *shared.ExpectCall_prefer_called_with {
			parsed := analysis.ParseExpectCall(node)
			if parsed == nil {
				return nil
			}
			call := &shared.ExpectCall_prefer_called_with{Matcher: parsed.Matcher, Modifiers: parsed.Modifiers}
			if parsed.MatcherEntry != nil {
				call.MatcherEntry = *parsed.MatcherEntry
			}
			return call
		}}
	},
})
