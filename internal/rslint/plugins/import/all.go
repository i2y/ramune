package import_plugin

import (
	"github.com/i2y/ramune/internal/rslint/rule"
)

func GetAllRules() []rule.Rule {
	return []rule.Rule{
		ConsistentTypeSpecifierStyleRule,
		DefaultRule,
		DynamicImportChunknameRule,
		EnforceNodeProtocolUsageRule,
		ExportRule,
		ExportsLastRule,
		ExtensionsRule,
		FirstRule,
		GroupExportsRule,
		MaxDependenciesRule,
		NamedRule,
		NamespaceRule,
		NewlineAfterImportRule,
		NoAbsolutePathRule,
		NoAmdRule,
		NoAnonymousDefaultExportRule,
		NoCommonjsRule,
		NoCycleRule,
		NoDefaultExportRule,
		NoDeprecatedRule,
		NoDuplicatesRule,
		NoDynamicRequireRule,
		NoEmptyNamedBlocksRule,
		NoExtraneousDependenciesRule,
		NoImportModuleExportsRule,
		NoInternalModulesRule,
		NoMutableExportsRule,
		NoNamedAsDefaultRule,
		NoNamedAsDefaultMemberRule,
		NoNamedDefaultRule,
		NoNamedExportRule,
		NoNamespaceRule,
		NoNodejsModulesRule,
		NoRelativePackagesRule,
		NoRelativeParentImportsRule,
		NoRestrictedPathsRule,
		NoSelfImportRule,
		NoUnassignedImportRule,
		NoUnresolvedRule,
		NoUselessPathSegmentsRule,
		NoWebpackLoaderSyntax,
		OrderRule,
		PreferDefaultExportRule,
		UnambiguousRule,
	}
}
