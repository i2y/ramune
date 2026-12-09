package main

import (
	"bytes"
	"os"
	"os/exec"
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

// The runner runs each test after the file has registered them all, awaits
// its Promise or done callback, and runs the hooks around it as Jest does.
func TestRunTestFileAwaitsTestsAndRunsHooks(t *testing.T) {
	results, err := runTestSource(t, "async.test.js", `
const log = [];
beforeAll(() => { log.push("beforeAll"); });
beforeEach(() => { log.push("beforeEach"); });
afterEach(() => { log.push("afterEach"); });
describe("outer", () => {
	beforeAll(async () => { await new Promise((r) => setTimeout(r, 5)); log.push("outer beforeAll"); });
	beforeEach(() => { log.push("outer beforeEach"); });
	afterEach(() => { log.push("outer afterEach"); });
	afterAll(() => { throw new Error("afterAll ran"); });
	test("first", () => { log.push("first"); });
});
test("order", () => {
	expect(log).toEqual(["beforeAll", "outer beforeAll", "beforeEach", "outer beforeEach", "first",
		"outer afterEach", "afterEach", "beforeEach"]);
});
test("async failure", async () => {
	await new Promise((r) => setTimeout(r, 1));
	expect(1).toBe(2);
});
test("rejection", () => Promise.reject(new Error("nope")));
test("done", (done) => { setTimeout(() => done(), 1); });
test("done error", (done) => { setTimeout(() => done(new Error("bad")), 1); });
test("timeout", () => new Promise(() => {}), 50);
test("resolves and rejects", async () => {
	await expect(Promise.resolve(3)).resolves.toBe(3);
	await expect(Promise.reject(new Error("boom"))).rejects.toThrow("boom");
	await expect(Promise.resolve(1)).rejects.toThrow();
});
describe("broken setup", () => {
	beforeAll(() => { throw new Error("setup"); });
	test("a", () => {});
});
test("equality", () => {
	expect({ a: 1, b: { c: [1, 2] } }).toEqual({ b: { c: [1, 2] }, a: 1 });
	expect({ a: 1, u: undefined }).toEqual({ a: 1 });
	expect({ a: 1, u: undefined }).not.toStrictEqual({ a: 1 });
	expect(new Map([[1, { x: 1 }]])).toEqual(new Map([[1, { x: 1 }]]));
	expect(new Map([[1, 1]])).not.toEqual(new Map([[1, 2]]));
	expect(new Set([1, 2])).toEqual(new Set([2, 1]));
	expect([1, 2, 3]).not.toEqual([1, 2]);
	expect({ user: { name: "Ada", age: 36 } }).toMatchObject({ user: { name: "Ada" } });
	expect({ id: 7, name: "xy" }).toEqual({ id: expect.any(Number), name: expect.stringContaining("x") });
	expect(NaN).toBe(NaN);
	class P { constructor() { this.v = 1; } }
	expect(new P()).toEqual({ v: 1 });
	expect(new P()).not.toStrictEqual({ v: 1 });
});
test.each([[1, 1, 2], [2, 3, 5]])("add(%i, %i) = %i", (a, b, sum) => { expect(a + b).toBe(sum); });
test.each([{ a: 1, b: 2 }])("obj $a + $b", ({ a, b }) => { expect(a + b).toBe(3); });
`)
	if err != nil {
		t.Fatalf("runTestFile returned file error: %v", err)
	}
	want := []struct {
		name  string
		pass  bool
		error string
	}{
		{"outer > first", true, ""},
		{"outer > afterAll", false, "Error: afterAll ran"},
		{"order", true, ""},
		{"async failure", false, "Expected 2 but got 1"},
		{"rejection", false, "Error: nope"},
		{"done", true, ""},
		{"done error", false, "Error: bad"},
		{"timeout", false, "test timed out after 50ms"},
		{"resolves and rejects", false, "Expected the Promise to reject but it resolved to 1"},
		{"broken setup > a", false, "beforeAll hook failed: Error: setup"},
		{"equality", true, ""},
		{"add(1, 1) = 2", true, ""},
		{"add(2, 3) = 5", true, ""},
		{"obj 1 + 2", true, ""},
	}
	if len(results) != len(want) {
		t.Fatalf("got %d results, want %d: %#v", len(results), len(want), results)
	}
	for i, w := range want {
		r := results[i]
		if r.Name != w.name || r.Pass != w.pass || !strings.Contains(r.Error, w.error) || r.Skipped || r.Todo {
			t.Errorf("result %d = %#v, want name %q pass %v error containing %q", i, r, w.name, w.pass, w.error)
		}
	}
}

// When a file marks tests or describes only, only those run (a describe
// skipped stays skipped); the rest are reported as skipped.
func TestRunTestFileOnlyAndSkip(t *testing.T) {
	results, err := runTestSource(t, "only.test.ts", `
test("not focused", () => { throw new Error("ran"); });
test.only("focused", () => {});
describe.only("block", () => {
	test("inside", () => {});
	test.skip("skipped inside", () => { throw new Error("ran"); });
});
describe.skip("skipped block", () => {
	test.only("only in skip", () => { throw new Error("ran"); });
});
test.todo("later");
`)
	if err != nil {
		t.Fatalf("runTestFile returned file error: %v", err)
	}
	got := make([]string, 0, len(results))
	for _, r := range results {
		state := "pass"
		switch {
		case r.Todo:
			state = "todo"
		case r.Skipped:
			state = "skip"
		case !r.Pass:
			state = "fail: " + r.Error
		}
		got = append(got, r.Name+" "+state)
	}
	want := []string{
		"not focused skip", "focused pass", "block > inside pass", "block > skipped inside skip",
		"skipped block > only in skip skip", "later todo",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("results:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A test that waits for something nothing can settle, with no timeout, ends
// the file's run: the results so far come back, with that test failed.
func TestRunTestFileStopsOnUnsettlableTest(t *testing.T) {
	path := writeTestFile(t, "hang.test.js", `
test("ok", () => {});
test("hangs", () => new Promise(() => {}));
test("never reached", () => {});
`)
	results, err := runTestFileWithTimeout(path, nil, -1)
	if err != nil {
		t.Fatalf("runTestFile returned file error: %v", err)
	}
	if len(results) != 2 || results[0].Name != "ok" || !results[0].Pass ||
		results[1].Name != "hangs" || results[1].Pass || !strings.Contains(results[1].Error, "did not resolve") {
		t.Fatalf("results = %#v", results)
	}
}

func TestIsTestFile(t *testing.T) {
	for name, want := range map[string]bool{
		"a.test.ts": true, "a_test.js": true, "a.spec.tsx": true, "a_spec.ts": true, "a.test.tsx": true,
		"a.ts": false, "test.ts": false, "a.test.mjs": false, "a.tests.ts": false,
	} {
		if got := isTestFile(name); got != want {
			t.Errorf("isTestFile(%q) = %v, want %v", name, got, want)
		}
	}
}

// ramune test's marks and summary color only when stderr's color depth is
// greater than two. In particular a pipe stays plain, while FORCE_COLOR=1
// colors even a pipe, as Node's test runner decides for its reporter.
func TestTestCmdColorOutputToPipe(t *testing.T) {
	if os.Getenv("RAMUNE_TESTCMD_COLOR_HELPER") == "1" {
		testCmd([]string{os.Getenv("RAMUNE_TESTCMD_COLOR_DIR")})
		os.Exit(0)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "passing.test.js"), []byte("test('passes', () => {});\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		extraEnv  []string
		wantColor bool
	}{
		{"pipe", nil, false},
		{"force color", []string{"FORCE_COLOR=1"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestTestCmdColorOutputToPipe$")
			env := []string{
				"RAMUNE_TESTCMD_COLOR_HELPER=1",
				"RAMUNE_TESTCMD_COLOR_DIR=" + dir,
				"HOME=" + os.Getenv("HOME"),
				"PATH=" + os.Getenv("PATH"),
			}
			cmd.Env = append(env, tc.extraEnv...)
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("helper: %v\nstderr:\n%s", err, stderr.String())
			}
			hasColor := strings.Contains(stderr.String(), "\x1b[")
			if hasColor != tc.wantColor {
				t.Fatalf("escape codes present = %v, want %v; stderr %q", hasColor, tc.wantColor, stderr.String())
			}
			if !strings.Contains(stderr.String(), "1 passed") {
				t.Fatalf("summary missing: %q", stderr.String())
			}
		})
	}
}
