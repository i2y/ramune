package jest

import (
	"github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferStrictEqualRule = shared.NewRule_prefer_strict_equal(shared.Config_prefer_strict_equal{
	Name: "jest/prefer-strict-equal",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_prefer_strict_equal {
		analysis := utils.GetJestCallAnalysis(ctx)
		return shared.Runtime_prefer_strict_equal{Parse: func(node *ast.Node) *shared.ExpectCall_prefer_strict_equal {
			parsed := analysis.ParseExpectCall(node)
			if parsed == nil || parsed.MatcherEntry == nil {
				return nil
			}
			return &shared.ExpectCall_prefer_strict_equal{
				Matcher:      parsed.Matcher,
				MatcherEntry: *parsed.MatcherEntry,
			}
		}}
	},
})
