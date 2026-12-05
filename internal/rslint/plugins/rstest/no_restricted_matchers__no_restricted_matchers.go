package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var NoRestrictedMatchersRule = shared.NewRule_no_restricted_matchers(shared.Config_no_restricted_matchers{
	Name: "rstest/no-restricted-matchers",
	Modifiers: map[string]bool{
		"not":      true,
		"rejects":  true,
		"resolves": true,
	},
	Prepare: func(ctx rule.RuleContext) shared.Runtime_no_restricted_matchers {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		return shared.Runtime_no_restricted_matchers{
			Parse: func(node *ast.Node) *shared.ExpectChain {
				parsed := analysis.ParseExpectCall(node)
				if parsed == nil || len(parsed.Matchers) == 0 {
					return nil
				}

				firstMatcher := &parsed.Matchers[0].Entry
				for i := range parsed.MemberEntries {
					entry := &parsed.MemberEntries[i]
					if entry.Node != firstMatcher.Node {
						continue
					}
					return &shared.ExpectChain{
						Names:   parsed.Members[:i+1],
						Entries: parsed.MemberEntries[:i+1],
					}
				}
				return nil
			},
		}
	},
})
