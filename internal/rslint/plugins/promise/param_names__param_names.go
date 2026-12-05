package promise_plugin

import (
	_ "embed"
	"fmt"

	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	esregexp "github.com/i2y/ramune/internal/rslint/utils/ecmascript/regexp"
)

//go:embed param_names__param_names.schema.json
var schemaJSON_param_names []byte

// skipTransparent only unwraps parens — ESLint's ESTree parser drops
// parentheses, so `new (Promise)(...)` and `new Promise((fn))` already have
// the identifier / function visible at the ESLint level. TS-only wrappers
// (type assertions, non-null, satisfies) are intentionally NOT unwrapped:
// the original rule treats `new (Promise as any)(...)` as not-a-Promise-
// constructor (callee.type !== 'Identifier') and skips silently, and we
// mirror that — a user writing `as` is often deliberately signalling "this
// isn't the standard Promise constructor, don't lint me".
const skipTransparent_param_names = ast.OEKParentheses

const (
	defaultResolvePattern = "^_?resolve$"
	defaultRejectPattern  = "^_?reject$"
)

type Options_param_names struct {
	ResolvePattern string
	RejectPattern  string
}

func parseOptions_param_names(options []any) Options_param_names {
	opts := Options_param_names{
		ResolvePattern: defaultResolvePattern,
		RejectPattern:  defaultRejectPattern,
	}
	if len(options) == 0 {
		return opts
	}
	optsMap, _ := options[0].(map[string]interface{})
	if v, ok := optsMap["resolvePattern"].(string); ok && v != "" {
		opts.ResolvePattern = v
	}
	if v, ok := optsMap["rejectPattern"].(string); ok && v != "" {
		opts.RejectPattern = v
	}
	return opts
}

func buildResolveParamNamesMessage(pattern string) rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "resolveParamNames",
		Description: fmt.Sprintf(`Promise constructor parameters must be named to match "%s"`, pattern),
	}
}

func buildRejectParamNamesMessage(pattern string) rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "rejectParamNames",
		Description: fmt.Sprintf(`Promise constructor parameters must be named to match "%s"`, pattern),
	}
}

// paramName returns the plain identifier name of a parameter, or "" if the
// parameter is a destructuring pattern, has a default value (AssignmentPattern
// in ESTree), or is a rest element — matching ESLint's `params[i].name`, which
// is only defined on Identifier-shaped parameters.
func paramName(param *ast.Node) string {
	if param == nil || !ast.IsParameterDeclaration(param) {
		return ""
	}
	decl := param.AsParameterDeclaration()
	if decl == nil {
		return ""
	}
	if decl.Initializer != nil || decl.DotDotDotToken != nil {
		return ""
	}
	name := decl.Name()
	if name == nil || !ast.IsIdentifier(name) {
		return ""
	}
	return name.AsIdentifier().Text
}

var ParamNamesRule = rule.Rule{
	Name:   "promise/param-names",
	Schema: rule.NewSchema(schemaJSON_param_names),
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		opts := parseOptions_param_names(options)
		// ECMAScript + Unicode flags mirror ESLint's `new RegExp(pattern, 'u')`
		// so user patterns using lookaround, backreferences, or `\p{...}` work
		// identically to the original rule (Go's standard `regexp` / RE2 does not).
		resolveRe, err := esregexp.Compile(opts.ResolvePattern, "u")
		if err != nil {
			return rule.RuleListeners{}
		}
		rejectRe, err := esregexp.Compile(opts.RejectPattern, "u")
		if err != nil {
			return rule.RuleListeners{}
		}

		return rule.RuleListeners{
			ast.KindNewExpression: func(node *ast.Node) {
				callee := ast.SkipOuterExpressions(node.AsNewExpression().Expression, skipTransparent_param_names)
				if callee == nil || !ast.IsIdentifier(callee) || callee.AsIdentifier().Text != "Promise" {
					return
				}
				args := node.Arguments()
				if len(args) != 1 {
					return
				}
				executor := ast.SkipOuterExpressions(args[0], skipTransparent_param_names)
				if executor == nil || !ast.IsFunctionExpressionOrArrowFunction(executor) {
					return
				}
				// Filter out the TS `this` parameter — it's a tsgo-specific
				// ParameterDeclaration that @typescript-eslint/parser strips
				// from `.params` before the ESLint rule sees it.
				params := make([]*ast.Node, 0, len(executor.Parameters()))
				for _, p := range executor.Parameters() {
					if !ast.IsThisParameter(p) {
						params = append(params, p)
					}
				}
				if len(params) == 0 {
					return
				}

				if resolveName := paramName(params[0]); resolveName != "" && !resolveRe.TestOrTimeout(resolveName) {
					ctx.ReportNode(params[0], buildResolveParamNamesMessage(opts.ResolvePattern))
				}
				if len(params) >= 2 {
					if rejectName := paramName(params[1]); rejectName != "" && !rejectRe.TestOrTimeout(rejectName) {
						ctx.ReportNode(params[1], buildRejectParamNamesMessage(opts.RejectPattern))
					}
				}
			},
		}
	},
}
