package promise_plugin

import (
	_ "embed"

	"github.com/i2y/ramune/internal/rslint/plugins/promise/promiseutil"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
)

//go:embed no_return_wrap__no_return_wrap.schema.json
var schemaJSON_no_return_wrap []byte

const skipTransparent_no_return_wrap = ast.OEKParentheses

type Options_no_return_wrap struct {
	AllowReject bool
}

func parseOptions_no_return_wrap(options []any) Options_no_return_wrap {
	opts := Options_no_return_wrap{}
	if len(options) == 0 {
		return opts
	}
	optsMap, _ := options[0].(map[string]interface{})
	opts.AllowReject, _ = optsMap["allowReject"].(bool)
	return opts
}

func buildResolveMessage() rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "resolve",
		Description: "Avoid wrapping return values in Promise.resolve",
	}
}

func buildRejectMessage() rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "reject",
		Description: "Expected throw instead of Promise.reject",
	}
}

func checkCallExpression(ctx rule.RuleContext, opts Options_no_return_wrap, callNode *ast.Node, reportNode *ast.Node) {
	if !isInPromise(reportNode) {
		return
	}
	// Bail on optional calls: Promise.resolve?.()
	if callNode.AsCallExpression().QuestionDotToken != nil {
		return
	}
	callee := ast.SkipOuterExpressions(callNode.AsCallExpression().Expression, skipTransparent_no_return_wrap)
	if callee == nil || !ast.IsPropertyAccessExpression(callee) {
		return
	}
	prop := callee.AsPropertyAccessExpression()
	if prop.QuestionDotToken != nil {
		return
	}
	object := ast.SkipOuterExpressions(prop.Expression, skipTransparent_no_return_wrap)
	if object == nil || !ast.IsIdentifier(object) || object.AsIdentifier().Text != "Promise" {
		return
	}
	name := prop.Name()
	if name == nil || !ast.IsIdentifier(name) {
		return
	}
	switch name.AsIdentifier().Text {
	case "resolve":
		ctx.ReportNode(reportNode, buildResolveMessage())
	case "reject":
		if !opts.AllowReject {
			ctx.ReportNode(reportNode, buildRejectMessage())
		}
	}
}

func isInPromise(node *ast.Node) bool {
	functionNode := nearestFunctionBoundary(node)
	if functionNode == nil {
		return false
	}
	for {
		parent := functionNode.Parent
		for parent != nil && ast.IsOuterExpression(parent, skipTransparent_no_return_wrap) {
			parent = parent.Parent
		}
		if parent == nil || !ast.IsPropertyAccessExpression(parent) {
			break
		}
		prop := parent.AsPropertyAccessExpression()
		if ast.SkipOuterExpressions(prop.Expression, skipTransparent_no_return_wrap) != functionNode {
			break
		}
		name := prop.Name()
		if name == nil || !ast.IsIdentifier(name) || name.AsIdentifier().Text != "bind" {
			break
		}
		call := parent.Parent
		for call != nil && ast.IsOuterExpression(call, skipTransparent_no_return_wrap) {
			call = call.Parent
		}
		if call == nil || !ast.IsCallExpression(call) || ast.SkipOuterExpressions(call.AsCallExpression().Expression, skipTransparent_no_return_wrap) != parent {
			break
		}
		functionNode = call
	}
	cur := functionNode.Parent
	for cur != nil && ast.IsOuterExpression(cur, skipTransparent_no_return_wrap) {
		cur = cur.Parent
	}
	return cur != nil && promiseutil.IsPromiseLikeCall(cur)
}

// nearestFunctionBoundary mirrors eslint-plugin-promise's no-return-wrap,
// which only considers ArrowFunctionExpression/FunctionExpression ancestors
// (filtering out FunctionDeclaration) when locating the enclosing function.
func nearestFunctionBoundary(node *ast.Node) *ast.Node {
	for cur := node.Parent; cur != nil; cur = cur.Parent {
		switch cur.Kind {
		case ast.KindFunctionExpression,
			ast.KindArrowFunction,
			ast.KindMethodDeclaration,
			ast.KindGetAccessor,
			ast.KindSetAccessor,
			ast.KindConstructor:
			return cur
		}
	}
	return nil
}

func isExpressionBodyArrowCall(node *ast.Node) bool {
	if node == nil || !ast.IsCallExpression(node) {
		return false
	}
	parent := node.Parent
	for parent != nil && ast.IsOuterExpression(parent, skipTransparent_no_return_wrap) {
		parent = parent.Parent
	}
	if parent == nil || parent.Kind != ast.KindArrowFunction {
		return false
	}
	return ast.SkipOuterExpressions(parent.Body(), skipTransparent_no_return_wrap) == node
}

var NoReturnWrapRule = rule.Rule{
	Name:   "promise/no-return-wrap",
	Schema: rule.NewSchema(schemaJSON_no_return_wrap),
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		opts := parseOptions_no_return_wrap(options)
		return rule.RuleListeners{
			ast.KindReturnStatement: func(node *ast.Node) {
				arg := node.AsReturnStatement().Expression
				if arg != nil {
					arg = ast.SkipOuterExpressions(arg, skipTransparent_no_return_wrap)
				}
				if arg == nil || !ast.IsCallExpression(arg) {
					return
				}
				checkCallExpression(ctx, opts, arg, node)
			},
			ast.KindCallExpression: func(node *ast.Node) {
				if isExpressionBodyArrowCall(node) {
					checkCallExpression(ctx, opts, node, node)
				}
			},
		}
	},
}
