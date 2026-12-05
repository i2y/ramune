package rstest

import (
	"github.com/i2y/ramune/internal/rslint/rule"
	sharedNoMocksImport "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

// NewRule creates a no-mocks-import rule for a test framework.
func NewRule(name string, mockFunction string) rule.Rule {
	return sharedNoMocksImport.NewRule_no_mocks_import(name, mockFunction)
}

var NoMocksImportRule = NewRule("rstest/no-mocks-import", "rs.mock")
