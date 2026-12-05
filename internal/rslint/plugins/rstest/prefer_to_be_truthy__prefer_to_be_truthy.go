package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
)

var PreferToBeTruthyRule rule.Rule = rstestUtils.MakePreferBooleanMatcherRule(rstestUtils.PreferBooleanMatcherConfig{
	RuleName:           "rstest/prefer-to-be-truthy",
	MessageId:          "preferToBeTruthy",
	Description:        "Prefer using `toBeTruthy` to test value is `true`",
	ExpectedLiteral:    ast.KindTrueKeyword,
	ReplacementMatcher: "toBeTruthy",
})
