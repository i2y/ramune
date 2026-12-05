package typescript

import (
	"github.com/i2y/ramune/internal/rslint/rule"
	core "github.com/i2y/ramune/internal/rslint/rules/core"
)

// DefaultParamLastRule enforces default parameters to be last
var DefaultParamLastRule = rule.CreateRule(rule.Rule{
	Name:   "default-param-last",
	Schema: rule.EmptyArraySchema,
	Run:    core.DefaultParamLastRule.Run,
})
