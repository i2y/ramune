package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, name, source string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return path
}

func runTestSource(t *testing.T, name, source string) ([]testResult, error) {
	t.Helper()
	return runTestFile(writeTestFile(t, name, source), nil)
}

func findTestResult(t *testing.T, results []testResult, name string) testResult {
	t.Helper()
	for _, result := range results {
		if result.Name == name {
			return result
		}
	}
	t.Fatalf("result %q not found in %#v", name, results)
	return testResult{}
}

func TestRunTestFileTypeScriptBunTestImport(t *testing.T) {
	results, err := runTestSource(t, "math.test.ts", `
import { test, expect, describe } from "bun:test";

describe("math", () => {
	test("adds", () => {
		expect(1 + 2).toBe(3);
	});
	test.skip("skips", () => {
		throw new Error("must not run");
	});
	test.todo("later");
	test("async", async () => {
		expect(2 * 3).toBe(6);
		await Promise.resolve();
	});
});
`)
	if err != nil {
		t.Fatalf("runTestFile returned file error: %v", err)
	}
	if len(results) != 4 {
		t.Fatalf("got %d results, want 4: %#v", len(results), results)
	}
	if result := findTestResult(t, results, "math > adds"); !result.Pass || result.Skipped || result.Todo {
		t.Errorf("adds result = %#v, want passing non-skipped non-todo", result)
	}
	if result := findTestResult(t, results, "math > skips"); !result.Pass || !result.Skipped {
		t.Errorf("skips result = %#v, want passing skipped", result)
	}
	if result := findTestResult(t, results, "math > later"); !result.Pass || !result.Todo {
		t.Errorf("later result = %#v, want passing todo", result)
	}
	if result := findTestResult(t, results, "math > async"); !result.Pass || result.Skipped || result.Todo {
		t.Errorf("async result = %#v, want passing non-skipped non-todo", result)
	}
}

func TestRunTestFileJavaScriptBunTestImport(t *testing.T) {
	results, err := runTestSource(t, "math.test.js", `
import { test, expect } from "bun:test";

test("esm import", () => {
	expect(1 + 2).toBe(3);
});
`)
	if err != nil {
		t.Fatalf("runTestFile returned file error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1: %#v", len(results), results)
	}
	if !results[0].Pass {
		t.Errorf("test did not pass: %#v", results[0])
	}
}

func TestRunTestFileJavaScriptBunTestRequire(t *testing.T) {
	results, err := runTestSource(t, "math.test.js", `
const { test, expect } = require("bun:test");

test("cjs require", () => {
	expect(1 + 2).toBe(3);
});
`)
	if err != nil {
		t.Fatalf("runTestFile returned file error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1: %#v", len(results), results)
	}
	if !results[0].Pass {
		t.Errorf("test did not pass: %#v", results[0])
	}
}

func TestRunTestFilePlainJavaScriptGlobals(t *testing.T) {
	results, err := runTestSource(t, "plain.test.js", `
test("globals", () => {
	expect(1 + 2).toBe(3);
});
`)
	if err != nil {
		t.Fatalf("runTestFile returned file error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1: %#v", len(results), results)
	}
	if !results[0].Pass {
		t.Errorf("test did not pass: %#v", results[0])
	}
}

func TestRunTestFileAssertionFailureIsTestFailure(t *testing.T) {
	results, err := runTestSource(t, "failure.test.js", `
import { test, expect } from "bun:test";

test("fails", () => {
	expect(1 + 2).toBe(4);
});
`)
	if err != nil {
		t.Fatalf("assertion failure became a file error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1: %#v", len(results), results)
	}
	if results[0].Pass {
		t.Fatalf("failing assertion passed: %#v", results[0])
	}
	if !strings.Contains(results[0].Error, "Expected 4 but got 3") {
		t.Fatalf("unexpected assertion error %q", results[0].Error)
	}
}

func TestRunTestFileBunTestMockAndSpyOn(t *testing.T) {
	results, err := runTestSource(t, "mock.test.ts", `
import { test, expect, mock, spyOn } from "bun:test";

test("mock and spyOn", () => {
	const fn = mock((x: number) => x * 2);
	expect(fn(21)).toBe(42);
	expect(fn).toHaveBeenCalledTimes(1);
	const obj = { greet: (name: string) => "hi " + name };
	const spy = spyOn(obj, "greet");
	expect(obj.greet("ramune")).toBe("hi ramune");
	expect(spy).toHaveBeenCalledWith("ramune");
});
`)
	if err != nil {
		t.Fatalf("runTestFile returned file error: %v", err)
	}
	if len(results) != 1 || !results[0].Pass {
		t.Fatalf("got %#v, want one passing test", results)
	}
}

// A test file's import() calls load modules relative to the file.
func TestRunTestFileDynamicImport(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sibling.js"), []byte("exports.value = 42;\n"), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	path := filepath.Join(dir, "dynamic.test.ts")
	if err := os.WriteFile(path, []byte(`import { test, expect } from "bun:test";

test("imports", async () => {
	const ns: any = await import("./sibling.js");
	expect(ns.value).toBe(42);
	expect(ns.default.value).toBe(42);
	expect(Object.keys(ns).join()).toBe("default,module.exports,value");
});
`), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	results, err := runTestFile(path, nil)
	if err != nil {
		t.Fatalf("runTestFile returned file error: %v", err)
	}
	if result := findTestResult(t, results, "imports"); !result.Pass {
		t.Fatalf("imports result = %#v, want passing", result)
	}
}
