package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

func isCountedExpectCall(parsed *rstestUtils.ParsedRstestExpectCall) bool {
	if parsed == nil ||
		parsed.Reason != rstestUtils.RstestExpectParseReasonNone ||
		parsed.MatcherEntry == nil ||
		parsed.Head == nil {
		return false
	}

	switch parsed.Entry {
	case rstestUtils.RstestExpectEntryCall,
		rstestUtils.RstestExpectEntrySoft,
		rstestUtils.RstestExpectEntryPoll,
		rstestUtils.RstestExpectEntryElement:
		return true
	default:
		return false
	}
}

var MaxExpectsRule = shared.NewRule_max_expects(shared.Config_max_expects{
	Name: "rstest/max-expects",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_max_expects {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		return shared.Runtime_max_expects{
			Classify: func(node *ast.Node) shared.CallKind {
				if analysis.ParseTestCall(node) != nil {
					return shared.CallTest
				}
				if parsed := analysis.ParseFnCall(node); parsed != nil &&
					parsed.Kind == rstestUtils.RstestFnTypeHook {
					return shared.CallHook
				}
				if isCountedExpectCall(analysis.ParseExpectCall(node)) {
					return shared.CallAssertion
				}
				return shared.CallNone
			},
			TestCallbacks: func() map[*ast.Node]bool {
				return analysis.Callbacks().Functions
			},
			HookCallbacks: analysis.HookCallbacks,
		}
	},
})
