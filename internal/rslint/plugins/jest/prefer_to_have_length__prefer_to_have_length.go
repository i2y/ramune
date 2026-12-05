package jest

import (
	"fmt"

	jestUtils "github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/shim/core"
	"github.com/i2y/ramune/internal/rslint/utils"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

func parseLengthAccessor(arg *ast.Node) (*ast.Node, testFramework.MemberEntry, bool) {
	if arg == nil {
		return nil, testFramework.MemberEntry{}, false
	}
	arg = ast.SkipParentheses(arg)
	if arg == nil || ast.IsOptionalChain(arg) {
		return nil, testFramework.MemberEntry{}, false
	}

	var receiver, name *ast.Node
	switch arg.Kind {
	case ast.KindElementAccessExpression:
		element := arg.AsElementAccessExpression()
		receiver, name = element.Expression, ast.SkipParentheses(element.ArgumentExpression)
	case ast.KindPropertyAccessExpression:
		property := arg.AsPropertyAccessExpression()
		receiver, name = property.Expression, property.Name()
	default:
		return nil, testFramework.MemberEntry{}, false
	}
	if !jestUtils.IsNamedMember(name, "length") || receiver == nil {
		return nil, testFramework.MemberEntry{}, false
	}
	return receiver, testFramework.MemberEntry{Name: "length", Node: name}, true
}

func buildFixes_prefer_to_have_length(ctx rule.RuleContext, match shared.Match_prefer_to_have_length) []rule.RuleFix {
	parsed := match.Expect
	if !parsed.CanFix || len(parsed.MatcherCall.Arguments()) != 1 {
		return nil
	}
	beforeMatcher := jestUtils.ReceiverBeforeInvocation(parsed.MatcherCall)
	if beforeMatcher == nil {
		return nil
	}

	argList := parsed.MatcherCall.AsCallExpression().Arguments
	if argList == nil {
		return nil
	}
	fileText := ctx.SourceFile.Text()
	innerText := utils.TrimmedNodeText(ctx.SourceFile, match.Receiver)
	expectedText := fileText[argList.Pos():argList.End()]
	middleText := fileText[parsed.HeadCall.End():beforeMatcher.End()]
	newText := fmt.Sprintf("expect(%s)%s.toHaveLength(%s)", innerText, middleText, expectedText)
	trimmedExpectCall := utils.TrimNodeTextRange(ctx.SourceFile, parsed.HeadCall)
	return []rule.RuleFix{rule.RuleFixReplaceRange(
		core.NewTextRange(trimmedExpectCall.Pos(), parsed.MatcherCall.End()),
		newText,
	)}
}

var PreferToHaveLengthRule = shared.NewRule_prefer_to_have_length(shared.Config_prefer_to_have_length{
	Name:                "jest/prefer-to-have-length",
	ParseLengthAccessor: parseLengthAccessor,
	BuildFixes:          buildFixes_prefer_to_have_length,
	Prepare: func(ctx rule.RuleContext) shared.Runtime_prefer_to_have_length {
		analysis := jestUtils.GetJestCallAnalysis(ctx)
		return shared.Runtime_prefer_to_have_length{Parse: func(node *ast.Node) []*shared.ExpectCall_prefer_to_have_length {
			parsed := analysis.ParseExpectCall(node)
			if parsed == nil || parsed.MatcherEntry == nil ||
				len(node.Arguments()) != 1 {
				return nil
			}
			headCall := parsed.Head.Local.Node.Parent
			if headCall == nil || headCall.Kind != ast.KindCallExpression || jestUtils.ReceiverBeforeInvocation(node) == nil {
				return nil
			}
			return []*shared.ExpectCall_prefer_to_have_length{{
				HeadCall:     headCall,
				MatcherCall:  node,
				MatcherEntry: *parsed.MatcherEntry,
				Matcher:      parsed.Matcher,
				CanFix:       true,
			}}
		}}
	},
})
