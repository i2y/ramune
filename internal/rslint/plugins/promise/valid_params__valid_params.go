package promise_plugin

import (
	"fmt"
	"strconv"

	"github.com/i2y/ramune/internal/rslint/plugins/promise/promiseutil"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/utils"
)

const skipTransparent_valid_params = ast.OEKParentheses

type Options_valid_params struct {
	Exclude map[string]bool
}

func parseOptions_valid_params(options any) Options_valid_params {
	opts := Options_valid_params{Exclude: map[string]bool{}}
	optsMap := utils.GetOptionsMap(options)
	if optsMap == nil {
		return opts
	}
	switch arr := optsMap["exclude"].(type) {
	case []interface{}:
		for _, item := range arr {
			if name, ok := item.(string); ok {
				opts.Exclude[name] = true
			}
		}
	case []string:
		for _, name := range arr {
			opts.Exclude[name] = true
		}
	}
	return opts
}

func buildRequireOneOptionalArgumentMessage(name string, numArgs int) rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "requireOneOptionalArgument",
		Description: fmt.Sprintf("Promise.%s() requires 0 or 1 arguments, but received %d", name, numArgs),
		Data: map[string]string{
			"name":    name,
			"numArgs": strconv.Itoa(numArgs),
		},
	}
}

func buildRequireOneArgumentMessage(name string, numArgs int) rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "requireOneArgument",
		Description: fmt.Sprintf("Promise.%s() requires 1 argument, but received %d", name, numArgs),
		Data: map[string]string{
			"name":    name,
			"numArgs": strconv.Itoa(numArgs),
		},
	}
}

func buildRequireTwoOptionalArgumentsMessage(name string, numArgs int) rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "requireTwoOptionalArguments",
		Description: fmt.Sprintf("Promise.%s() requires 1 or 2 arguments, but received %d", name, numArgs),
		Data: map[string]string{
			"name":    name,
			"numArgs": strconv.Itoa(numArgs),
		},
	}
}

func calledMemberName(node *ast.Node) string {
	if node == nil || !ast.IsCallExpression(node) {
		return ""
	}
	callee := ast.SkipOuterExpressions(node.AsCallExpression().Expression, skipTransparent_valid_params)
	if callee == nil || !ast.IsPropertyAccessExpression(callee) {
		return ""
	}
	name := callee.AsPropertyAccessExpression().Name()
	if name == nil || !ast.IsIdentifier(name) {
		return ""
	}
	return name.AsIdentifier().Text
}

var ValidParamsRule = rule.Rule{
	Name: "promise/valid-params",
	Run: func(ctx rule.RuleContext, _options []any) rule.RuleListeners {
		options := rule.LegacyUnwrapOptions(_options)
		opts := parseOptions_valid_params(options)
		return rule.RuleListeners{
			ast.KindCallExpression: func(node *ast.Node) {
				if !promiseutil.IsPromiseLikeCall(node) {
					return
				}

				name := calledMemberName(node)
				if name == "" || opts.Exclude[name] {
					return
				}
				numArgs := len(node.AsCallExpression().Arguments.Nodes)

				switch name {
				case "resolve", "reject":
					if numArgs > 1 {
						ctx.ReportNode(node, buildRequireOneOptionalArgumentMessage(name, numArgs))
					}
				case "then":
					if numArgs < 1 || numArgs > 2 {
						ctx.ReportNode(node, buildRequireTwoOptionalArgumentsMessage(name, numArgs))
					}
				case "race", "all", "allSettled", "any", "catch", "finally":
					if numArgs != 1 {
						ctx.ReportNode(node, buildRequireOneArgumentMessage(name, numArgs))
					}
				}
			},
		}
	},
}
