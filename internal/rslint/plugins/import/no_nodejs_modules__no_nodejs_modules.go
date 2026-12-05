package import_plugin

import (
	_ "embed"
	"slices"

	import_utils "github.com/i2y/ramune/internal/rslint/plugins/import/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/core"
	"github.com/i2y/ramune/internal/rslint/utils/modules"
)

//go:embed no_nodejs_modules__no_nodejs_modules.schema.json
var schemaJSON_no_nodejs_modules []byte

// https://github.com/import-js/eslint-plugin-import/blob/v2.32.0/src/rules/no-nodejs-modules.js
var NoNodejsModulesRule = rule.Rule{
	Name:   "import/no-nodejs-modules",
	Schema: rule.NewSchema(schemaJSON_no_nodejs_modules),
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		var allowed []any
		if len(options) > 0 {
			if opts, ok := options[0].(map[string]any); ok {
				allowed, _ = opts["allow"].([]any)
			}
		}
		var settings *import_utils.ModuleSettings
		var resolver *import_utils.ImportResolver
		reportedResolverError := false
		return import_utils.VisitModules(func(source modules.Source) {
			name := source.Specifier().Text()
			if slices.Contains(allowed, any(name)) {
				return
			}
			if resolver == nil {
				settings = import_utils.SettingsFor(ctx)
				resolver = import_utils.NewImportResolver(ctx)
			}
			path, _, resolveError := resolver.Resolve(source)
			if resolveError != "" && !reportedResolverError {
				ctx.ReportRange(core.NewTextRange(0, 0), rule.RuleMessage{Description: "Resolve error: " + resolveError})
				reportedResolverError = true
			}
			if settings.IsBuiltinSpecifier(name, path) {
				// Upstream reports the entire declaration/call, with no message ID or edits.
				ctx.ReportNode(source.Declaration(), rule.RuleMessage{Description: `Do not import Node.js builtin module "` + name + `"`})
			}
		}, import_utils.VisitModulesOptions{ESModule: true, Commonjs: true})
	},
}
