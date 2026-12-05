package typescript

import (
	_ "embed"

	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/utils"
)

//go:embed no_unused_expressions__no_unused_expressions.schema.json
var schemaJSON_no_unused_expressions []byte

func unusedExpressionMessage() rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "unusedExpression",
		Description: "Expected an assignment or function call and instead saw an expression.",
	}
}

// https://typescript-eslint.io/rules/no-unused-expressions
var NoUnusedExpressionsRule = rule.CreateRule(rule.Rule{
	Name:   "no-unused-expressions",
	Schema: rule.NewSchema(schemaJSON_no_unused_expressions),
	Run: func(ctx rule.RuleContext, rawOptions []any) rule.RuleListeners {
		opts := utils.ParseNoUnusedExpressionOptions(rawOptions)

		return rule.RuleListeners{
			ast.KindExpressionStatement: func(node *ast.Node) {
				exprStmt := node.AsExpressionStatement()
				if exprStmt == nil || exprStmt.Expression == nil {
					return
				}
				expr := exprStmt.Expression

				if !utils.IsDisallowedUnusedExpression(expr, opts) {
					return
				}

				if utils.IsDirectivePrologueStatementIncludingClassStaticBlocks(node) {
					return
				}

				ctx.ReportNode(node, unusedExpressionMessage())
			},
		}
	},
})
