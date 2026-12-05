package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferToHaveBeenCalledRule = shared.NewRule_prefer_to_have_been_called(shared.Config_prefer_to_have_been_called{
	Name: "rstest/prefer-to-have-been-called",
	Prepare: func(ctx rule.RuleContext) func(*ast.Node) []shared.Assertion_prefer_to_have_been_called {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		return func(node *ast.Node) []shared.Assertion_prefer_to_have_been_called {
			parsed := analysis.ParseExpectCall(node)
			if parsed == nil || parsed.Reason != rstestUtils.RstestExpectParseReasonNone || parsed.Head == nil || parsed.Entry == rstestUtils.RstestExpectEntryElement {
				return nil
			}
			var not *testFramework.MemberEntry
			for i := range parsed.ModifierEntries {
				if parsed.ModifierEntries[i].Name == "not" {
					not = &parsed.ModifierEntries[i]
				}
			}
			var assertions []shared.Assertion_prefer_to_have_been_called
			for _, matcher := range parsed.Matchers {
				if matcher.Kind != rstestUtils.RstestExpectMatcherCall || (matcher.Name != "toHaveBeenCalledTimes" && matcher.Name != "toBeCalledTimes") {
					continue
				}
				// Negation persists across Chai assertions, so changing it can affect sibling matchers.
				assertions = append(assertions, shared.Assertion_prefer_to_have_been_called{
					Matcher: matcher.Entry,
					Not:     not,
					CanFix: parsed.Entry != rstestUtils.RstestExpectEntryPoll &&
						len(parsed.Matchers) == 1 &&
						parsed.Expression == testFramework.InvokedAccessorCall(&matcher.Entry) &&
						isDiscardedAssertion_prefer_to_have_been_called(parsed.Expression),
				})
			}
			return assertions
		}
	},
})

func isDiscardedAssertion_prefer_to_have_been_called(node *ast.Node) bool {
	for parent := node.Parent; parent != nil; parent = parent.Parent {
		switch parent.Kind {
		case ast.KindParenthesizedExpression, ast.KindAwaitExpression:
			continue
		case ast.KindExpressionStatement:
			return true
		default:
			return false
		}
	}
	return false
}
