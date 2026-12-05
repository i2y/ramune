package core

import (
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
)

// https://eslint.org/docs/latest/rules/no-nested-ternary
var NoNestedTernaryRule = rule.Rule{
	Name:   "no-nested-ternary",
	Schema: rule.EmptyArraySchema,
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		return rule.RuleListeners{
			ast.KindConditionalExpression: func(node *ast.Node) {
				cond := node.AsConditionalExpression()
				// ESTree strips parentheses; unwrap to match ESLint's AST view.
				if ast.IsConditionalExpression(ast.SkipParentheses(cond.WhenTrue)) ||
					ast.IsConditionalExpression(ast.SkipParentheses(cond.WhenFalse)) {
					ctx.ReportNode(node, rule.RuleMessage{
						Id:          "noNestedTernary",
						Description: "Do not nest ternary expressions.",
					})
				}
			},
		}
	},
}
