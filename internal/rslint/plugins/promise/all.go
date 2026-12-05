package promise_plugin

import (
	"github.com/i2y/ramune/internal/rslint/rule"
)

func GetAllRules() []rule.Rule {
	return []rule.Rule{
		AlwaysReturnRule,
		AvoidNewRule,
		CatchOrReturnRule,
		NoCallbackInPromiseRule,
		NoMultipleResolvedRule,
		NoNestingRule,
		NoNewStaticsRule,
		NoPromiseInCallbackRule,
		NoReturnInFinallyRule,
		NoReturnWrapRule,
		ParamNamesRule,
		PreferAwaitToThenRule,
		PreferCatchRule,
		ValidParamsRule,
	}
}
