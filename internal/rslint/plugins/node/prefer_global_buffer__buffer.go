package node_plugin

import (
	"cmp"
	_ "embed"
	"slices"

	"github.com/i2y/ramune/internal/rslint/plugins/node/nodeutil"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/utils/referencetracker"
)

//go:embed prefer_global_buffer__buffer.schema.json
var schemaJSON_prefer_global_buffer []byte

// https://github.com/eslint-community/eslint-plugin-n/blob/v18.3.0/lib/rules/prefer-global/buffer.js
var PreferGlobalBufferRule = rule.Rule{
	Name:   "node/prefer-global/buffer",
	Schema: rule.NewSchema(schemaJSON_prefer_global_buffer),
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		preferModule := len(options) > 0 && options[0] == "never"
		message := rule.RuleMessage{
			Id:          "preferGlobal",
			Description: "Unexpected use of 'require(\"buffer\").Buffer'. Use the global variable 'Buffer' instead.",
		}
		if preferModule {
			message = rule.RuleMessage{
				Id:          "preferModule",
				Description: "Unexpected use of the global variable 'Buffer'. Use 'require(\"buffer\").Buffer' instead.",
			}
		}
		return rule.RuleListeners{rule.ListenerOnExit(ast.KindEndOfFile): func(*ast.Node) {
			var references []*ast.Node
			trace := map[string]*nodeutil.ReferenceTrace{
				"Buffer": {Read: func(node *ast.Node) {
					references = append(references, node)
				}},
			}
			if preferModule {
				referencetracker.New(ctx).TrackGlobals(trace)
			} else {
				nodeutil.NewReferenceTracker(ctx).TrackModules(map[string]*nodeutil.ReferenceTrace{
					"buffer": {Properties: trace},
				})
			}
			// Tracking visits entry points separately; diagnostics follow source order.
			slices.SortStableFunc(references, func(a, b *ast.Node) int {
				return cmp.Compare(a.Pos(), b.Pos())
			})
			for _, node := range references {
				ctx.ReportNode(node, message)
			}
		}}
	},
}
