package react_hooks

import (
	"github.com/i2y/ramune/internal/rslint/rule"
)

func GetAllRules() []rule.Rule {
	return []rule.Rule{
		RulesOfHooksRule,
		ExhaustiveDepsRule,
	}
}
