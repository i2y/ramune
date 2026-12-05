package node_plugin

import (
	"cmp"
	_ "embed"
	"slices"

	"github.com/i2y/ramune/internal/rslint/plugins/node/nodeutil"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
)

//go:embed prefer_global_text_encoder__text_encoder.schema.json
var schemaJSON_prefer_global_text_encoder []byte

// https://github.com/eslint-community/eslint-plugin-n/blob/v18.3.0/lib/rules/prefer-global/text-encoder.js
var TextEncoderRule = rule.Rule{
	Name:   "node/prefer-global/text-encoder",
	Schema: rule.NewSchema(schemaJSON_prefer_global_text_encoder),
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		preferModule := len(options) > 0 && options[0] == "never"
		return rule.RuleListeners{rule.ListenerOnExit(ast.KindEndOfFile): func(*ast.Node) {
			message := rule.RuleMessage{
				Id:          "preferGlobal",
				Description: "Unexpected use of 'require(\"util\").TextEncoder'. Use the global variable 'TextEncoder' instead.",
			}
			if preferModule {
				message = rule.RuleMessage{
					Id:          "preferModule",
					Description: "Unexpected use of the global variable 'TextEncoder'. Use 'require(\"util\").TextEncoder' instead.",
				}
			}
			var nodes []*ast.Node
			trace := &nodeutil.ReferenceTrace{Read: func(node *ast.Node) {
				nodes = append(nodes, node)
			}}
			tracker := nodeutil.NewReferenceTracker(ctx)
			if preferModule {
				tracker.TrackGlobals(map[string]*nodeutil.ReferenceTrace{"TextEncoder": trace})
			} else {
				tracker.TrackModules(map[string]*nodeutil.ReferenceTrace{
					"util": {Properties: map[string]*nodeutil.ReferenceTrace{"TextEncoder": trace}},
				})
			}
			slices.SortStableFunc(nodes, func(a, b *ast.Node) int { return cmp.Compare(a.Pos(), b.Pos()) })
			for _, node := range nodes {
				ctx.ReportNode(node, message)
			}
		}}
	},
}
