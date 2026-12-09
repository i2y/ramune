package sourcemap_test

import (
	"testing"

	"github.com/i2y/ramune/internal/sourcemap"

	"github.com/i2y/ramune/internal/tsgo/core"
	"github.com/i2y/ramune/tsgotranspile"
)

func tsgoMap(t *testing.T) string {
	t.Helper()
	src := "export function helper() {\n  console.log(new Error(\"here\").stack);\n}\n"
	r, err := tsgotranspile.Transpile(src, tsgotranspile.Options{
		FileName:  "lib.js",
		Target:    core.ScriptTargetESNext,
		Module:    core.ModuleKindCommonJS,
		SourceMap: true,
	})
	if err != nil {
		t.Fatalf("Transpile: %v", err)
	}
	if r.SourceMap == "" {
		t.Fatal("tsgo returned no source map")
	}
	return r.SourceMap
}

func TestFindEntryTsgoMap(t *testing.T) {
	m, err := sourcemap.Parse(tsgoMap(t))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	for _, tc := range []struct {
		line, column         int
		wantLine, wantColumn int
	}{
		// tsgo's CommonJS prelude has no mappings. The function declaration
		// is generated line 3, and the body's first token is generated line 4,
		// column 4, from original line 1, column 2.
		{4, 4, 1, 2},
		{4, 5, 1, 2},
		{4, 10, 1, 2},
		{5, 0, 2, 0},
	} {
		entry, ok := m.FindEntry(tc.line, tc.column)
		if !ok {
			t.Fatalf("FindEntry(%d, %d) found no entry", tc.line, tc.column)
		}
		if entry.OriginalLine != tc.wantLine || entry.OriginalColumn != tc.wantColumn {
			t.Errorf("FindEntry(%d, %d) = %d:%d, want %d:%d", tc.line, tc.column, entry.OriginalLine, entry.OriginalColumn, tc.wantLine, tc.wantColumn)
		}
	}
	if _, ok := m.FindEntry(2, 0); ok {
		t.Error("FindEntry(2, 0) found an entry before the first mapping")
	}
}
