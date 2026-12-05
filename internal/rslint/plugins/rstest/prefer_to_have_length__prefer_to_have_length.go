package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/utils"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

func endsAtOnlyMatcher_prefer_to_have_length(parsed *rstestUtils.ParsedRstestExpectCall) bool {
	return len(parsed.Matchers) == 1 &&
		len(parsed.MemberEntries) > 0 &&
		parsed.MemberEntries[len(parsed.MemberEntries)-1].Node == parsed.MatcherEntry.Node
}

func isDiscardedAssertion_prefer_to_have_length(node *ast.Node) bool {
	for parent := node.Parent; parent != nil; parent = parent.Parent {
		if parent.Kind == ast.KindParenthesizedExpression {
			continue
		}
		return parent.Kind == ast.KindExpressionStatement
	}
	return false
}

func isSafeExpectedLength(node *ast.Node) bool {
	_, negativeZero, ok := testFramework.StaticNumericLiteral(node)
	return ok && !negativeZero
}

func isSafeLengthReceiver(node *ast.Node) bool {
	for node != nil {
		node = ast.SkipParentheses(node)
		switch node.Kind {
		case ast.KindAsExpression:
			node = node.AsAsExpression().Expression
		case ast.KindTypeAssertionExpression:
			node = node.AsTypeAssertion().Expression
		case ast.KindSatisfiesExpression:
			node = node.AsSatisfiesExpression().Expression
		case ast.KindNonNullExpression:
			node = node.AsNonNullExpression().Expression
		case ast.KindArrayLiteralExpression, ast.KindStringLiteral,
			ast.KindNoSubstitutionTemplateLiteral, ast.KindFunctionExpression,
			ast.KindArrowFunction:
			return true
		default:
			return false
		}
	}
	return false
}

func buildFixes_prefer_to_have_length(ctx rule.RuleContext, match shared.Match_prefer_to_have_length) []rule.RuleFix {
	parsed := match.Expect
	if !parsed.CanFix || parsed.Matcher != "toBe" {
		return nil
	}
	headArguments := parsed.HeadCall.Arguments()
	matcherArguments := parsed.MatcherCall.Arguments()
	if len(headArguments) != 1 || len(matcherArguments) != 1 || !isSafeLengthReceiver(match.Receiver) ||
		!isSafeExpectedLength(matcherArguments[0]) {
		return nil
	}

	lengthRanges, ok := testFramework.RemoveAccessorEntryRanges(ctx.SourceFile, ctx.Comments.All(), &match.LengthEntry)
	if !ok {
		return nil
	}
	matcherRange, matcherText, ok := testFramework.AccessorReplacement(ctx.SourceFile, parsed.MatcherEntry.Node, "toHaveLength")
	if !ok {
		return nil
	}

	fixes := make([]rule.RuleFix, 0, len(lengthRanges)+2)
	for _, textRange := range lengthRanges {
		fixes = append(fixes, rule.RuleFixRemoveRange(textRange))
	}
	fixes = append(fixes, rule.RuleFixReplaceRange(matcherRange, matcherText))

	for _, call := range []*ast.Node{parsed.HeadCall, parsed.MatcherCall} {
		if call.AsCallExpression().TypeArguments != nil {
			typeRange, ok := testFramework.CallTypeArgumentListRange(ctx.SourceFile, call)
			if !ok || utils.HasCommentInSpan(ctx.Comments.All(), typeRange.Pos(), typeRange.End()) {
				return nil
			}
			fixes = append(fixes, rule.RuleFixRemoveRange(typeRange))
		}
	}
	return fixes
}

var PreferToHaveLengthRule = shared.NewRule_prefer_to_have_length(shared.Config_prefer_to_have_length{
	Name:       "rstest/prefer-to-have-length",
	BuildFixes: buildFixes_prefer_to_have_length,
	Prepare: func(ctx rule.RuleContext) shared.Runtime_prefer_to_have_length {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		return shared.Runtime_prefer_to_have_length{Parse: func(node *ast.Node) []*shared.ExpectCall_prefer_to_have_length {
			parsed := analysis.ParseExpectCall(node)
			if parsed == nil ||
				parsed.Reason != rstestUtils.RstestExpectParseReasonNone ||
				parsed.Head == nil ||
				(parsed.Entry != rstestUtils.RstestExpectEntryCall && parsed.Entry != rstestUtils.RstestExpectEntrySoft) ||
				parsed.MatcherEntry == nil {
				return nil
			}
			for _, modifier := range parsed.Modifiers {
				if modifier != "not" {
					return nil
				}
			}

			onlyTerminalMatcher := endsAtOnlyMatcher_prefer_to_have_length(parsed)
			matches := make([]*shared.ExpectCall_prefer_to_have_length, 0, len(parsed.Matchers))
			for index := range parsed.Matchers {
				matcher := &parsed.Matchers[index]
				if testFramework.IsSubjectMutatingChaiMatcher(matcher.Name) {
					break
				}
				if matcher.Kind != rstestUtils.RstestExpectMatcherCall ||
					testFramework.IsComputedIdentifierAccessor(matcher.Entry.Node) {
					continue
				}
				matcherCall := rstestUtils.MatcherCall(&matcher.Entry)
				if matcherCall == nil {
					continue
				}
				matches = append(matches, &shared.ExpectCall_prefer_to_have_length{
					HeadCall:     parsed.Head,
					MatcherCall:  matcherCall,
					MatcherEntry: matcher.Entry,
					Matcher:      matcher.Name,
					CanFix:       onlyTerminalMatcher && parsed.Expression == matcherCall && isDiscardedAssertion_prefer_to_have_length(matcherCall),
				})
			}
			return matches
		}}
	},
})
