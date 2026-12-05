package rstest

import (
	"regexp"

	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

// The accepted specifiers are Rstest's, not Jest's. formatRegExp is
// /%[sdjifoOc%]/ (packages/core/src/runtime/util.ts:159 at rstest c4b67c72) and
// %# / %$ are substituted ahead of it by formatName, so `%p` — valid to Jest —
// is left verbatim by Rstest, while `%O` and `%c` — reported by Jest — are
// expanded by formatTemplate.
// cspell:ignore sdjifo
var invalidEachSpecifier = regexp.MustCompile(`%[^sdjifoOc#$%]`)

// ValidTitleRule enforces rstest/valid-title.
var ValidTitleRule = shared.NewRule_valid_title(shared.Config_valid_title{
	Name:                 "rstest/valid-title",
	FunctionNameDataKey:  "rstestFunctionName",
	InvalidEachSpecifier: invalidEachSpecifier,
	Prepare: func(ctx rule.RuleContext) shared.Runtime_valid_title {
		// import.meta.rstest.test(...) and @rstest/playwright are official
		// registration shapes, so title validation applies to them too.
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		return shared.Runtime_valid_title{
			Parse: func(node *ast.Node) *testFramework.ParsedCall {
				parsed := analysis.ParseFnCall(node)
				if parsed == nil {
					return nil
				}
				return &parsed.ParsedCall
			},
			// `.for` formats its title like `.each` (runtime.ts:466-576), and the
			// parser's conclusion survives alias resolution where the call
			// site's member names do not.
			IsParameterized: func(node *ast.Node, _ *testFramework.ParsedCall) bool {
				parsed := analysis.ParseFnCall(node)
				return parsed != nil && parsed.IsParameterized()
			},
		}
	},
})
