package jest

import (
	"github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var RequireToThrowMessageRule = shared.NewRule_require_to_throw_message(shared.Config_require_to_throw_message{
	Name: "jest/require-to-throw-message",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_require_to_throw_message {
		analysis := utils.GetJestCallAnalysis(ctx)
		return shared.Runtime_require_to_throw_message{
			ParseExpectCall: func(node *ast.Node) *shared.ExpectCall_require_to_throw_message {
				parsed := analysis.ParseExpectCall(node)
				if parsed == nil || parsed.MatcherEntry == nil {
					return nil
				}

				return &shared.ExpectCall_require_to_throw_message{
					Matcher:      parsed.Matcher,
					MatcherEntry: parsed.MatcherEntry,
					Modifiers:    parsed.Modifiers,
					MatcherArgs:  node.Arguments(),
				}
			},
		}
	},
})
