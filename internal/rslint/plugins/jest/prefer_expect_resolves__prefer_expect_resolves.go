package jest

import (
	"slices"

	jest "github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	framework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferExpectResolvesRule = shared.NewRule_prefer_expect_resolves(shared.Config_prefer_expect_resolves{
	Name:          "jest/prefer-expect-resolves",
	Message:       rule.RuleMessage{Id: "expectResolves", Description: "Use `await expect(...).resolves instead"},
	StrictPromise: true,
	Prepare: func(ctx rule.RuleContext) func(*ast.Node) *shared.ExpectCall_prefer_expect_resolves {
		analysis := jest.GetJestCallAnalysis(ctx)
		return func(node *ast.Node) *shared.ExpectCall_prefer_expect_resolves {
			parsed := analysis.ParseExpectCall(node)
			if parsed == nil || parsed.MatcherEntry == nil {
				return nil
			}
			head := parsed.Head.Local.Node.Parent
			if head == nil || head.Kind != ast.KindCallExpression {
				return nil
			}
			matcher := framework.InvokedAccessorCall(parsed.MatcherEntry)
			if matcher == nil || matcher != node {
				return nil
			}
			return &shared.ExpectCall_prefer_expect_resolves{
				Head: head, Matcher: matcher, Editable: true,
				AddResolves: !slices.Contains(parsed.Modifiers, "resolves") && !slices.Contains(parsed.Modifiers, "rejects"),
			}
		}
	},
})
