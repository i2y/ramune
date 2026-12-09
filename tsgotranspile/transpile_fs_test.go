package tsgotranspile

import (
	"sync"
	"testing"

	"github.com/i2y/ramune/internal/tsgo/ast"
	"github.com/i2y/ramune/internal/tsgo/bundled"
	"github.com/i2y/ramune/internal/tsgo/core"
	"github.com/i2y/ramune/internal/tsgo/vfs"
	"github.com/i2y/ramune/internal/tsgo/vfs/osvfs"
)

// recordingFS records the paths a transpile asks its base file system
// about.
type recordingFS struct {
	vfs.FS
	mu    sync.Mutex
	paths []string
}

func (r *recordingFS) record(p string) {
	r.mu.Lock()
	r.paths = append(r.paths, p)
	r.mu.Unlock()
}

func (r *recordingFS) FileExists(p string) bool {
	r.record(p)
	return r.FS.FileExists(p)
}

func (r *recordingFS) ReadFile(p string) (string, bool) {
	r.record(p)
	return r.FS.ReadFile(p)
}

func (r *recordingFS) DirectoryExists(p string) bool {
	r.record(p)
	return r.FS.DirectoryExists(p)
}

func (r *recordingFS) GetAccessibleEntries(p string) vfs.Entries {
	r.record(p)
	return r.FS.GetAccessibleEntries(p)
}

func (r *recordingFS) Stat(p string) vfs.FileInfo {
	r.record(p)
	return r.FS.Stat(p)
}

func (r *recordingFS) WalkDir(root string, walkFn vfs.WalkDirFunc) error {
	r.record(root)
	return r.FS.WalkDir(root, walkFn)
}

func (r *recordingFS) Realpath(p string) string {
	r.record(p)
	return r.FS.Realpath(p)
}

// A transpile sees its one source and the bundled lib files only: the
// imports, type references and package scope of a source in the synthetic
// directory name nothing on disk, and looking for them there read the
// directories from the system's temporary directory up to the root on
// every call (every module the ES module loader compiles).
func TestTranspileReadsNothingOnDisk(t *testing.T) {
	rec := &recordingFS{FS: bundled.WrapFS(osvfs.FS())}
	tr := &Transpiler{baseFS: rec, libPath: bundled.LibPath(), libs: make(map[string]*ast.SourceFile)}
	src := "/// <reference types=\"node\" />\n/// <reference path=\"./other.ts\" />\nimport a from './a';\nimport b from 'b';\nexport default a + b;\n"
	for _, name := range []string{"entry.ts", "entry.tsx", "entry.mts", "entry.cts", "entry.js"} {
		for _, module := range []core.ModuleKind{core.ModuleKindCommonJS, core.ModuleKindPreserve} {
			r, err := tr.Transpile(src, Options{FileName: name, Target: core.ScriptTargetESNext, Module: module})
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if r.JS == "" {
				t.Fatalf("%s: no output", name)
			}
		}
	}
	for _, p := range rec.paths {
		if !bundled.IsBundled(p) {
			t.Errorf("the transpile asked the disk about %s", p)
		}
	}
}
