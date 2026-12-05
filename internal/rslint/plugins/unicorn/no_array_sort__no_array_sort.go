// Ported from eslint-plugin-unicorn v75.0.0; see LICENSE.
package unicorn_plugin

import (
	_ "embed"
	"github.com/i2y/ramune/internal/rslint/plugins/unicorn/unicornutil"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/utils"
)

//go:embed no_array_sort__no_array_sort.schema.json
var schemaJSON_no_array_sort []byte

var NoArraySortRule = rule.Rule{
	Name:   "unicorn/no-array-sort",
	Schema: rule.NewSchema(schemaJSON_no_array_sort),
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		allowStatement := unicornutil.AllowArrayMutationStatement(options)
		maximumArguments := 1
		return rule.RuleListeners{
			ast.KindCallExpression: func(node *ast.Node) {
				call, ok := unicornutil.MatchDotMethodCall(node, unicornutil.DotMethodCallOptions{
					Method:              "sort",
					MaximumArguments:    &maximumArguments,
					RejectSpreadElement: true,
					AllowOptionalMember: true,
				})
				if !ok {
					return
				}
				if args := node.Arguments(); len(args) > 0 && unicornutil.IsNodeValueNotFunction(utils.ESTreeRuntimeExpression(args[0])) {
					return
				}
				unicornutil.ReportArrayMutation(ctx, call, "toSorted", allowStatement)
			},
		}
	},
}
