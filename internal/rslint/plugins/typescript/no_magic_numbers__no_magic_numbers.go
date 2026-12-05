package typescript

import (
	_ "embed"

	"github.com/i2y/ramune/internal/rslint/rule"
	core "github.com/i2y/ramune/internal/rslint/rules/core"
)

//go:embed no_magic_numbers__no_magic_numbers.schema.json
var schemaJSON_no_magic_numbers []byte

// NoMagicNumbersRule is the typescript-eslint wrapper around the core
// no-magic-numbers implementation (internal/rules/no_magic_numbers). The core
// rule's schema already covers the extension's options (ignoreEnums,
// ignoreNumericLiteralTypes, ignoreReadonlyClassProperties, ignoreTypeIndexes),
// so the two share one implementation, selected here through core.RunTSESLint
// because the extension settles those TypeScript-specific positions on its own
// before the core checks ever run.
var NoMagicNumbersRule = rule.CreateRule(rule.Rule{
	Name:   "no-magic-numbers",
	Schema: rule.NewSchema(schemaJSON_no_magic_numbers),
	Run:    core.RunTSESLint_no_magic_numbers,
})
