package import_plugin

import (
	"github.com/i2y/ramune/internal/rslint/rule"
)

func GetAllRules() []rule.Rule {
	return []rule.Rule{
		DefaultRule,
		FirstRule,
		NamespaceRule,
		NewlineAfterImportRule,
		NoCycleRule,
		NoDefaultExportRule,
		NoDuplicatesRule,
		NoMutableExportsRule,
		NoSelfImportRule,
		NoWebpackLoaderSyntax,
	}
}
