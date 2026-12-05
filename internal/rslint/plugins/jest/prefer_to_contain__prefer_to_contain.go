package jest

import (
	"strings"

	jestUtils "github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/shim/core"
	"github.com/i2y/ramune/internal/rslint/utils"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

func buildFixes_prefer_to_contain(ctx rule.RuleContext, matched shared.Match_prefer_to_contain) []rule.RuleFix {
	chain := make([]string, 0, len(matched.Expect.Modifiers)+1)
	for _, modifier := range matched.Expect.Modifiers {
		if modifier.Name != "not" {
			chain = append(chain, modifier.Name)
		}
	}
	if matched.ShouldHaveNot {
		chain = append(chain, "not")
	}
	chain = append(chain, "toContain")

	return []rule.RuleFix{
		rule.RuleFixReplace(ctx.SourceFile, matched.IncludesCall, utils.TrimmedNodeText(ctx.SourceFile, matched.Receiver)),
		rule.RuleFixReplaceRange(core.NewTextRange(matched.Expect.HeadCall.End(), matched.Expect.MatcherCall.AsCallExpression().Expression.End()), "."+strings.Join(chain, ".")),
		rule.RuleFixReplace(ctx.SourceFile, matched.MatcherValue, utils.TrimmedNodeText(ctx.SourceFile, matched.Item)),
	}
}

var PreferToContainRule = shared.NewRule_prefer_to_contain(shared.Config_prefer_to_contain{
	Name: "jest/prefer-to-contain",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_prefer_to_contain {
		analysis := jestUtils.GetJestCallAnalysis(ctx)
		return shared.Runtime_prefer_to_contain{Parse: func(node *ast.Node) *shared.ExpectCall_prefer_to_contain {
			parsed := analysis.ParseExpectCall(node)
			if parsed == nil || parsed.MatcherEntry == nil ||
				testFramework.IsComputedIdentifierAccessor(parsed.MatcherEntry.Node) {
				return nil
			}
			matcherCall := testFramework.InvokedAccessorCall(parsed.MatcherEntry)
			if matcherCall == nil {
				return nil
			}
			headCall := parsed.Head.Local.Node.Parent
			if headCall == nil || headCall.Kind != ast.KindCallExpression {
				return nil
			}
			return &shared.ExpectCall_prefer_to_contain{
				HeadCall: headCall, MatcherCall: matcherCall, MatcherEntry: *parsed.MatcherEntry,
				Matcher: parsed.Matcher, Modifiers: parsed.ModifierEntries,
			}
		}}
	},
	BuildFixes: buildFixes_prefer_to_contain,
})
