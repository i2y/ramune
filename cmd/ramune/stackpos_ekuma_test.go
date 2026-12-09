//go:build !jsc

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/ramune"
	"github.com/i2y/ramune/internal/runmain"
)

// ramune run hands a CommonJS file's source to the runtime, which compiles
// it, so that its frames show the source's lines and columns.
func TestRunFileEntryFramesShowSourcePositions(t *testing.T) {
	file := filepath.Join(t.TempDir(), "main.ts")
	source := "type X = { a: number };\nconst x: X = { a: 1 };\nglobalThis.__result = new Error(String(x.a)).stack.split('\\n')[1].trim();\n"
	if err := os.WriteFile(file, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	rt, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Skipf("engine not available: %v", err)
	}
	defer rt.Close()
	exitCode, err := runmain.Run(rt, file, source, runmain.File, false)
	if err != nil || exitCode != 0 {
		t.Fatalf("running %s: exit code %d, %v", file, exitCode, err)
	}
	v, err := rt.Eval("String(globalThis.__result)")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	frame, _ := v.GoString()
	if !strings.HasSuffix(frame, "main.ts:3:23)") {
		t.Fatalf("frame = %q, want the source's position main.ts:3:23", frame)
	}
}
