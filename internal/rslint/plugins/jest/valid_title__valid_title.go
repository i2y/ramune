package jest

import (
	"regexp"
	"slices"

	jestUtils "github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

// Jest formats `.each` titles with util.format: %p (pretty-format) is valid,
// while %O and %c are not expanded.
var invalidEachSpecifier = regexp.MustCompile(`%[^psdifjo#$%]`)

// ValidTitleRule enforces ESLint jest/valid-title.
var ValidTitleRule = shared.NewRule_valid_title(shared.Config_valid_title{
	Name:                 "jest/valid-title",
	FunctionNameDataKey:  "jestFunctionName",
	InvalidEachSpecifier: invalidEachSpecifier,
	LegacyAliases: map[string]string{
		"fdescribe": "describe",
		"xdescribe": "describe",
		"fit":       "it",
		"xit":       "it",
		"xtest":     "test",
	},
	Prepare: func(ctx rule.RuleContext) shared.Runtime_valid_title {
		analysis := jestUtils.GetJestCallAnalysis(ctx)
		return shared.Runtime_valid_title{
			Parse: func(node *ast.Node) *testFramework.ParsedCall {
				parsed := analysis.ParseFnCall(node)
				if parsed == nil {
					return nil
				}
				return &parsed.ParsedCall
			},
			IsParameterized: func(_ *ast.Node, parsed *testFramework.ParsedCall) bool {
				return slices.Contains(parsed.Members, "each")
			},
		}
	},
})
