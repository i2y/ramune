package typescript

import (
	_ "embed"

	"github.com/i2y/ramune/internal/rslint/rule"
	core "github.com/i2y/ramune/internal/rslint/rules/core"
)

//go:embed no_shadow__no_shadow.schema.json
var schemaJSON_no_shadow []byte

// NoShadowRule is the typescript-eslint wrapper around the core no-shadow
// implementation. The rule shares the scope/shadow-detection pipeline with
// the ESLint core rule (`internal/rules/no_shadow`) while selecting
// typescript-eslint's defaults and its default TypeScript type globals.
var NoShadowRule = rule.CreateRule(rule.Rule{
	Name:   "no-shadow",
	Schema: rule.NewSchema(schemaJSON_no_shadow),
	Run:    core.RunTSESLint_no_shadow,
})
