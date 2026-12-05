package unicorn_plugin

import (
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/utils"
	"github.com/i2y/ramune/internal/rslint/utils/cfg"
)

const messageID_no_useless_else = "no-useless-else"

var unexpectedElse = rule.RuleMessage{
	Id:          messageID_no_useless_else,
	Description: "Unexpected `else` after a statement that exits.",
}

var NoUselessElseRule = rule.Rule{
	Name:   "unicorn/" + messageID_no_useless_else,
	Schema: rule.EmptyArraySchema,
	Run: func(ctx rule.RuleContext, _ []any) rule.RuleListeners {
		var roots map[*ast.Node]map[*ast.Node]bool
		var analysis *exitAnalysis
		return rule.RuleListeners{
			rule.ListenerOnExit(ast.KindIfStatement): func(node *ast.Node) {
				statement := node.AsIfStatement()
				if !isCandidate(node) {
					return
				}
				root := cfg.RootOf(node)
				if root == nil {
					return
				}
				if analysis == nil {
					analysis = &exitAnalysis{ctx: &ctx}
					roots = make(map[*ast.Node]map[*ast.Node]bool)
				}
				exits, analyzed := roots[root]
				if !analyzed {
					exits = analysis.analyze(root)
					roots[root] = exits
				}
				if !exits[node] {
					return
				}
				token, ok := utils.TokenAtOrAfter(ctx.SourceFile, statement.ThenStatement.End())
				if !ok || token.Kind != ast.KindElseKeyword {
					return
				}
				ctx.ReportRangeWithDeferredFixes(token.Range(), unexpectedElse, func() []rule.RuleFix {
					return buildFix_no_useless_else(&ctx, node)
				})
			},
		}
	},
}

func isCandidate(node *ast.Node) bool {
	stmt := node.AsIfStatement()
	return stmt.ThenStatement != nil && stmt.ElseStatement != nil &&
		node.Parent != nil && node.Parent.Kind != ast.KindModuleBlock && node.Parent.CanHaveStatements()
}
