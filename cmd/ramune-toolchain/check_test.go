package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The checker loads TypeScript's standard library from the binary, so
// correct code that uses built-ins checks clean, imports that name a .ts
// file resolve as Ramune's loader resolves them, and a real type error is
// the only error reported.
func TestTypeCheckLoadsStandardLibrary(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("lib.ts", "export function add(a: number, b: number): number { return a + b; }\n")
	good := write("good.ts", `import { add } from "./lib.ts";
import { add as add2 } from "./lib";
const names: string[] = ["a", "b"];
const { promise, resolve } = Promise.withResolvers<number>();
resolve(add(1, add2(2, 3)));
console.log(names.map((n) => n.toUpperCase()), await promise, [3, 1].toSorted(), new Map([[1, 2]]).size);
`)
	if err := runTypeCheck(good); err != nil {
		t.Fatalf("correct code reported errors:\n%v", err)
	}
	bad := write("bad.ts", "const n: number = \"x\";\nconsole.log(n);\n")
	err := runTypeCheck(bad)
	if err == nil || strings.Count(err.Error(), "error TS") != 1 || !strings.Contains(err.Error(), "error TS2322") {
		t.Fatalf("want exactly one TS2322, got: %v", err)
	}
}
