package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	rslintconfig "github.com/i2y/ramune/internal/rslint/config"
)

var (
	// ramuneBin is the ramune binary that evaluates rslint configs in the
	// tests.
	ramuneBin string
	// noRuntime is why ramuneBin cannot run JavaScript, if it cannot.
	noRuntime string
)

// TestMain builds the ramune binary with this test binary's build tags, so
// that `go test -tags qjswasm` evaluates configs on that backend.
func TestMain(m *testing.M) {
	os.Exit(testMain(m))
}

func testMain(m *testing.M) int {
	dir, err := os.MkdirTemp("", "ramune-toolchain-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)
	ramuneBin = filepath.Join(dir, "ramune")
	if runtime.GOOS == "windows" {
		ramuneBin += ".exe"
	}
	args := []string{"build", "-o", ramuneBin}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "-tags" {
				args = append(args, "-tags", setting.Value)
			}
		}
	}
	build := exec.Command("go", append(args, "github.com/i2y/ramune/cmd/ramune")...)
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build ramune:", err)
		return 1
	}
	if out, err := exec.Command(ramuneBin, "eval", "1").CombinedOutput(); err != nil {
		// ramune.LibraryNotFoundError: JavaScriptCore is not installed.
		if !strings.Contains(string(out), "shared library not found") {
			fmt.Fprintf(os.Stderr, "ramune eval: %v\n%s", err, out)
			return 1
		}
		noRuntime = string(out)
	}
	os.Setenv("RAMUNE_EXECUTABLE", ramuneBin)
	return m.Run()
}

