package importcall

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

// buildFixture writes files under a new directory and returns the options
// that bundle entry from there as the runtime's bundles do.
func buildFixture(t *testing.T, entry string, files map[string]string) esbuild.BuildOptions {
	t.Helper()
	dir := t.TempDir()
	for name, source := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return esbuild.BuildOptions{
		EntryPoints: []string{filepath.Join(dir, entry)},
		Bundle:      true,
		Format:      esbuild.FormatCommonJS,
		Platform:    esbuild.PlatformNode,
		LogLevel:    esbuild.LogLevelSilent,
		MainFields:  NodeMainFields(),
		Conditions:  NodeConditions(),
	}
}

// A program whose packages all resolve is built once, without the plugin.
func TestBuildWithoutUnresolvedPackages(t *testing.T) {
	options := buildFixture(t, "entry.js", map[string]string{
		"node_modules/dep/package.json": `{"name":"dep","main":"index.js"}`,
		"node_modules/dep/index.js":     `module.exports = "dep";`,
		"entry.js":                      `module.exports = require("dep");`,
	})
	result := Build(&options)
	if len(result.Errors) != 0 {
		t.Fatalf("errors: %v", result.Errors)
	}
	if len(options.Plugins) != 0 {
		t.Fatalf("Build added %d plugins", len(options.Plugins))
	}
}

// A require() that esbuild cannot resolve from the module that calls it is
// left to the runtime; the same path is bundled where it resolves; and an
// import of a missing package still fails the build.
func TestBuildLeavesUnresolvedRequires(t *testing.T) {
	files := map[string]string{
		"node_modules/importonly/package.json":              `{"name":"importonly","exports":{"import":"./index.mjs"}}`,
		"node_modules/importonly/index.mjs":                 `export default "import";`,
		"node_modules/dep/package.json":                     `{"name":"dep","main":"index.js"}`,
		"node_modules/dep/node_modules/nested/package.json": `{"name":"nested","main":"index.js"}`,
		"node_modules/dep/node_modules/nested/index.js":     `module.exports = "nested from dep";`,
		"node_modules/dep/index.js":                         `exports.nested = require("nested");`,
		"entry.js": `exports.dep = require("dep");
exports.importOnly = function () { return require("importonly"); };
exports.missing = function () { return require("not-installed"); };
exports.nested = function () { return require("nested"); };
`,
		"import.mjs": `import x from "not-installed"; export default x;`,
	}
	options := buildFixture(t, "entry.js", files)
	result := Build(&options)
	if len(result.Errors) != 0 {
		t.Fatalf("errors: %v", result.Errors)
	}
	if len(options.Plugins) != 1 {
		t.Fatalf("Build left %d plugins, want 1", len(options.Plugins))
	}
	out := string(result.OutputFiles[0].Contents)
	for _, want := range []string{`require("importonly")`, `require("not-installed")`, `require("nested")`, `"nested from dep"`} {
		if !strings.Contains(out, want) {
			t.Errorf("bundle lacks %s:\n%s", want, out)
		}
	}

	options = buildFixture(t, "import.mjs", files)
	if result := Build(&options); len(result.Errors) == 0 {
		t.Fatal("an import of a missing package built")
	}
}

func TestUnresolvedPackages(t *testing.T) {
	messages := []esbuild.Message{
		{Text: `Could not resolve "pkg"`},
		{Text: `Could not resolve "@scope/pkg/sub"`},
		{Text: `Could not resolve "a\"b"`},
		{Text: `Could not resolve "./relative"`},
		{Text: `Could not resolve "/absolute"`},
		{Text: `Could not resolve "#internal"`},
		{Text: `Could not resolve "alias" (originally "other")`},
		{Text: `Top-level await is currently not supported with the "cjs" output format`},
	}
	got := unresolvedPackages(messages)
	want := []string{"pkg", "@scope/pkg/sub", `a"b`}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for _, path := range want {
		if !got[path] {
			t.Errorf("got %v, want %v", got, want)
		}
	}
}
