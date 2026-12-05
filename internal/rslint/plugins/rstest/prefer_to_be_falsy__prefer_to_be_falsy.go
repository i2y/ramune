package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
)

var PreferToBeFalsyRule rule.Rule = rstestUtils.MakePreferBooleanMatcherRule(rstestUtils.PreferBooleanMatcherConfig{
	RuleName:           "rstest/prefer-to-be-falsy",
	MessageId:          "preferToBeFalsy",
	Description:        "Prefer using toBeFalsy()",
	ExpectedLiteral:    ast.KindFalseKeyword,
	ReplacementMatcher: "toBeFalsy",
})
