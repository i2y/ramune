package tsgotranspile

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/i2y/ramune/internal/tsgo/core"
)

func TestTranspileSourceMapOption(t *testing.T) {
	src := "export function helper(name: string): string {\n  return name!;\n}\n"
	opts := Options{
		FileName:  "helper.ts",
		Target:    core.ScriptTargetESNext,
		Module:    core.ModuleKindCommonJS,
		SourceMap: true,
	}
	mapped, err := Transpile(src, opts)
	if err != nil {
		t.Fatalf("Transpile: %v", err)
	}
	if mapped.SourceMap == "" {
		t.Fatal("Transpile with SourceMap returned no source map")
	}
	if strings.Contains(mapped.JS, "sourceMappingURL") {
		t.Fatalf("the output keeps its sourceMappingURL comment:\n%s", mapped.JS)
	}
	var raw struct {
		Version  int      `json:"version"`
		Sources  []string `json:"sources"`
		Mappings string   `json:"mappings"`
	}
	if err := json.Unmarshal([]byte(mapped.SourceMap), &raw); err != nil {
		t.Fatalf("the source map is not JSON: %v", err)
	}
	if raw.Version != 3 || len(raw.Sources) == 0 || raw.Mappings == "" {
		t.Fatalf("unexpected source map: version %d, sources %v, mappings %q", raw.Version, raw.Sources, raw.Mappings)
	}

	opts.SourceMap = false
	plain, err := Transpile(src, opts)
	if err != nil {
		t.Fatalf("Transpile without SourceMap: %v", err)
	}
	if plain.SourceMap != "" {
		t.Fatal("Transpile without SourceMap returned a source map")
	}
	if plain.JS != mapped.JS {
		t.Fatalf("the source map option changed the JavaScript\nwithout:\n%s\nwith:\n%s", plain.JS, mapped.JS)
	}
}
