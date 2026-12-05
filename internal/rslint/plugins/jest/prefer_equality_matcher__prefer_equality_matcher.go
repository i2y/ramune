package jest

import (
	jestUtils "github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/shim/core"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferEqualityMatcherRule = shared.NewRule_prefer_equality_matcher(shared.Config_prefer_equality_matcher{
	Name: "jest/prefer-equality-matcher",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_prefer_equality_matcher {
		analysis := jestUtils.GetJestCallAnalysis(ctx)
		return shared.Runtime_prefer_equality_matcher{
			Parse: func(node *ast.Node) *shared.ExpectCall_prefer_equality_matcher {
				parsed := analysis.ParseExpectCall(node)
				if parsed == nil ||
					parsed.MatcherEntry == nil {
					return nil
				}

				headCall := parsed.Head.Local.Node.Parent
				if headCall == nil || headCall.Kind != ast.KindCallExpression {
					return nil
				}

				return &shared.ExpectCall_prefer_equality_matcher{
					HeadCall:     headCall,
					MatcherCall:  node,
					MatcherEntry: *parsed.MatcherEntry,
					Matcher:      parsed.Matcher,
					Modifiers:    parsed.ModifierEntries,
				}
			},
		}
	},
	BuildFixes: func(ctx rule.RuleContext, match shared.Match_prefer_equality_matcher, equalityMatcher string) []rule.RuleFix {
		_, matcherAccessor := testFramework.AccessorReceiverAndParent(&match.Expect.MatcherEntry)
		if matcherAccessor == nil {
			return nil
		}

		return []rule.RuleFix{
			rule.RuleFixReplace(ctx.SourceFile, match.Comparison, match.LeftText),
			rule.RuleFixReplaceRange(
				core.NewTextRange(match.Expect.HeadCall.End(), matcherAccessor.End()),
				match.ModifierText+"."+equalityMatcher,
			),
			rule.RuleFixReplace(ctx.SourceFile, match.MatcherArgument, match.RightText),
		}
	},
})
