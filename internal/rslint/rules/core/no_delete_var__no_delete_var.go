package core

import (
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
)

// https://eslint.org/docs/latest/rules/no-delete-var
var NoDeleteVarRule = rule.Rule{
	Name:   "no-delete-var",
	Schema: rule.EmptyArraySchema,
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		return rule.RuleListeners{
			ast.KindDeleteExpression: func(node *ast.Node) {
				// SkipParentheses to match ESTree semantics: ESTree strips ParenthesizedExpression,
				// so ESLint sees `delete (x)` as deleting an Identifier directly.
				expr := ast.SkipParentheses(node.AsDeleteExpression().Expression)
				if expr != nil && expr.Kind == ast.KindIdentifier {
					ctx.ReportNode(node, rule.RuleMessage{
						Id:          "unexpected",
						Description: "Variables should not be deleted.",
					})
				}
			},
		}
	},
}
