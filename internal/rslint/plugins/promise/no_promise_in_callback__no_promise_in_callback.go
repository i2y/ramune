package promise_plugin

import (
	"github.com/i2y/ramune/internal/rslint/plugins/promise/promiseutil"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/utils"
)

const skipTransparent_no_promise_in_callback = ast.OEKParentheses

type Options_no_promise_in_callback struct {
	ExemptDeclarations bool
}

func parseOptions_no_promise_in_callback(options any) Options_no_promise_in_callback {
	opts := Options_no_promise_in_callback{}
	optsMap := utils.GetOptionsMap(options)
	if optsMap == nil {
		return opts
	}
	if value, ok := optsMap["exemptDeclarations"].(bool); ok {
		opts.ExemptDeclarations = value
	}
	return opts
}

func messageAvoidPromiseInCallback() rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "avoidPromiseInCallback",
		Description: "Avoid using promises inside of callbacks.",
	}
}

func isReturnExpression(node *ast.Node) bool {
	current := ast.WalkUpParenthesizedExpressions(node.Parent)
	return current != nil && current.Kind == ast.KindReturnStatement && !hasOptionalChain(node)
}

func hasOptionalChain(node *ast.Node) bool {
	node = ast.SkipOuterExpressions(node, skipTransparent_no_promise_in_callback)
	if node == nil {
		return false
	}
	if ast.IsOptionalChain(node) {
		return true
	}
	switch node.Kind {
	case ast.KindCallExpression:
		call := node.AsCallExpression()
		return call != nil && hasOptionalChain(call.Expression)
	case ast.KindPropertyAccessExpression:
		access := node.AsPropertyAccessExpression()
		return access != nil && hasOptionalChain(access.Expression)
	case ast.KindElementAccessExpression:
		access := node.AsElementAccessExpression()
		return access != nil && hasOptionalChain(access.Expression)
	case ast.KindNonNullExpression:
		expression := node.AsNonNullExpression()
		return expression != nil && hasOptionalChain(expression.Expression)
	default:
		return false
	}
}

func isPromiseCallback_no_promise_in_callback(node *ast.Node) bool {
	if node == nil || (node.Kind != ast.KindFunctionExpression && node.Kind != ast.KindArrowFunction) {
		return false
	}
	parent := ast.WalkUpParenthesizedExpressions(node.Parent)
	return promiseutil.IsMemberCall(parent, "then") || promiseutil.IsMemberCall(parent, "catch")
}

func firstParameterName(node *ast.Node) string {
	if node == nil || node.Parameters() == nil || len(node.Parameters()) == 0 {
		return ""
	}
	param := node.Parameters()[0]
	if param == nil || !ast.IsParameterDeclaration(param) {
		return ""
	}
	if param.Parent != nil && ast.IsParameterPropertyDeclaration(param, param.Parent) {
		return ""
	}
	decl := param.AsParameterDeclaration()
	if decl.Initializer != nil || decl.DotDotDotToken != nil {
		return ""
	}
	name := decl.Name()
	if name != nil && ast.IsIdentifier(name) {
		return name.AsIdentifier().Text
	}
	return ""
}

func isCallbackContainer(node *ast.Node, opts Options_no_promise_in_callback) bool {
	if node == nil || isPromiseCallback_no_promise_in_callback(node) {
		return false
	}

	// Object/class methods, accessors, and constructors are callback containers
	// too: in ESTree their bodies are FunctionExpressions, so upstream flags a
	// method whose first parameter is err/error. tsgo represents them as
	// dedicated declaration kinds, so enumerate them here. exemptDeclarations
	// only affects FunctionDeclaration, matching upstream.
	isFunction := node.Kind == ast.KindFunctionExpression || node.Kind == ast.KindArrowFunction ||
		node.Kind == ast.KindMethodDeclaration || node.Kind == ast.KindGetAccessor ||
		node.Kind == ast.KindSetAccessor || node.Kind == ast.KindConstructor ||
		(!opts.ExemptDeclarations && node.Kind == ast.KindFunctionDeclaration)
	if !isFunction {
		return false
	}

	name := firstParameterName(node)
	return name == "err" || name == "error"
}

func findCallbackAncestor(node *ast.Node, opts Options_no_promise_in_callback) *ast.Node {
	for current := node.Parent; current != nil; current = current.Parent {
		if isCallbackContainer(current, opts) {
			return current
		}
	}
	return nil
}

var NoPromiseInCallbackRule = rule.Rule{
	Name: "promise/no-promise-in-callback",
	Run: func(ctx rule.RuleContext, _options []any) rule.RuleListeners {
		options := rule.LegacyUnwrapOptions(_options)
		opts := parseOptions_no_promise_in_callback(options)
		return rule.RuleListeners{
			ast.KindCallExpression: func(node *ast.Node) {
				if !promiseutil.IsPromiseLikeCall(node) || isReturnExpression(node) {
					return
				}
				if findCallbackAncestor(node, opts) == nil {
					return
				}
				callee := ast.SkipOuterExpressions(node.AsCallExpression().Expression, skipTransparent_no_promise_in_callback)
				if callee == nil {
					callee = node
				}
				ctx.ReportNode(callee, messageAvoidPromiseInCallback())
			},
		}
	},
}
