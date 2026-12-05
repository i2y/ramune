package core

import (
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/shim/core"
	"github.com/i2y/ramune/internal/rslint/utils"
)

// https://eslint.org/docs/latest/rules/no-div-regex
var NoDivRegexRule = rule.Rule{
	Name:   "no-div-regex",
	Schema: rule.EmptyArraySchema,
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		return rule.RuleListeners{
			ast.KindRegularExpressionLiteral: func(node *ast.Node) {
				text := node.Text()
				if len(text) < 2 || text[1] != '=' {
					return
				}

				ctx.ReportNodeWithDeferredFixes(node, rule.RuleMessage{
					Id:          "unexpected",
					Description: "A regular expression literal can be confused with '/='.",
				}, func() []rule.RuleFix {
					eqPos := utils.TrimNodeTextRange(ctx.SourceFile, node).Pos() + 1
					return []rule.RuleFix{
						rule.RuleFixReplaceRange(core.NewTextRange(eqPos, eqPos+1), "[=]"),
					}
				})
			},
		}
	},
}
