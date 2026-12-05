// Package require_to_throw_message holds the framework-neutral rule body shared
// by jest/require-to-throw-message and rstest/require-to-throw-message.
package rules

import (
	"slices"

	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
)

// ExpectCall is the part of a parsed expect assertion this rule needs.
// Framework adapters retain ownership of call-chain parsing and provenance.
type ExpectCall_require_to_throw_message struct {
	Matcher      string
	MatcherEntry *testFramework.MemberEntry
	Modifiers    []string
	MatcherArgs  []*ast.Node
}

type Runtime_require_to_throw_message struct {
	ParseExpectCall func(node *ast.Node) *ExpectCall_require_to_throw_message
}

type Config_require_to_throw_message struct {
	Name    string
	Prepare func(rule.RuleContext) Runtime_require_to_throw_message
}

var throwMatchers = map[string]bool{
	"toThrow":      true,
	"toThrowError": true,
}

func buildAddErrorMessage(matcherName string) rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "addErrorMessage",
		Description: "Add an error message to " + matcherName + "()",
		Data: map[string]string{
			"matcherName": matcherName,
		},
	}
}

func shouldReport(call *ExpectCall_require_to_throw_message) bool {
	return call != nil &&
		call.MatcherEntry != nil &&
		call.MatcherEntry.Node != nil &&
		throwMatchers[call.Matcher] &&
		len(call.MatcherArgs) == 0 &&
		!slices.Contains(call.Modifiers, "not")
}

func NewRule_require_to_throw_message(config Config_require_to_throw_message) rule.Rule {
	return rule.Rule{
		Name:   config.Name,
		Schema: rule.EmptyArraySchema,
		Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
			runtime := config.Prepare(ctx)
			return rule.RuleListeners{
				ast.KindCallExpression: func(node *ast.Node) {
					call := runtime.ParseExpectCall(node)
					if !shouldReport(call) {
						return
					}
					ctx.ReportNode(call.MatcherEntry.Node, buildAddErrorMessage(call.Matcher))
				},
			}
		},
	}
}
