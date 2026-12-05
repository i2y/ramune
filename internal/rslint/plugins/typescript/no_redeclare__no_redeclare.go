package typescript

import (
	"github.com/i2y/ramune/internal/rslint/rule"
	coreNoRedeclare "github.com/i2y/ramune/internal/rslint/rules"
)

var NoRedeclareRule = rule.CreateRule(rule.Rule{
	Name: "no-redeclare",
	Run:  coreNoRedeclare.RunTSESLint_no_redeclare,
})
