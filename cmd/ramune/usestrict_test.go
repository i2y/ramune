package main

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// The REPL and ramune eval run their input as sloppy code, as Node's REPL
// and node --eval do. TypeScript 7's emit adds a "use strict" directive to
// every script, so the REPL printed 'use strict' as the value of
// `let z = 3`, and a function called without a receiver had this
// undefined.
func TestREPLAndEvalRunSloppyCode(t *testing.T) {
	bin := buildTestCLI(t)
	// The REPL keeps its history in $HOME.
	env := append(os.Environ(), "HOME="+t.TempDir(), "NO_COLOR=1")

	repl := exec.Command(bin, "repl")
	repl.Env = env
	repl.Stdin = strings.NewReader("let z = 3\nz + 1\nfunction f() { return this === undefined; }\nf()\n'use strict'; (function () { return this === undefined; })()\n")
	out, err := repl.CombinedOutput()
	if err != nil {
		t.Fatalf("ramune repl: %v\n%s", err, out)
	}
	var values []string
	for _, line := range strings.Split(string(out), "\n") {
		// The basic mode, without readline, prompts with "> ".
		switch line = strings.TrimLeft(strings.TrimSpace(line), "> "); line {
		case "4", "false", "true", "'use strict'", "use strict":
			values = append(values, line)
		}
	}
	if want := []string{"4", "false", "true"}; !slices.Equal(values, want) {
		t.Errorf("the REPL printed the values %q, want %q:\n%s", values, want, out)
	}

	eval := exec.Command(bin, "eval", "function g(this: unknown): boolean { return this === undefined; } g()")
	eval.Env = env
	out, err = eval.CombinedOutput()
	if got := strings.TrimSpace(string(out)); err != nil || got != "false" {
		t.Errorf("ramune eval printed %q (%v), want false", got, err)
	}
}

// transformTypeScript, which compiles the files of ramune test and ramune
// bench, keeps the "use strict" directive TypeScript 7 adds to an ES
// module, also one without import or export, and blanks the one it adds
// to a CommonJS file, which Node runs as sloppy code.
func TestTransformTypeScriptStrictness(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "pkg/package.json", `{"type": "module"}`)
	const src = "let n = 1;\n"
	for _, tc := range []struct {
		name   string
		strict bool
	}{
		{"plain.ts", false},
		{"plain.cts", false},
		{"plain.mts", true},
		{"module.mjs", true},
		{"pkg/mod.ts", true},
		{"pkg/plain.cts", false},
	} {
		file := writeFile(t, dir, tc.name, src)
		code, err := transformTypeScript(file, []byte(src))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if strict := strings.Contains(string(code), `"use strict"`); strict != tc.strict {
			t.Errorf("%s: strict = %v, want %v:\n%s", tc.name, strict, tc.strict, code)
		}
	}
}