// setupLintDir makes a temporary directory the working directory and writes
// files into it. It skips the test when ramune cannot find JavaScriptCore to
// evaluate rslint configs with.
func setupLintDir(t *testing.T, files map[string]string) string {
	t.Helper()
	if noRuntime != "" {
		t.Skipf("no JavaScript runtime: %s", noRuntime)
	}

	dir := t.TempDir()
	t.Chdir(dir)
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func lint(t *testing.T, fix bool, inputs ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := runLint(context.Background(), inputs, fix, &out)
	return code, out.String()
}

// TestLintFixAppliesEveryFix covers two properties of `lint --fix`: every fix
// in a file is written (each diagnostic used to be written over the original
// text, so only the last survived), and fixing repeats until nothing changes
// (no-var's let only becomes prefer-const's const in a later round).
func TestLintFixAppliesEveryFix(t *testing.T) {
	dir := setupLintDir(t, map[string]string{
		"rslint.config.ts": `import { defineConfig } from '@rslint/core';

export default defineConfig([{ rules: { 'no-var': 'error', 'prefer-const': 'error' } }]);
`,
		"a.ts": "export function total(): number {\n  var first = 1;\n  var second = 2;\n  return first + second;\n}\n",
	})

	code, out := lint(t, true, "a.ts")

	got, err := os.ReadFile(filepath.Join(dir, "a.ts"))
	if err != nil {
		t.Fatal(err)
	}
	want := "export function total(): number {\n  const first = 1;\n  const second = 2;\n  return first + second;\n}\n"
	if string(got) != want {
		t.Errorf("a.ts after lint --fix:\n%s\nwant:\n%s", got, want)
	}
	if code != 0 {
		t.Errorf("exit code %d, want 0; output:\n%s", code, out)
	}
}

// TestLintConfigModule loads a config the way Node would run it: it imports
// a local module and Node builtins, uses import.meta.dirname and awaits at
// the top level.
func TestLintConfigModule(t *testing.T) {
	setupLintDir(t, map[string]string{
		"rslint.config.ts": `import { existsSync } from 'node:fs';
import path from 'node:path';
import { defineConfig, js } from '@rslint/core';
import { consoleSeverity } from './lint/severity.ts';

const severity = await Promise.resolve(
  existsSync(path.join(import.meta.dirname, 'lint', 'strict')) ? consoleSeverity : 'off',
);

export default defineConfig([
  js.configs.recommended,
  { rules: { 'no-console': severity } },
  { ignores: ['ignored/**'] },
]);
`,
		"lint/severity.ts": "export const consoleSeverity: 'error' | 'warn' = 'warn';\n",
		"lint/strict":      "",
		"src/a.ts":         "console.log('hi');\ndebugger;\n",
		"ignored/b.ts":     "debugger;\n",
	})

	code, out := lint(t, false)

	if code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
	for _, want := range []string{"[no-console] warning", "[no-debugger] error"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "ignored") {
		t.Errorf("an ignored file was linted:\n%s", out)
	}
}

// TestLintWarningsPass checks that, as in rslint, only errors fail the run.
// A config that leaves a timer running must not keep lint waiting for it.
func TestLintConfigLeavesTimer(t *testing.T) {
	setupLintDir(t, map[string]string{
		"rslint.config.mjs": `import { defineConfig } from '@rslint/core';
setInterval(() => {}, 60_000);
export default defineConfig([{ rules: { 'no-debugger': 'error' } }]);
`,
		"a.js": "debugger;\n",
	})
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	var out bytes.Buffer
	if code := runLint(ctx, nil, false, &out); code != 1 || !strings.Contains(out.String(), "[no-debugger] error") {
		t.Fatalf("exit %d, output:\n%s", code, out.String())
	}
}

func TestLintWarningsPass(t *testing.T) {
	setupLintDir(t, map[string]string{
		"rslint.config.mjs": "export default [{ rules: { 'no-debugger': 'warn' } }];\n",
		"a.js":              "debugger;\n",
	})

	code, out := lint(t, false)

	if code != 0 || !strings.Contains(out, "[no-debugger] warning") {
		t.Errorf("exit code %d, want 0 with a no-debugger warning; output:\n%s", code, out)
	}
}

// TestLintDefaultConfig checks that without a config the recommended
// JavaScript and TypeScript presets apply.
func TestLintDefaultConfig(t *testing.T) {
	setupLintDir(t, map[string]string{
		"a.ts": "let value: any = 1;\ndebugger;\nexport { value };\n",
	})

	code, out := lint(t, false)

	if code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
	for _, want := range []string{"[no-debugger] error", "[@typescript-eslint/no-explicit-any] error"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestLintRejectsJSONConfig(t *testing.T) {
	setupLintDir(t, map[string]string{
		"rslint.json": `[{"rules": {"no-debugger": "off"}}]`,
		"a.ts":        "debugger;\n",
	})

	code, out := lint(t, false)

	if code != 1 || !strings.Contains(out, "ramune lint --init") {
		t.Errorf("exit code %d, want 1 with a hint to run ramune lint --init; output:\n%s", code, out)
	}
}

func TestLintRejectsESLintPlugins(t *testing.T) {
	setupLintDir(t, map[string]string{
		"rslint.config.js": `export default [{
  plugins: { local: { rules: { 'no-foo': { create: () => ({}) } } } },
  rules: { 'local/no-foo': 'error' },
}];
`,
		"a.js": "export const a = 1;\n",
	})

	code, out := lint(t, false)

	if code != 1 || !strings.Contains(out, "ESLint plugins (local) are not supported") {
		t.Errorf("exit code %d, want 1 refusing the plugin; output:\n%s", code, out)
	}
}

func TestLintConfigFailure(t *testing.T) {
	setupLintDir(t, map[string]string{
		"rslint.config.ts": "throw new Error('config exploded');\n",
		"a.ts":             "export const a = 1;\n",
	})

	code, out := lint(t, false)

	if code != 1 || !strings.Contains(out, "config exploded") {
		t.Errorf("exit code %d, want 1 reporting the config's error; output:\n%s", code, out)
	}
}

// TestLintInitMigratesJSON checks that the rslint.config.ts that
// `ramune lint --init` makes of an rslint.json loads.
func TestLintInitMigratesJSON(t *testing.T) {
	dir := setupLintDir(t, map[string]string{
		"tsconfig.json": "{}\n",
		"rslint.json":   `[{"rules": {"no-debugger": "off", "no-var": "error"}}]`,
		"a.ts":          "debugger;\nconst a = 1;\nexport { a };\n",
	})

	if err := rslintconfig.InitDefaultConfig(dir); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(dir, "rslint.config.ts")); err != nil {
		t.Fatal(err)
	}
	code, out := lint(t, false)
	if code != 0 {
		t.Errorf("exit code %d after migrating a config that turns no-debugger off, want 0; output:\n%s", code, out)
	}
}
