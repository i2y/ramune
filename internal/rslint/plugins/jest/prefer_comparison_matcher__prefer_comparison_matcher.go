package jest

import (
	jestUtils "github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/shim/core"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferComparisonMatcherRule = shared.NewRule_prefer_comparison_matcher(shared.Config_prefer_comparison_matcher{
	Name: "jest/prefer-comparison-matcher",
	Prepare: func(ctx rule.RuleContext) func(*ast.Node) *shared.ExpectCall_prefer_comparison_matcher {
		analysis := jestUtils.GetJestCallAnalysis(ctx)
		return func(node *ast.Node) *shared.ExpectCall_prefer_comparison_matcher {
			parsed := analysis.ParseExpectCall(node)
			if parsed == nil || parsed.MatcherEntry == nil || parsed.MatcherEntry.Call != node {
				return nil
			}
			head := ast.WalkUpParenthesizedExpressions(parsed.Head.Local.Node.Parent)
			if head == nil || head.Kind != ast.KindCallExpression {
				return nil
			}
			return &shared.ExpectCall_prefer_comparison_matcher{
				HeadCall: head, MatcherCall: node, MatcherEntry: *parsed.MatcherEntry,
				Matcher: parsed.Matcher, Modifiers: parsed.ModifierEntries,
			}
		}
	},
	BuildFixes: func(ctx rule.RuleContext, match shared.Match_prefer_comparison_matcher) []rule.RuleFix {
		_, accessor := testFramework.AccessorReceiverAndParent(&match.Expect.MatcherEntry)
		if accessor == nil {
			return nil
		}
		// Replacing across receiver parentheses would leave unmatched opening parentheses.
		for receiver := accessor.Expression(); receiver != match.Expect.HeadCall; receiver = receiver.Expression() {
			if receiver == nil || receiver.Kind == ast.KindParenthesizedExpression {
				return nil
			}
		}
		modifier := ""
		if entries := match.Expect.Modifiers; len(entries) > 0 && entries[0].Name != "not" {
			modifier = "." + entries[0].Name
		}
		return append(shared.OperandFixes(ctx, match), rule.RuleFixReplaceRange(
			core.NewTextRange(match.Expect.HeadCall.End(), accessor.End()), modifier+"."+match.Matcher,
		))
	},
})
