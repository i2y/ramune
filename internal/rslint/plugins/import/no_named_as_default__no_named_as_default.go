package import_plugin

import (
	"fmt"

	import_utils "github.com/i2y/ramune/internal/rslint/plugins/import/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/utils/modules"
)

// https://github.com/import-js/eslint-plugin-import/blob/v2.32.0/src/rules/no-named-as-default.js
var NoNamedAsDefaultRule = rule.Rule{
	Name:                 "import/no-named-as-default",
	RequiresCrossFileAST: true,
	Schema:               rule.EmptyArraySchema,
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		checkDefault := func(node *ast.Node) {
			declaration := node.AsImportDeclaration()
			if declaration.ImportClause == nil {
				return
			}
			name := declaration.ImportClause.Name()
			if name == nil || name.Text() == "default" {
				return
			}
			source := modules.SourceFromSpecifier(declaration.ModuleSpecifier)
			if !import_utils.MayHaveExport(ctx, source, name.Text()) {
				return
			}

			// The shared map supplies module resolution and export metadata.
			// Parser errors in dependencies are not reproduced as rule reports.
			exports, ok := import_utils.GetExportMap(ctx, source)
			if !ok || !exports.HasDefault() || exports.Get(name.Text()) == nil {
				return
			}
			// v2.32.0 compares the immediate re-export modules, even when the
			// original exported names differ. Local aliases and stars do not
			// qualify for this exemption.
			if source := exports.ReexportSource(name.Text()); source != "" && source == exports.ReexportSource("default") {
				return
			}

			ctx.ReportNode(name, rule.RuleMessage{
				Id:          "noNamedAsDefault",
				Description: fmt.Sprintf("Using exported name '%s' as identifier for default import.", name.Text()),
			})
		}

		// The upstream ExportDefaultSpecifier listener handles Babel's
		// `export name from "module"` proposal, which tsgo does not parse.
		return rule.RuleListeners{
			ast.KindImportDeclaration:   checkDefault,
			ast.KindJSImportDeclaration: checkDefault,
		}
	},
}
