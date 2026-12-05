// Ported from eslint-plugin-unicorn v75.0.0; see LICENSE.
package unicorn_plugin

import (
	_ "embed"
	"github.com/i2y/ramune/internal/rslint/plugins/unicorn/unicornutil"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
)

//go:embed no_array_reverse__no_array_reverse.schema.json
var schemaJSON_no_array_reverse []byte

var NoArrayReverseRule = rule.Rule{
	Name:   "unicorn/no-array-reverse",
	Schema: rule.NewSchema(schemaJSON_no_array_reverse),
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		allowStatement := unicornutil.AllowArrayMutationStatement(options)
		maximumArguments := 0
		return rule.RuleListeners{
			ast.KindCallExpression: func(node *ast.Node) {
				call, ok := unicornutil.MatchDotMethodCall(node, unicornutil.DotMethodCallOptions{
					Method:              "reverse",
					MaximumArguments:    &maximumArguments,
					RejectSpreadElement: true,
					AllowOptionalMember: true,
				})
				if !ok {
					return
				}

				unicornutil.ReportArrayMutation(ctx, call, "toReversed", allowStatement)
			},
		}
	},
}
