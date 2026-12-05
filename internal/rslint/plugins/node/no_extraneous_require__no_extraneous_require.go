package node_plugin

import (
	_ "embed"
	"slices"

	"github.com/i2y/ramune/internal/rslint/plugins/node/nodeutil"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/utils/moduleresolver"
	"github.com/i2y/ramune/internal/rslint/utils/packagejson"
)

//go:embed no_extraneous_require__no_extraneous_require.schema.json
var schemaJSON_no_extraneous_require []byte

// https://github.com/eslint-community/eslint-plugin-n/blob/v18.3.0/lib/rules/no-extraneous-require.js
var NoExtraneousRequireRule = rule.Rule{
	Name:   "node/no-extraneous-require",
	Schema: rule.NewSchema(schemaJSON_no_extraneous_require),
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		if !nodeutil.MayHaveRequire(ctx.SourceFile) {
			return nil
		}
		p := ctx.Program()
		fileName := ctx.SourceFile.FileName()
		if p == nil || fileName == "<input>" {
			return nil
		}
		pkg := packagejson.FindNearestValid(p, fileName)
		if pkg == nil {
			return nil
		}
		var opts map[string]any
		if len(options) > 0 {
			opts, _ = options[0].(map[string]any)
		}
		return rule.RuleListeners{
			rule.ListenerOnExit(ast.KindEndOfFile): func(*ast.Node) {
				allowed := nodeutil.StringListSetting("allowModules", opts, ctx.Settings)
				var resolution *moduleresolver.Options
				targets := map[string]string{}
				for _, target := range nodeutil.CollectRequireTargets(ctx) {
					specifier := target.Name
					name, found := targets[specifier]
					if !found {
						var resource string
						name, resource = nodeutil.ImportModuleName(specifier)
						if name != "" && (nodeutil.AllowsDependency(p, pkg, name) || slices.Contains(allowed, name) || nodeutil.HasTypeScriptAlias(p, fileName, resource)) {
							name = ""
						}
						if name != "" {
							if resolution == nil {
								value := nodeutil.RequireResolutionOptions(ctx, opts)
								resolution = &value
							}
							if moduleresolver.ResolveModule(p, resource, fileName, *resolution) == "" {
								name = ""
							}
						}
						targets[specifier] = name
					}
					if name != "" {
						ctx.ReportNode(target.Node, rule.RuleMessage{
							Id: "extraneous", Description: `"` + name + `" is extraneous.`,
							Data: map[string]string{"moduleName": name},
						})
					}
				}
			},
		}
	},
}
