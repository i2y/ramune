package react_plugin

import (
	_ "embed"

	"github.com/i2y/ramune/internal/rslint/plugins/react/reactutil"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/utils/ecmascript"
)

//go:embed jsx_props_no_spreading__jsx_props_no_spreading.schema.json
var schemaJSON_jsx_props_no_spreading []byte

type options_jsx_props_no_spreading struct {
	html, custom, explicitSpread string
	exceptions                   []string
}

var defaultOptions_jsx_props_no_spreading = options_jsx_props_no_spreading{
	html:           "enforce",
	custom:         "enforce",
	explicitSpread: "enforce",
}

// JsxPropsNoSpreadingRule disallows JSX prop spreading, with separate
// controls for intrinsic elements, custom components, and explicit object
// spreads.
var JsxPropsNoSpreadingRule = rule.Rule{
	Name:   "react/jsx-props-no-spreading",
	Schema: rule.NewSchema(schemaJSON_jsx_props_no_spreading),
	Run: func(ctx rule.RuleContext, rawOptions []any) rule.RuleListeners {
		opts := parseOptions_jsx_props_no_spreading(rawOptions)

		return rule.RuleListeners{
			ast.KindJsxSpreadAttribute: func(node *ast.Node) {
				parent := reactutil.GetJsxParentElement(node)
				tagName, hasTagName := jsxTagName(parent)

				if hasTagName {
					codeUnits := ecmascript.StringCodeUnits(tagName)
					if len(codeUnits) > 0 {
						// ESLint indexes the first UTF-16 code unit, rather than the
						// first Unicode code point. This matters for astral JSX names,
						// whose high surrogate has no case mapping.
						firstString := ecmascript.StringFromCodeUnits(codeUnits[:1])
						startsWithUpper := firstString == ecmascript.StringToUpperCase(firstString)
						isHTMLTag := !startsWithUpper
						isCustomTag := startsWithUpper || containsDot(tagName)
						isException := contains_jsx_props_no_spreading(opts.exceptions, tagName)

						if isHTMLTag && ((opts.html == "ignore" && !isException) || (opts.html != "ignore" && isException)) {
							return
						}
						if isCustomTag && ((opts.custom == "ignore" && !isException) || (opts.custom != "ignore" && isException)) {
							return
						}
					}
				}

				if opts.explicitSpread == "ignore" {
					argument := node.AsJsxSpreadAttribute().Expression
					argument = ast.SkipParentheses(argument)
					if argument != nil && argument.Kind == ast.KindObjectLiteralExpression && allObjectProperties(argument) {
						return
					}
				}

				ctx.ReportNode(node, rule.RuleMessage{
					Id:          "noSpreading",
					Description: "Prop spreading is forbidden",
				})
			},
		}
	},
}

func parseOptions_jsx_props_no_spreading(raw []any) options_jsx_props_no_spreading {
	opts := defaultOptions_jsx_props_no_spreading
	if len(raw) == 0 {
		return opts
	}
	config, _ := raw[0].(map[string]any)
	if config == nil {
		return opts
	}
	if value, ok := config["html"].(string); ok {
		opts.html = value
	}
	if value, ok := config["custom"].(string); ok {
		opts.custom = value
	}
	if value, ok := config["explicitSpread"].(string); ok {
		opts.explicitSpread = value
	}
	if values, ok := config["exceptions"].([]any); ok {
		opts.exceptions = make([]string, 0, len(values))
		for _, value := range values {
			if exception, ok := value.(string); ok {
				opts.exceptions = append(opts.exceptions, exception)
			}
		}
	}
	return opts
}

func jsxTagName(element *ast.Node) (string, bool) {
	tagName := reactutil.GetJsxTagName(element)
	if tagName == nil {
		return "", false
	}
	switch tagName.Kind {
	case ast.KindIdentifier:
		return tagName.AsIdentifier().Text, true
	case ast.KindThisKeyword:
		// ts-go parses a bare JSX `this` tag as ThisKeyword, while ESTree
		// exposes it as a JSXIdentifier named "this".
		return "this", true
	case ast.KindPropertyAccessExpression:
		propertyAccess := tagName.AsPropertyAccessExpression()
		property := propertyAccess.Name()
		if property == nil || property.Kind != ast.KindIdentifier {
			return "", false
		}

		// eslint-plugin-react v7.37.5 reads only the immediate object's
		// `name` when handling JSXMemberExpression. This preserves that
		// behavior for nested member tags, whose object has no `name`.
		objectName := "undefined"
		if object := propertyAccess.Expression; object != nil {
			switch object.Kind {
			case ast.KindIdentifier:
				objectName = object.AsIdentifier().Text
			case ast.KindThisKeyword:
				objectName = "this"
			}
		}
		return objectName + "." + property.AsIdentifier().Text, true
	default:
		// JSXNamespacedName and other tag forms are not JSXIdentifier or
		// JSXMemberExpression in ESTree, so upstream leaves tagName undefined.
		return "", false
	}
}

func allObjectProperties(object *ast.Node) bool {
	properties := object.AsObjectLiteralExpression().Properties
	if properties == nil {
		return true
	}
	for _, property := range properties.Nodes {
		switch property.Kind {
		case ast.KindPropertyAssignment, ast.KindMethodDeclaration,
			ast.KindShorthandPropertyAssignment, ast.KindGetAccessor, ast.KindSetAccessor:
		default:
			return false
		}
	}
	return true
}

func contains_jsx_props_no_spreading(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func containsDot(value string) bool {
	for _, char := range value {
		if char == '.' {
			return true
		}
	}
	return false
}
