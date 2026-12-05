package node_plugin

import (
	_ "embed"

	"github.com/i2y/ramune/internal/rslint/plugins/node/nodeutil"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/utils/moduleresolver"
)

//go:embed no_restricted_import__no_restricted_import.schema.json
var schemaJSON_no_restricted_import []byte

// https://github.com/eslint-community/eslint-plugin-n/blob/v18.3.0/lib/rules/no-restricted-import.js
var NoRestrictedImportRule = rule.Rule{
	Name:   "node/no-restricted-import",
	Schema: rule.NewSchema(schemaJSON_no_restricted_import),
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		restrictions := nodeutil.ParseRestrictions(options)
		if len(restrictions) == 0 {
			return nil
		}
		var resolutionOptions [2]*moduleresolver.Options
		return nodeutil.VisitImports(ctx, nodeutil.ImportVisitorOptions{IncludeCore: true}, func(source *ast.Node, name string, typeOnly bool) {
			message := restrictions.Match(name, func() string {
				if ctx.Program() == nil {
					return ""
				}
				index := 0
				if typeOnly {
					index = 1
				}
				if resolutionOptions[index] == nil {
					resolution := nodeutil.ImportResolutionOptions(ctx, typeOnly, nil)
					resolutionOptions[index] = &resolution
				}
				return nodeutil.ImportFilePath(ctx.Program(), name, ctx.SourceFile.FileName(), typeOnly, *resolutionOptions[index])
			})
			if message != nil {
				ctx.ReportNode(source, *message)
			}
		})
	},
}
