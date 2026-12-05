package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var NoAliasMethodsRule = shared.NewRule_no_alias_methods(shared.Config_no_alias_methods{
	Name: "rstest/no-alias-methods",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_no_alias_methods {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		return shared.Runtime_no_alias_methods{Parse: func(node *ast.Node) *testFramework.MemberEntry {
			parsed := analysis.ParseExpectCall(node)
			if parsed == nil ||
				parsed.Reason != rstestUtils.RstestExpectParseReasonNone ||
				parsed.MatcherEntry == nil {
				return nil
			}
			return parsed.MatcherEntry
		}}
	},
})
