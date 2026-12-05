// Package prefer_to_be implements the matcher-independent decision tree shared
// by Jest- and Rstest-flavoured prefer-to-be rules. Framework adapters own
// expect-call parsing, diagnostic wording and source edits.
package rules

import (
	"math"
	"strconv"

	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
)

type Kind uint8

const (
	KindToBe Kind = iota
	KindNull
	KindNaN
	KindUndefined
	KindDefined
)

type ExpectCall_prefer_to_be struct {
	Matcher      string
	MatcherEntry testFramework.MemberEntry
	MatcherCall  *ast.Node
	Modifiers    []testFramework.MemberEntry
}

type Runtime_prefer_to_be struct {
	Parse func(*ast.Node) *ExpectCall_prefer_to_be
}

type Match_prefer_to_be struct {
	Expect   *ExpectCall_prefer_to_be
	Kind     Kind
	NotEntry *testFramework.MemberEntry
}

type Config_prefer_to_be struct {
	Name string

	Prepare func(rule.RuleContext) Runtime_prefer_to_be
	Message func(Kind) rule.RuleMessage
	// BuildFixes is called only when autofixes are requested. Returning nil
	// leaves the eager diagnostic intact without attaching an unsafe edit.
	BuildFixes func(rule.RuleContext, Match_prefer_to_be) []rule.RuleFix

	// AllowFractionalNumbers selects Jest's policy. Rstest leaves it false to
	// follow Vitest and Rstest's recommendation to use toBeCloseTo for decimal
	// literals. Negative decimals use the same policy as positive decimals.
	AllowFractionalNumbers bool
	// IsSpecialIdentifier can reject locally shadowed undefined/NaN names. A
	// nil callback preserves eslint-plugin-jest's text-only upstream behavior.
	IsSpecialIdentifier func(rule.RuleContext, *ast.Node, string) bool
}

var equalityMatchers_prefer_to_be = map[string]bool{
	"toBe":          true,
	"toEqual":       true,
	"toStrictEqual": true,
}

func firstArgument(call *ExpectCall_prefer_to_be) *ast.Node {
	if call == nil || call.MatcherCall == nil {
		return nil
	}
	arguments := call.MatcherCall.Arguments()
	if len(arguments) == 0 {
		return nil
	}
	return testFramework.FollowTypeAssertionChain(arguments[0])
}

func findNot_prefer_to_be(modifiers []testFramework.MemberEntry) *testFramework.MemberEntry {
	for index := range modifiers {
		if modifiers[index].Name == "not" {
			return &modifiers[index]
		}
	}
	return nil
}

func isIdentifier(node *ast.Node, name string) bool {
	return node != nil && node.Kind == ast.KindIdentifier && node.AsIdentifier().Text == name
}

func isFractionalNumericLiteral(node *ast.Node) bool {
	if node == nil || node.Kind != ast.KindNumericLiteral {
		return false
	}
	value, err := strconv.ParseFloat(node.AsNumericLiteral().Text, 64)
	return err == nil && math.Floor(value) != math.Ceil(value)
}

func shouldUseToBe(argument *ast.Node, allowFractionalNumbers bool) bool {
	if argument == nil {
		return false
	}
	if argument.Kind == ast.KindPrefixUnaryExpression {
		unary := argument.AsPrefixUnaryExpression()
		if unary.Operator == ast.KindMinusToken {
			// Upstream only peels the unary operator here. A type assertion
			// nested inside it remains a non-literal; an assertion around the
			// entire negative number was already removed by firstArgument.
			argument = ast.SkipParentheses(unary.Operand)
		}
	}
	if argument == nil || (!allowFractionalNumbers && isFractionalNumericLiteral(argument)) {
		return false
	}

	switch argument.Kind {
	case ast.KindStringLiteral,
		ast.KindNumericLiteral,
		ast.KindBigIntLiteral,
		ast.KindTrueKeyword,
		ast.KindFalseKeyword,
		ast.KindNullKeyword,
		ast.KindNoSubstitutionTemplateLiteral,
		ast.KindTemplateExpression:
		return true
	default:
		return false
	}
}

func match_prefer_to_be(ctx rule.RuleContext, call *ExpectCall_prefer_to_be, config Config_prefer_to_be) (Match_prefer_to_be, bool) {
	if call == nil || call.MatcherEntry.Node == nil || call.MatcherCall == nil {
		return Match_prefer_to_be{}, false
	}
	notEntry := findNot_prefer_to_be(call.Modifiers)
	if notEntry != nil {
		switch call.Matcher {
		case "toBeUndefined":
			return Match_prefer_to_be{Expect: call, Kind: KindDefined, NotEntry: notEntry}, true
		case "toBeDefined":
			return Match_prefer_to_be{Expect: call, Kind: KindUndefined, NotEntry: notEntry}, true
		}
	}

	if !equalityMatchers_prefer_to_be[call.Matcher] {
		return Match_prefer_to_be{}, false
	}
	argument := firstArgument(call)
	if argument == nil {
		return Match_prefer_to_be{}, false
	}

	result := Match_prefer_to_be{Expect: call}
	switch {
	case argument.Kind == ast.KindNullKeyword:
		result.Kind = KindNull
	case isIdentifier(argument, "undefined") &&
		(config.IsSpecialIdentifier == nil || config.IsSpecialIdentifier(ctx, argument, "undefined")):
		if notEntry != nil {
			result.Kind = KindDefined
			result.NotEntry = notEntry
		} else {
			result.Kind = KindUndefined
		}
	case isIdentifier(argument, "NaN") &&
		(config.IsSpecialIdentifier == nil || config.IsSpecialIdentifier(ctx, argument, "NaN")):
		result.Kind = KindNaN
	case call.Matcher != "toBe" && shouldUseToBe(argument, config.AllowFractionalNumbers):
		result.Kind = KindToBe
	default:
		return Match_prefer_to_be{}, false
	}
	return result, true
}

func NewRule_prefer_to_be(config Config_prefer_to_be) rule.Rule {
	return rule.Rule{
		Name:   config.Name,
		Schema: rule.EmptyArraySchema,
		Run: func(ctx rule.RuleContext, _ []any) rule.RuleListeners {
			runtime := config.Prepare(ctx)
			// A matcher call can be reached from more than one call expression
			// in its own chain: the `.then()` of
			// `expect(p).resolves.toEqual(1).then(done)` resolves back to the
			// same `toEqual` call. Each assertion is reported once.
			reported := map[*ast.Node]struct{}{}
			return rule.RuleListeners{
				ast.KindCallExpression: func(node *ast.Node) {
					if runtime.Parse == nil || config.Message == nil {
						return
					}
					matched, ok := match_prefer_to_be(ctx, runtime.Parse(node), config)
					if !ok {
						return
					}
					if _, seen := reported[matched.Expect.MatcherCall]; seen {
						return
					}
					reported[matched.Expect.MatcherCall] = struct{}{}

					message := config.Message(matched.Kind)
					ctx.ReportNodeWithDeferredFixes(
						matched.Expect.MatcherEntry.Node,
						message,
						func() []rule.RuleFix {
							if config.BuildFixes == nil {
								return nil
							}
							return config.BuildFixes(ctx, matched)
						},
					)
				},
			}
		},
	}
}
