package jest

import (
	_ "embed"

	"github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

//go:embed no_standalone_expect__no_standalone_expect.schema.json
var schemaJSON_no_standalone_expect []byte

var NoStandaloneExpectRule = shared.NewRule_no_standalone_expect(shared.Config_no_standalone_expect{
	Name:   "jest/no-standalone-expect",
	Schema: rule.NewSchema(schemaJSON_no_standalone_expect),
	Prepare: func(ctx rule.RuleContext) shared.Runtime_no_standalone_expect {
		analysis := utils.GetJestCallAnalysis(ctx)
		return shared.Runtime_no_standalone_expect{
			IsTestCall: func(node *ast.Node) bool {
				return analysis.ParseTestCall(node) != nil
			},
			IsDescribeCall: func(node *ast.Node) bool {
				parsed := analysis.ParseFnCall(node)
				return parsed != nil && parsed.Kind == utils.JestFnTypeDescribe
			},
			ClassifyExpectCall: func(node *ast.Node) shared.ExpectCallKind {
				parsed := analysis.ParseExpectCall(node)
				if parsed == nil {
					return shared.NotExpectCall
				}
				if utils.IsStaticExpectMatcher(parsed.Matcher, parsed.Head.Local.Node) {
					return shared.StaticExpectCall
				}
				return shared.AssertingExpectCall
			},
		}
	},
})
