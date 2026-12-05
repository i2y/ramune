package promise_plugin

import (
	"slices"

	"github.com/i2y/ramune/internal/rslint/plugins/promise/promiseutil"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/utils"
)

const skipTransparent_always_return = ast.OEKParentheses

type Options_always_return struct {
	IgnoreLastCallback       bool
	IgnoreAssignmentVariable []string
}

func parseOptions_always_return(options any) Options_always_return {
	opts := Options_always_return{IgnoreAssignmentVariable: []string{"globalThis"}}
	optsMap := utils.GetOptionsMap(options)
	if optsMap == nil {
		return opts
	}
	if v, ok := optsMap["ignoreLastCallback"].(bool); ok {
		opts.IgnoreLastCallback = v
	}
	if arr, ok := optsMap["ignoreAssignmentVariable"].([]interface{}); ok {
		opts.IgnoreAssignmentVariable = make([]string, 0, len(arr))
		for _, item := range arr {
			if s, ok := item.(string); ok {
				opts.IgnoreAssignmentVariable = append(opts.IgnoreAssignmentVariable, s)
			}
		}
	}
	return opts
}

func buildThenShouldReturnOrThrowMessage() rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "thenShouldReturnOrThrow",
		Description: "Each then() should return a value or throw",
	}
}

func isInlineThenFunctionExpression(node *ast.Node) bool {
	if node == nil || !isFunctionWithBlockStatement(node) {
		return false
	}
	parent := node.Parent
	for parent != nil && ast.IsOuterExpression(parent, skipTransparent_always_return) {
		parent = parent.Parent
	}
	if parent == nil || !ast.IsCallExpression(parent) || !promiseutil.IsMemberCall(parent, "then") {
		return false
	}
	args := parent.Arguments()
	if len(args) == 0 {
		return false
	}
	firstArg := ast.SkipOuterExpressions(args[0], skipTransparent_always_return)
	return firstArg == node
}

func isFunctionWithBlockStatement(node *ast.Node) bool {
	switch node.Kind {
	case ast.KindFunctionExpression:
		return node.Body() != nil
	case ast.KindArrowFunction:
		body := node.Body()
		return body != nil && body.Kind == ast.KindBlock
	default:
		return false
	}
}

func isLastCallback(node *ast.Node) bool {
	if node == nil || node.Parent == nil {
		return false
	}
	target := node.Parent
	for target != nil && ast.IsOuterExpression(target, skipTransparent_always_return) {
		target = target.Parent
	}
	parent := target.Parent
	for parent != nil {
		if ast.IsOuterExpression(parent, skipTransparent_always_return) {
			target = parent
			parent = target.Parent
			continue
		}
		switch parent.Kind {
		case ast.KindExpressionStatement:
			return true
		case ast.KindVoidExpression:
			return true
		case ast.KindAwaitExpression:
			target = parent
			parent = target.Parent
			continue
		case ast.KindBinaryExpression:
			bin := parent.AsBinaryExpression()
			if bin == nil || bin.OperatorToken == nil || bin.OperatorToken.Kind != ast.KindCommaToken {
				return false
			}
			if ast.SkipOuterExpressions(bin.Right, skipTransparent_always_return) != target {
				return true
			}
			target = parent
			parent = target.Parent
			continue
		case ast.KindPropertyAccessExpression:
			prop := parent.AsPropertyAccessExpression()
			if prop == nil || ast.SkipOuterExpressions(prop.Expression, skipTransparent_always_return) != target {
				return false
			}
			call := parent.Parent
			if call != nil && ast.IsCallExpression(call) && (promiseutil.IsMemberCall(call, "catch") || promiseutil.IsMemberCall(call, "finally")) {
				target = call
				parent = target.Parent
				continue
			}
			return false
		default:
			return false
		}
	}
	return false
}

func bodyAlwaysReturnsOrThrows(fn *ast.Node) bool {
	body := fn.Body()
	if body == nil {
		return false
	}
	if body.Kind != ast.KindBlock {
		return true
	}
	return utils.StatementListCompletion(body.Statements()) == utils.CompletionTerminates
}

func hasIgnoredAssignment(body *ast.Node, ignoredVars []string) bool {
	if body == nil || body.Kind != ast.KindBlock || len(ignoredVars) == 0 {
		return false
	}
	for _, stmt := range body.Statements() {
		if isIgnoredAssignment(stmt, ignoredVars) {
			return true
		}
	}
	return false
}

func isIgnoredAssignment(stmt *ast.Node, ignoredVars []string) bool {
	if stmt == nil || stmt.Kind != ast.KindExpressionStatement {
		return false
	}
	expr := ast.SkipOuterExpressions(stmt.AsExpressionStatement().Expression, skipTransparent_always_return)
	if expr == nil || !ast.IsBinaryExpression(expr) {
		return false
	}
	bin := expr.AsBinaryExpression()
	if bin == nil || bin.OperatorToken == nil || !ast.IsAssignmentOperator(bin.OperatorToken.Kind) {
		return false
	}
	rootName := rootObjectName(bin.Left)
	return rootName != "" && slices.Contains(ignoredVars, rootName)
}

func rootObjectName(node *ast.Node) string {
	node = ast.SkipOuterExpressions(node, skipTransparent_always_return)
	if node == nil {
		return ""
	}
	switch node.Kind {
	case ast.KindIdentifier:
		return node.AsIdentifier().Text
	case ast.KindPropertyAccessExpression:
		return rootObjectName(node.AsPropertyAccessExpression().Expression)
	case ast.KindElementAccessExpression:
		return rootObjectName(node.AsElementAccessExpression().Expression)
	default:
		return ""
	}
}

var AlwaysReturnRule = rule.Rule{
	Name: "promise/always-return",
	Run: func(ctx rule.RuleContext, _options []any) rule.RuleListeners {
		options := rule.LegacyUnwrapOptions(_options)
		opts := parseOptions_always_return(options)
		return rule.RuleListeners{
			rule.ListenerOnExit(ast.KindFunctionExpression): func(node *ast.Node) {
				checkFunction(ctx, opts, node)
			},
			rule.ListenerOnExit(ast.KindArrowFunction): func(node *ast.Node) {
				checkFunction(ctx, opts, node)
			},
		}
	},
}

func checkFunction(ctx rule.RuleContext, opts Options_always_return, node *ast.Node) {
	if !isInlineThenFunctionExpression(node) {
		return
	}
	if opts.IgnoreLastCallback && isLastCallback(node) {
		return
	}
	if hasIgnoredAssignment(node.Body(), opts.IgnoreAssignmentVariable) && isLastCallback(node) {
		return
	}
	if !bodyAlwaysReturnsOrThrows(node) {
		ctx.ReportNode(node, buildThenShouldReturnOrThrowMessage())
	}
}
