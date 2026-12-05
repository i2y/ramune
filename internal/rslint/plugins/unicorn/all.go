package unicorn_plugin

import (
	"github.com/i2y/ramune/internal/rslint/rule"
)

func GetAllRules() []rule.Rule {
	return []rule.Rule{
		FilenameCaseRule,
		NewForBuiltinsRule,
		NoInstanceofBuiltinsRule,
		NoStaticOnlyClassRule,
		NoThenableRule,
		NoUselessSwitchCaseRule,
		PreferArrayFlatMapRule,
		PreferNumberPropertiesRule,
		RequireArrayJoinSeparatorRule,
		RequireNumberToFixedDigitsArgumentRule,
	}
}
