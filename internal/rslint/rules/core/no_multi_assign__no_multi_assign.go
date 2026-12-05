package core

import (
	_ "embed"

	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
)

//go:embed no_multi_assign__no_multi_assign.schema.json
var schemaJSON_no_multi_assign []byte

// https://eslint.org/docs/latest/rules/no-multi-assign
var NoMultiAssignRule = rule.Rule{
	Name:   "no-multi-assign",
	Schema: rule.NewSchema(schemaJSON_no_multi_assign),
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		opts := parseOptions_no_multi_assign(options)

		return rule.RuleListeners{
			ast.KindBinaryExpression: func(node *ast.Node) {
				binExpr := node.AsBinaryExpression()
				if binExpr == nil || binExpr.OperatorToken == nil {
					return
				}
				if !ast.IsAssignmentOperator(binExpr.OperatorToken.Kind) {
					return
				}

				// ESTree drops ParenthesizedExpression nodes, so the rule's
				// `VariableDeclarator > AssignmentExpression.init`-style
				// selectors look through enclosing parens. tsgo keeps parens
				// explicit, so ascend past them to find the effective parent
				// and unwrap the parent's relevant child the same way.
				parent := ast.WalkUpParenthesizedExpressions(node.Parent)
				if parent == nil {
					return
				}

				switch parent.Kind {
				case ast.KindVariableDeclaration:
					decl := parent.AsVariableDeclaration()
					if decl != nil && decl.Initializer != nil &&
						ast.SkipParentheses(decl.Initializer) == node {
						ctx.ReportNode(node, buildMessage_no_multi_assign())
					}
				case ast.KindPropertyDeclaration:
					decl := parent.AsPropertyDeclaration()
					if decl != nil && decl.Initializer != nil &&
						ast.SkipParentheses(decl.Initializer) == node {
						ctx.ReportNode(node, buildMessage_no_multi_assign())
					}
				case ast.KindBinaryExpression:
					if opts.ignoreNonDeclaration {
						return
					}
					outer := parent.AsBinaryExpression()
					if outer == nil || outer.OperatorToken == nil {
						return
					}
					if !ast.IsAssignmentOperator(outer.OperatorToken.Kind) {
						return
					}
					if outer.Right != nil && ast.SkipParentheses(outer.Right) == node {
						ctx.ReportNode(node, buildMessage_no_multi_assign())
					}
				}
			},
		}
	},
}

type noMultiAssignOptions struct {
	ignoreNonDeclaration bool
}

func parseOptions_no_multi_assign(options []any) noMultiAssignOptions {
	opts := noMultiAssignOptions{ignoreNonDeclaration: false}
	if len(options) == 0 {
		return opts
	}
	m, _ := options[0].(map[string]any)
	if v, ok := m["ignoreNonDeclaration"].(bool); ok {
		opts.ignoreNonDeclaration = v
	}
	return opts
}

func buildMessage_no_multi_assign() rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "unexpectedChain",
		Description: "Unexpected chained assignment.",
	}
}
