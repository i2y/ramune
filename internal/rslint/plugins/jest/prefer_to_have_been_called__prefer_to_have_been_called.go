package jest

import (
	jestUtils "github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferToHaveBeenCalledRule = shared.NewRule_prefer_to_have_been_called(shared.Config_prefer_to_have_been_called{
	Name: "jest/prefer-to-have-been-called",
	Prepare: func(ctx rule.RuleContext) func(*ast.Node) []shared.Assertion_prefer_to_have_been_called {
		analysis := jestUtils.GetJestCallAnalysis(ctx)
		return func(node *ast.Node) []shared.Assertion_prefer_to_have_been_called {
			parsed := analysis.ParseExpectCall(node)
			// An outer call on the matcher result parses to the same matcher.
			if parsed == nil || parsed.MatcherEntry == nil || testFramework.InvokedAccessorCall(parsed.MatcherEntry) != node {
				return nil
			}
			var not *testFramework.MemberEntry
			for i := range parsed.ModifierEntries {
				if parsed.ModifierEntries[i].Name == "not" {
					not = &parsed.ModifierEntries[i]
					break
				}
			}
			return []shared.Assertion_prefer_to_have_been_called{{
				Matcher: *parsed.MatcherEntry,
				Not:     not,
				CanFix:  true,
			}}
		}
	},
})
