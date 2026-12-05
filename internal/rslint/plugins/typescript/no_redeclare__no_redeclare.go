package typescript

import (
	_ "embed"

	"github.com/i2y/ramune/internal/rslint/rule"
	coreNoRedeclare "github.com/i2y/ramune/internal/rslint/rules/core"
)

//go:embed no_redeclare__no_redeclare.schema.json
var schemaJSON_no_redeclare []byte

var NoRedeclareRule = rule.CreateRule(rule.Rule{
	Name:   "no-redeclare",
	Schema: rule.NewSchema(schemaJSON_no_redeclare),
	Run:    coreNoRedeclare.RunTSESLint_no_redeclare,
})
