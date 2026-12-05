package node_plugin

import (
	"github.com/i2y/ramune/internal/rslint/rule"
)

func GetAllRules() []rule.Rule {
	return []rule.Rule{
		CallbackReturnRule,
		ExportsStyleRule,
		FileExtensionInImportRule,
		GlobalRequireRule,
		HandleCallbackErrRule,
		HashbangRule,
		NoCallbackLiteralRule,
		NoDeprecatedAPIRule,
		NoExportsAssignRule,
		NoExtraneousImportRule,
		NoExtraneousRequireRule,
		NoMissingImportRule,
		NoMissingRequireRule,
		NoMixedRequiresRule,
		NoNewRequireRule,
		NoPathConcatRule,
		NoProcessEnvRule,
		NoProcessExitRule,
		NoRestrictedImportRule,
		NoRestrictedRequireRule,
		NoSyncRule,
		NoTopLevelAwaitRule,
		ESBuiltinsRule,
		NodeBuiltinsRule,
		NoUnpublishedBinRule,
		NoUnpublishedImportRule,
		NoUnpublishedRequireRule,
		ESSyntaxRule,
		PreferGlobalBufferRule,
		PreferGlobalConsoleRule,
		ProcessRule,
		TextDecoderRule,
		TextEncoderRule,
		PreferGlobalURLRule,
		URLSearchParamsRule,
		PreferNodeProtocolRule,
		PreferPromisesDNSRule,
		PreferPromisesFSRule,
	}
}
