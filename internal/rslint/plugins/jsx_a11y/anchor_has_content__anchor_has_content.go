// Package anchor_has_content ports eslint-plugin-jsx-a11y's
// `anchor-has-content` rule. The rule enforces that <a> elements (and
// configured custom anchor components) carry user-perceivable content,
// either via children, a `title` / `aria-label` attribute, or an
// accessible-child fallback (children prop / dangerouslySetInnerHTML).
package jsx_a11y_plugin

import (
	_ "embed"
	"slices"

	"github.com/i2y/ramune/internal/rslint/plugins/jsx_a11y/jsxa11yutil"
	"github.com/i2y/ramune/internal/rslint/plugins/react/reactutil"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
)

//go:embed anchor_has_content__anchor_has_content.schema.json
var schemaJSON_anchor_has_content []byte

const errorMessage_anchor_has_content = "Anchors must have content and the content must be accessible by a screen reader."

type options_anchor_has_content struct {
	// components mirrors the upstream `options.components` array — extra tag
	// names that should be treated as anchors in addition to the literal
	// "a". The values are checked AS-IS against the resolved nodeType (after
	// `getElementType`'s polymorphic / componentMap resolution).
	components []string
}

func parseOptions_anchor_has_content(raw []any) options_anchor_has_content {
	opts := options_anchor_has_content{}
	if len(raw) == 0 {
		return opts
	}
	m, _ := raw[0].(map[string]interface{})
	opts.components = jsxa11yutil.StringSliceOption(m["components"])
	return opts
}

var AnchorHasContentRule = rule.Rule{
	Name:   "jsx-a11y/anchor-has-content",
	Schema: rule.NewSchema(schemaJSON_anchor_has_content),
	Run: func(ctx rule.RuleContext, rawOptions []any) rule.RuleListeners {
		opts := parseOptions_anchor_has_content(rawOptions)

		// Mirrors upstream `typeCheck = ['a'].concat(componentOptions)`.
		// The default anchor tag plus any rule-option-provided custom names.
		typeCheck := append([]string{"a"}, opts.components...)

		elementType := func(node *ast.Node) string {
			return jsxa11yutil.GetElementType(node, ctx.Settings)
		}

		check := func(node *ast.Node) {
			nodeType := elementType(node)
			if !slices.Contains(typeCheck, nodeType) {
				return
			}
			// Upstream calls `hasAccessibleChild(node.parent, elementType)`.
			// JsxAccessibleChildRoot normalizes the paired-vs-self-closing
			// AST split so HasAccessibleChild sees the same surface upstream
			// does, regardless of form.
			if jsxa11yutil.HasAccessibleChild(jsxa11yutil.JsxAccessibleChildRoot(node), elementType) {
				return
			}
			attrs := reactutil.GetJsxElementAttributes(node)
			// Upstream uses `hasAnyProp(attrs, ['title', 'aria-label'])` with
			// `hasProp`'s default `spreadStrict: true` — spread attributes
			// are opaque even when literal. HasAnyJsxPropStrict mirrors this.
			if jsxa11yutil.HasAnyJsxPropStrict(attrs, "title", "aria-label") {
				return
			}
			ctx.ReportNode(node, rule.RuleMessage{
				Id:          "anchorHasContent",
				Description: errorMessage_anchor_has_content,
			})
		}

		return rule.RuleListeners{
			ast.KindJsxOpeningElement:     check,
			ast.KindJsxSelfClosingElement: check,
		}
	},
}
