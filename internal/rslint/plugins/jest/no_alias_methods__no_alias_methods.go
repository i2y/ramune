package jest

import (
	"github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var NoAliasMethodsRule = shared.NewRule_no_alias_methods(shared.Config_no_alias_methods{
	Name: "jest/no-alias-methods",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_no_alias_methods {
		analysis := utils.GetJestCallAnalysis(ctx)
		return shared.Runtime_no_alias_methods{Parse: func(node *ast.Node) *testFramework.MemberEntry {
			parsed := analysis.ParseExpectCall(node)
			if parsed == nil || parsed.MatcherEntry == nil {
				return nil
			}
			// Every call further along the chain, as in
			// `expect(a).toBeCalled().then()`, parses to the same matcher.
			// Only the call that invokes the matcher owns it.
			if testFramework.InvokedAccessorCall(parsed.MatcherEntry) != node {
				return nil
			}
			return parsed.MatcherEntry
		}}
	},
})
