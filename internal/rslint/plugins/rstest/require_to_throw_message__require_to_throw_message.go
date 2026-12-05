package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var RequireToThrowMessageRule = shared.NewRule_require_to_throw_message(shared.Config_require_to_throw_message{
	Name: "rstest/require-to-throw-message",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_require_to_throw_message {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		return shared.Runtime_require_to_throw_message{
			ParseExpectCall: func(node *ast.Node) *shared.ExpectCall_require_to_throw_message {
				parsed := analysis.ParseExpectCall(node)
				if parsed == nil ||
					parsed.Reason != rstestUtils.RstestExpectParseReasonNone ||
					parsed.Head == nil ||
					parsed.MatcherEntry == nil ||
					len(parsed.Matchers) == 0 ||
					parsed.Matchers[0].Kind != rstestUtils.RstestExpectMatcherCall {
					return nil
				}
				matcherCall := rstestUtils.MatcherCall(parsed.MatcherEntry)
				if matcherCall == nil {
					return nil
				}

				return &shared.ExpectCall_require_to_throw_message{
					Matcher:      parsed.Matcher,
					MatcherEntry: parsed.MatcherEntry,
					Modifiers:    parsed.Modifiers,
					MatcherArgs:  matcherCall.Arguments(),
				}
			},
		}
	},
})
