package rstest

import (
	_ "embed"

	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

//go:embed no_standalone_expect__no_standalone_expect.schema.json
var schemaJSON_no_standalone_expect []byte

func isStaticExpectCall(parsed *rstestUtils.ParsedRstestExpectCall) bool {
	if rstestUtils.IsStaticRstestExpectCall(parsed) {
		return true
	}

	// The shared helper deliberately treats every two-member static chain as
	// reportable. Rstest's typed `expect.not.<asymmetric>()` form is still a
	// value constructor rather than an assertion, so allow its known built-ins
	// without widening broken chains such as `expect.resolves.toBe()`.
	return parsed != nil &&
		parsed.Entry == rstestUtils.RstestExpectEntryStatic &&
		len(parsed.Modifiers) == 1 &&
		parsed.Modifiers[0] == "not" &&
		rstestUtils.RSTEST_ASYMMETRIC_MATCHERS[parsed.Matcher]
}

var NoStandaloneExpectRule = shared.NewRule_no_standalone_expect(shared.Config_no_standalone_expect{
	Name:   "rstest/no-standalone-expect",
	Schema: rule.NewSchema(schemaJSON_no_standalone_expect),
	Prepare: func(ctx rule.RuleContext) shared.Runtime_no_standalone_expect {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		return shared.Runtime_no_standalone_expect{
			// Rstest evaluates a registration's name, options and any other
			// argument as it collects the file, so only the callback body runs as
			// the test case.
			ArgumentsOutsideTestScope: true,
			IsTestCall: func(node *ast.Node) bool {
				parsed := analysis.ParseFnCall(node)
				return parsed != nil && parsed.Kind == rstestUtils.RstestFnTypeTest
			},
			IsDescribeCall: func(node *ast.Node) bool {
				parsed := analysis.ParseFnCall(node)
				return parsed != nil && parsed.Kind == rstestUtils.RstestFnTypeDescribe
			},
			ClassifyExpectCall: func(node *ast.Node) shared.ExpectCallKind {
				parsed := analysis.ParseExpectCall(node)
				if parsed == nil {
					return shared.NotExpectCall
				}
				if isStaticExpectCall(parsed) {
					return shared.StaticExpectCall
				}
				return shared.AssertingExpectCall
			},
		}
	},
})
