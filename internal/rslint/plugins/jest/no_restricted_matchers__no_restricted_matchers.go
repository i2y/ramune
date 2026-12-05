package jest

import (
	jestUtils "github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var NoRestrictedMatchersRule = shared.NewRule_no_restricted_matchers(shared.Config_no_restricted_matchers{
	Name:      "jest/no-restricted-matchers",
	Modifiers: jestUtils.EXPECT_MODIFIER_NAMES,
	Prepare: func(ctx rule.RuleContext) shared.Runtime_no_restricted_matchers {
		analysis := jestUtils.GetJestCallAnalysis(ctx)
		return shared.Runtime_no_restricted_matchers{
			Parse: func(node *ast.Node) *shared.ExpectChain {
				parsed := analysis.ParseExpectCall(node)
				if parsed == nil {
					return nil
				}
				return &shared.ExpectChain{Names: parsed.Members, Entries: parsed.MemberEntries}
			},
		}
	},
})
