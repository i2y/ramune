package rules

import (
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	internalUtils "github.com/i2y/ramune/internal/rslint/utils"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
)

type ParsedCall_no_identical_title struct {
	Call          *testFramework.ParsedCall
	Parameterized bool
}

type Runtime_no_identical_title struct {
	Parse func(*ast.Node) *ParsedCall_no_identical_title
	Skip  bool
}

type Config_no_identical_title struct {
	Name    string
	Prepare func(rule.RuleContext) Runtime_no_identical_title
}

func buildMultipleTestTitleMessage() rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "multipleTestTitle",
		Description: "Test title is used multiple times in the same describe block",
	}
}

func buildMultipleDescribeTitleMessage() rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "multipleDescribeTitle",
		Description: "Describe block title is used multiple times in the same describe block",
	}
}

type titleLayer struct {
	describeTitles map[string]struct{}
	testTitles     map[string]struct{}
}

func newTitleLayer() *titleLayer {
	return &titleLayer{
		describeTitles: make(map[string]struct{}),
		testTitles:     make(map[string]struct{}),
	}
}

// NewRule creates a no-identical-title rule for a test framework.
func NewRule_no_identical_title(config Config_no_identical_title) rule.Rule {
	return rule.Rule{
		Name:   config.Name,
		Schema: rule.EmptyArraySchema,
		Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
			runtime := config.Prepare(ctx)
			if runtime.Skip {
				return rule.RuleListeners{}
			}
			contexts := []*titleLayer{newTitleLayer()}
			var describeCalls []*ast.Node

			return rule.RuleListeners{
				ast.KindCallExpression: func(node *ast.Node) {
					parsed := runtime.Parse(node)
					if parsed == nil || parsed.Call == nil {
						return
					}

					current := contexts[len(contexts)-1]
					if parsed.Call.Kind == testFramework.FnKindDescribe {
						contexts = append(contexts, newTitleLayer())
						describeCalls = append(describeCalls, node)
					}

					if parsed.Parameterized {
						return
					}

					call := node.AsCallExpression()
					if call == nil || call.Arguments == nil || len(call.Arguments.Nodes) == 0 {
						return
					}
					arg0 := call.Arguments.Nodes[0]
					title, ok := internalUtils.GetStaticStringLiteralValue(arg0)
					if !ok {
						return
					}

					if parsed.Call.Kind == testFramework.FnKindTest {
						if _, exists := current.testTitles[title]; exists {
							ctx.ReportNode(arg0, buildMultipleTestTitleMessage())
						}
						current.testTitles[title] = struct{}{}
						return
					}

					if parsed.Call.Kind != testFramework.FnKindDescribe {
						return
					}
					if _, exists := current.describeTitles[title]; exists {
						ctx.ReportNode(arg0, buildMultipleDescribeTitleMessage())
					}
					current.describeTitles[title] = struct{}{}
				},
				rule.ListenerOnExit(ast.KindCallExpression): func(node *ast.Node) {
					last := len(describeCalls) - 1
					if last < 0 || describeCalls[last] != node {
						return
					}
					describeCalls = describeCalls[:last]
					contexts = contexts[:len(contexts)-1]
				},
			}
		},
	}
}
