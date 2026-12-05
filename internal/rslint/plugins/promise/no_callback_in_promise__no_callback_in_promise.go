package promise_plugin

import (
	_ "embed"

	"github.com/i2y/ramune/internal/rslint/plugins/promise/promiseutil"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/utils"
)

//go:embed no_callback_in_promise__no_callback_in_promise.schema.json
var schemaJSON_no_callback_in_promise []byte

const skipTransparent_no_callback_in_promise = ast.OEKParentheses

var cbBlacklist = []string{"callback", "cb", "next", "done"}
var timeoutWhitelist = []string{"setImmediate", "setTimeout", "requestAnimationFrame", "nextTick"}

type Options_no_callback_in_promise struct {
	Exceptions  []string
	TimeoutsErr bool
}

func parseOptions_no_callback_in_promise(options []any) Options_no_callback_in_promise {
	opts := Options_no_callback_in_promise{}
	if len(options) == 0 {
		return opts
	}
	optsMap, _ := options[0].(map[string]interface{})
	opts.TimeoutsErr, _ = optsMap["timeoutsErr"].(bool)
	opts.Exceptions = utils.ToStringSlice(optsMap["exceptions"])
	return opts
}

func buildCallbackMessage() rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "callback",
		Description: "Avoid calling back inside of a promise.",
	}
}

// isCallbackName returns true if name is in cbBlacklist and not in exceptions.
func isCallbackName_no_callback_in_promise(name string, exceptions []string) bool {
	for _, e := range exceptions {
		if name == e {
			return false
		}
	}
	for _, cb := range cbBlacklist {
		if name == cb {
			return true
		}
	}
	return false
}

// isCallbackCall returns true if node is a call expression whose callee (skipping parens) is an
// identifier with a callback name.
func isCallbackCall(node *ast.Node, exceptions []string) bool {
	if !ast.IsCallExpression(node) {
		return false
	}
	callee := ast.SkipOuterExpressions(node.AsCallExpression().Expression, skipTransparent_no_callback_in_promise)
	return callee != nil && ast.IsIdentifier(callee) && isCallbackName_no_callback_in_promise(callee.AsIdentifier().Text, exceptions)
}

// getMemberCallName returns the member-property name (for a.foo()) or the direct identifier name
// (for foo()) from a call-expression callee. Returns "" for anything else.
func getMemberCallName(node *ast.Node) string {
	if !ast.IsCallExpression(node) {
		return ""
	}
	callee := ast.SkipOuterExpressions(node.AsCallExpression().Expression, skipTransparent_no_callback_in_promise)
	if ast.IsPropertyAccessExpression(callee) {
		propName := callee.AsPropertyAccessExpression().Name()
		if propName != nil && ast.IsIdentifier(propName) {
			return propName.AsIdentifier().Text
		}
		return ""
	}
	if ast.IsIdentifier(callee) {
		return callee.AsIdentifier().Text
	}
	return ""
}

func isPromiseMemberCall(node *ast.Node) bool {
	return promiseutil.IsMemberCall(node, "then") || promiseutil.IsMemberCall(node, "catch")
}

// isFunctionLike returns true for FunctionExpression and ArrowFunction nodes.
func isFunctionLike(node *ast.Node) bool {
	return node.Kind == ast.KindFunctionExpression || node.Kind == ast.KindArrowFunction
}

// isInsidePromise mirrors eslint-plugin-promise's lib/is-inside-promise:
// a FunctionExpression/ArrowFunction whose parent (skipping parens) is a .then()/.catch() call.
func isInsidePromise(node *ast.Node) bool {
	if !isFunctionLike(node) {
		return false
	}
	parent := node.Parent
	for parent != nil && ast.IsOuterExpression(parent, skipTransparent_no_callback_in_promise) {
		parent = parent.Parent
	}
	return parent != nil && isPromiseMemberCall(parent)
}

// isInsideTimeout mirrors eslint-plugin-promise's isInsideTimeout:
// a FunctionExpression/ArrowFunction whose parent (skipping parens) is a timeout whitelist call.
func isInsideTimeout(node *ast.Node) bool {
	if !isFunctionLike(node) {
		return false
	}
	parent := node.Parent
	for parent != nil && ast.IsOuterExpression(parent, skipTransparent_no_callback_in_promise) {
		parent = parent.Parent
	}
	if parent == nil {
		return false
	}
	name := getMemberCallName(parent)
	for _, t := range timeoutWhitelist {
		if name == t {
			return true
		}
	}
	return false
}

// ancestorSome walks up the parent chain and returns true if pred matches any ancestor.
func ancestorSome(node *ast.Node, pred func(*ast.Node) bool) bool {
	for cur := node.Parent; cur != nil; cur = cur.Parent {
		if pred(cur) {
			return true
		}
	}
	return false
}

var NoCallbackInPromiseRule = rule.Rule{
	Name:   "promise/no-callback-in-promise",
	Schema: rule.NewSchema(schemaJSON_no_callback_in_promise),
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		opts := parseOptions_no_callback_in_promise(options)
		return rule.RuleListeners{
			ast.KindCallExpression: func(node *ast.Node) {
				exceptions := opts.Exceptions

				if !isCallbackCall(node, exceptions) {
					// node is not itself a callback call — check if it is a promise callback
					// call (.then/.catch) whose first arg is a callback name, or handle
					// the timeoutsErr path.
					callExpr := node.AsCallExpression()
					var firstArg *ast.Node
					var firstArgName string
					if callExpr.Arguments != nil && len(callExpr.Arguments.Nodes) > 0 {
						firstArg = ast.SkipOuterExpressions(callExpr.Arguments.Nodes[0], skipTransparent_no_callback_in_promise)
						if firstArg != nil && ast.IsIdentifier(firstArg) {
							firstArgName = firstArg.AsIdentifier().Text
						}
					}

					if isPromiseMemberCall(node) {
						// Scenario A: a.then(cb) — callback passed directly as argument. Report the
						// unwrapped identifier (firstArg) to match upstream's node.arguments[0]; the raw
						// Nodes[0] would span the surrounding parens, e.g. `(cb)` instead of `cb`.
						if firstArgName != "" && isCallbackName_no_callback_in_promise(firstArgName, exceptions) {
							ctx.ReportNode(firstArg, buildCallbackMessage())
						}
						return
					}

					if !opts.TimeoutsErr {
						return
					}
					if firstArgName == "" {
						return
					}
				}

				// Scenario B/C/D: callback call (or named-arg call in timeoutsErr mode)
				// inside a promise handler.
				if ancestorSome(node, isInsidePromise) &&
					(opts.TimeoutsErr || !ancestorSome(node, isInsideTimeout)) {
					ctx.ReportNode(node, buildCallbackMessage())
				}
			},
		}
	},
}
