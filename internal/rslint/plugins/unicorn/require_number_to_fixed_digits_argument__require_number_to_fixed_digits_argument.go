package unicorn_plugin

import (
	"github.com/i2y/ramune/internal/rslint/plugins/unicorn/unicornutil"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/shim/core"
	"github.com/i2y/ramune/internal/rslint/shim/scanner"
)

const messageID_require_number_to_fixed_digits_argument = "require-number-to-fixed-digits-argument"

var missingDigitsMessage = rule.RuleMessage{
	Id:          messageID_require_number_to_fixed_digits_argument,
	Description: "Missing the digits argument.",
}

func callParenthesesRange(sourceFile *ast.SourceFile, node *ast.Node) (core.TextRange, core.TextRange, bool) {
	call := node.AsCallExpression()
	if call == nil || call.Expression == nil {
		return core.TextRange{}, core.TextRange{}, false
	}

	scanStart := call.Expression.End()
	if call.TypeArguments != nil && len(call.TypeArguments.Nodes) > 0 {
		scanStart = call.TypeArguments.End()
	}

	s := scanner.GetScannerForSourceFile(sourceFile, scanStart)
	var opening core.TextRange
	depth := 0
	foundOpening := false
	for s.TokenStart() < node.End() {
		switch s.Token() {
		case ast.KindOpenParenToken:
			if !foundOpening {
				opening = s.TokenRange()
				foundOpening = true
			}
			depth++
		case ast.KindCloseParenToken:
			if !foundOpening {
				return core.TextRange{}, core.TextRange{}, false
			}
			depth--
			if depth == 0 {
				return opening, s.TokenRange(), true
			}
		}
		s.Scan()
	}

	return core.TextRange{}, core.TextRange{}, false
}

// https://github.com/sindresorhus/eslint-plugin-unicorn/blob/v64.0.0/docs/rules/require-number-to-fixed-digits-argument.md
var RequireNumberToFixedDigitsArgumentRule = rule.Rule{
	Name:   "unicorn/require-number-to-fixed-digits-argument",
	Schema: rule.EmptyArraySchema,
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		zeroArguments := 0
		return rule.RuleListeners{
			ast.KindCallExpression: func(node *ast.Node) {
				call, ok := unicornutil.MatchDotMethodCall(node, unicornutil.DotMethodCallOptions{
					Method:              "toFixed",
					ArgumentsLength:     &zeroArguments,
					AllowOptionalMember: true,
				})
				if !ok {
					return
				}

				// Upstream intentionally exempts only a directly constructed
				// receiver. Calls on variables or factory results remain reportable,
				// even when they come from a Number-like library.
				object := ast.SkipParentheses(call.Object)
				if object != nil && object.Kind == ast.KindNewExpression {
					return
				}

				opening, closing, ok := callParenthesesRange(ctx.SourceFile, node)
				if !ok {
					return
				}

				reportRange := core.NewTextRange(opening.Pos(), closing.End())
				insertRange := core.NewTextRange(closing.Pos(), closing.Pos())
				ctx.ReportRangeWithFixes(
					reportRange,
					missingDigitsMessage,
					rule.RuleFixReplaceRange(insertRange, "0"),
				)
			},
		}
	},
}
