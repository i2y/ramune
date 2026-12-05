package rstest

import (
	rstest "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferExpectResolvesRule = shared.NewRule_prefer_expect_resolves(shared.Config_prefer_expect_resolves{
	Name:              "rstest/prefer-expect-resolves",
	Message:           rule.RuleMessage{Id: "expectResolves", Description: "Use `expect().resolves` instead"},
	RequirePromise:    true,
	StrictPromise:     true,
	ConservativeEdits: true,
	Prepare: func(ctx rule.RuleContext) func(*ast.Node) *shared.ExpectCall_prefer_expect_resolves {
		analysis := rstest.GetRstestCallAnalysis(ctx)
		return func(node *ast.Node) *shared.ExpectCall_prefer_expect_resolves {
			parsed := analysis.ParseExpectCallThroughTransparentExpressions(node)
			if parsed == nil || parsed.Entry != rstest.RstestExpectEntryCall ||
				parsed.Reason != rstest.RstestExpectParseReasonNone || len(parsed.Matchers) != 1 ||
				parsed.Matchers[0].Kind != rstest.RstestExpectMatcherCall || parsed.PromiseModifierEntry() != nil ||
				rstest.RSTEST_BROWSER_ELEMENT_MATCHERS[parsed.Matcher] || parsed.Matcher == "toHaveTitle" || parsed.Matcher == "toHaveURL" {
				return nil
			}
			matcher := rstest.MatcherCall(parsed.MatcherEntry)
			if matcher != node || parsed.MemberEntries[len(parsed.MemberEntries)-1].Node != parsed.MatcherEntry.Node {
				return nil
			}
			return &shared.ExpectCall_prefer_expect_resolves{Head: parsed.Head, Matcher: matcher, AddResolves: true,
				Editable: shared.BuiltinValueMatcher(parsed.Matcher) && !analysis.IsExpectMatcherOverridden(parsed.Matcher)}
		}
	},
})
