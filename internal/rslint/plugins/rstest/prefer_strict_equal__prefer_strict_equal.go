package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferStrictEqualRule = shared.NewRule_prefer_strict_equal(shared.Config_prefer_strict_equal{
	Name: "rstest/prefer-strict-equal",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_prefer_strict_equal {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		return shared.Runtime_prefer_strict_equal{Parse: func(node *ast.Node) *shared.ExpectCall_prefer_strict_equal {
			parsed := analysis.ParseExpectCall(node)
			if parsed == nil ||
				parsed.Reason != rstestUtils.RstestExpectParseReasonNone ||
				parsed.Head == nil ||
				len(parsed.Matchers) == 0 ||
				parsed.Matchers[0].Kind != rstestUtils.RstestExpectMatcherCall {
				return nil
			}

			matcher := parsed.Matchers[0]
			return &shared.ExpectCall_prefer_strict_equal{
				Matcher:      matcher.Name,
				MatcherEntry: matcher.Entry,
			}
		}}
	},
})
