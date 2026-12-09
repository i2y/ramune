package ramune

import (
	"runtime"
	"strings"
	"testing"
)

// Stack frames of the code the runtime transforms (ES modules, TypeScript,
// the import() and import.meta rewrites) show the source's lines and
// columns, as Node's do (testdata/stackpos).
func TestStackPosNodeCorpus1(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the corpus's file URLs and paths are POSIX ones")
	}
	if !testBackendEkuma {
		t.Skip("JavaScriptCore formats its own stack traces, whose frames show the positions of the code it runs")
	}
	runNodeCorpus(t, "stackpos", "cases1.js", "node1.json", "pinned_ekuma1.json")
}

// The store transforms a script's source again only when a frame of the
// script is mapped, once, and maps nothing when that does not give the
// code the script was compiled from.
func TestSourceMapStoreTransformsLazily(t *testing.T) {
	s := newSourceMapStore()
	source := "const a: number = 1;\nthrow new Error('x');\n"
	code := "const a = 1;\nthrow new Error('x');\n"
	calls := 0
	s.register("m.ts", source, code, -1, func() (string, *positionMap) {
		calls++
		return code, newPositionMap(source, code, "", nil)
	})
	if calls != 0 {
		t.Fatalf("register transformed the source %d times", calls)
	}
	if _, _, ok := s.lookup("m.ts", 2, 1); ok {
		t.Fatal("a script whose wrapper is not known yet was mapped")
	}
	if calls != 0 {
		t.Fatalf("lookup before the wrapper transformed the source %d times", calls)
	}
	s.wrapped("m.ts", "(function () {"+code+"\n})", len("(function () {"))
	for i := 0; i < 2; i++ {
		line, column, ok := s.lookup("m.ts", 2, 7)
		if !ok || line != 2 || column != 7 {
			t.Fatalf("lookup = %d:%d %v, want 2:7", line, column, ok)
		}
	}
	if calls != 1 {
		t.Fatalf("the source was transformed %d times, want once", calls)
	}

	s.register("other.ts", source, code, -1, func() (string, *positionMap) {
		return code + "// changed", newPositionMap(source, code, "", nil)
	})
	s.wrapped("other.ts", "(function () {"+code+"\n})", len("(function () {"))
	if _, _, ok := s.lookup("other.ts", 2, 7); ok {
		t.Fatal("a script whose source transforms to other code was mapped")
	}

	s.register("wrong.ts", source, code, -1, func() (string, *positionMap) { return code, nil })
	s.wrapped("wrong.ts", "(function () { other code })", len("(function () {"))
	if p, _ := s.get("wrong.ts"); p != nil {
		t.Fatal("a script whose wrapper does not hold the registered code kept its positions")
	}
}

// A script that runs its source as it is has its wrapper's columns taken
// off its first line, and the columns after characters outside the BMP
// counted in UTF-16 code units, as V8 counts them.
func TestSourceMapStorePlainScripts(t *testing.T) {
	s := newSourceMapStore()
	prefix := "(function (exports) {"
	code := "f(); g();\nconst s = '\U0001F600'; h();\n"
	s.register("plain.js", "", code, -1, nil)
	s.wrapped("plain.js", prefix+code+"\n})", len(prefix))
	trace := "Error: x\n    at f (plain.js:1:22)\n    at plain.js:2:19\n    at other.js:1:30"
	want := "Error: x\n    at f (plain.js:1:1)\n    at plain.js:2:20\n    at other.js:1:30"
	if got := s.mapTrace(trace); got != want {
		t.Fatalf("mapTrace =\n%s\nwant\n%s", got, want)
	}
	if !strings.Contains(s.mapTrace("Error: no frames"), "no frames") {
		t.Fatal("a trace without frames changed")
	}
}
