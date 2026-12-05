package rstest

import (
	_ "embed"
	"fmt"

	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/shim/core"
	"github.com/i2y/ramune/internal/rslint/utils"
)

// Rstest's mock transform sees neither parentheses nor TypeScript's type-only
// syntax: `as`, `satisfies` and `!` are erased before it runs, and it reads
// through parentheses. So `(rs as any).mock('./dep')`, `rs!.mock('./dep')` and
// `(rs.mock)(('./dep'))` are rewritten exactly like the bare form.
// rstestUtils.ParseRstestPluginManagedCall reads the receiver and the callee
// that way; the argument here is read through utils.SkipAssertionsAndParens for
// the same reason.

//go:embed prefer_import_in_mock__prefer_import_in_mock.schema.json
var schemaJSON_prefer_import_in_mock []byte

// mockMethods are the module mock APIs whose first parameter is typed
// `string | Promise<T>`. `mockRequire` and `doMockRequire` take a `string`
// only — they mock the CommonJS entry, and a `Promise` is not part of their
// signature — so a path passed to either one stays as written.
var mockMethods = map[string]bool{
	"mock":   true,
	"doMock": true,
}

func buildPreferImportMessage(path string) rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "preferImport",
		Description: fmt.Sprintf("Replace %s with import(%s)", path, path),
		Data:        map[string]string{"path": path},
	}
}

type options_prefer_import_in_mock struct {
	Fixable bool
}

func parseOptions_prefer_import_in_mock(rawOptions []any) options_prefer_import_in_mock {
	opts := options_prefer_import_in_mock{Fixable: true}
	if len(rawOptions) == 0 {
		return opts
	}

	optsMap, _ := rawOptions[0].(map[string]any)
	if fixable, ok := optsMap["fixable"].(bool); ok {
		opts.Fixable = fixable
	}

	return opts
}

var PreferImportInMockRule = rule.Rule{
	Name:   "rstest/prefer-import-in-mock",
	Schema: rule.NewSchema(schemaJSON_prefer_import_in_mock),
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		opts := parseOptions_prefer_import_in_mock(options)

		return rule.RuleListeners{
			ast.KindCallExpression: func(node *ast.Node) {
				argument, path := mockPathArgument(node)
				if path == nil {
					return
				}

				// The path is reused as written rather than re-emitted from
				// the parsed string value, so an escape sequence, a quote
				// inside the path, and the project's quote style all survive.
				pathText := utils.TrimmedNodeText(ctx.SourceFile, path)
				message := buildPreferImportMessage(pathText)
				if !opts.Fixable {
					ctx.ReportNode(argument, message)
					return
				}

				ctx.ReportNodeWithDeferredFixes(argument, message, func() []rule.RuleFix {
					// The whole argument is replaced, so a `('./dep')` loses
					// its parentheses and a `'./dep' as string` loses an
					// assertion that no longer describes a promise. A comment
					// written in the space that goes would be deleted with it,
					// so the diagnostic then stands without a fix.
					argumentRange := utils.TrimNodeTextRange(ctx.SourceFile, argument)
					pathRange := utils.TrimNodeTextRange(ctx.SourceFile, path)
					if commentBetween(ctx, argumentRange, pathRange) {
						return nil
					}
					return []rule.RuleFix{
						rule.RuleFixReplaceRange(argumentRange, "import("+pathText+")"),
					}
				})
			},
		}
	},
}

// mockPathArgument returns the first argument of a `rs.mock` / `rs.doMock`
// call that Rstest's mock transform rewrites, together with the plain string
// naming the module inside it. Both are nil when the call is anything else.
func mockPathArgument(node *ast.Node) (*ast.Node, *ast.Node) {
	utility := rstestUtils.ParseRstestPluginManagedCall(node)
	if utility == nil || !mockMethods[utility.Member] || !rstestUtils.IsTransformablePosition(node) {
		return nil, nil
	}
	call := node.AsCallExpression()

	// An explicit type argument, `rs.mock<{ value: number }>('./module')`,
	// already states the mocked module's shape. Wrapping the path would pin
	// that argument against the real module's type instead, so the call is
	// left alone.
	if call.TypeArguments != nil && len(call.TypeArguments.Nodes) > 0 {
		return nil, nil
	}

	if call.Arguments == nil {
		return nil, nil
	}
	// The transform reads the path and the optional factory out of the
	// argument list positionally. It gives up on a spread, whose elements are
	// only known at run time, and a third argument fails the build outright;
	// neither failure is repaired by wrapping the path.
	arguments := call.Arguments.Nodes
	if len(arguments) == 0 || len(arguments) > 2 {
		return nil, nil
	}
	for _, argument := range arguments {
		if argument == nil || argument.Kind == ast.KindSpreadElement {
			return nil, nil
		}
	}

	// A template literal path is rejected by Rstest's build even without a
	// substitution, so only a quoted string reaches this far.
	path := utils.SkipAssertionsAndParens(arguments[0])
	if path == nil || path.Kind != ast.KindStringLiteral {
		return nil, nil
	}
	return arguments[0], path
}

// commentBetween reports whether a comment sits inside outer but outside
// inner, which is exactly the text a whole-argument replacement would drop.
func commentBetween(ctx rule.RuleContext, outer core.TextRange, inner core.TextRange) bool {
	comments := ctx.Comments.All()
	return utils.HasCommentInSpan(comments, outer.Pos(), inner.Pos()) ||
		utils.HasCommentInSpan(comments, inner.End(), outer.End())
}
