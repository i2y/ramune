package jest

import (
	"github.com/i2y/ramune/internal/rslint/rule"
)

func GetAllRules() []rule.Rule {
	return []rule.Rule{
		ExpectExpectRule,
		MaxExpectsRule,
		MaxNestedDescribeRule,
		NoAliasMethodsRule,
		NoCommentedOutTestsRule,
		NoConditionalExpectRule,
		NoConfusingSetTimeoutRule,
		NoDeprecatedFunctionsRule,
		NoDisabledTestsRule,
		NoDoneCallbackRule,
		NoDuplicateHooksRule,
		NoExportRule,
		NoFocusedTestsRule,
		NoHooksRule,
		NoIdenticalTitleRule,
		NoJasmineGlobalsRule,
		NoMocksImportRule,
		NoRestrictedJestMethodsRule,
		NoRestrictedMatchersRule,
		NoStandaloneExpectRule,
		NoTestPrefixesRule,
		NoUnneededAsyncExpectFunctionRule,
		PreferCalledWithRule,
		PreferComparisonMatcherRule,
		PreferEachRule,
		PreferEqualityMatcherRule,
		PreferExpectResolvesRule,
		PreferHooksInOrderRule,
		PreferHooksOnTopRule,
		PreferSpyOnRule,
		PreferJestMockedRule,
		PreferStrictEqualRule,
		PreferToBeRule,
		PreferToContainRule,
		PreferToHaveBeenCalledTimesRule,
		PreferToHaveBeenCalledRule,
		PreferToHaveLengthRule,
		PreferTodoRule,
		ValidDescribeCallbackRule,
		ValidExpectRule,
		ValidTitleRule,
	}
}
