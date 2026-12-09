//go:build windows

package ramune_test

import (
	"path/filepath"
	"regexp"
	"testing"

	"github.com/i2y/ramune"
)

// A slash-leading specifier keeps the drive letter of the entry's file URL:
// /nonexistent/module.js below file:///D:/dir/entry.cjs is the file URL of
// D:\nonexistent\module.js, so resolution reaches the file system's missing
// module error rather than rejecting the URL as driveless.
func TestWindowsSlashSpecifierKeepsDrive(t *testing.T) {
	rt := newRunFileRuntime(t)
	defer rt.Close()
	dir := writeRunFileFixtures(t, map[string]string{
		"entry.cjs": `import('/nonexistent/module.js').then(
			function() { globalThis.__result = 'loaded'; },
			function(e) { globalThis.__result = [e.code, e.url || '', String(e.message)].join('|'); }
		);`,
	})
	if err := ramune.RunFile(rt, filepath.Join(dir, "entry.cjs"), ramune.RunFileOptions{}); err != nil {
		t.Fatal(err)
	}
	got := evalRunFileString(t, rt, "globalThis.__result")
	if !regexp.MustCompile(`^ERR_MODULE_NOT_FOUND\|file:///[A-Za-z]:/nonexistent/module\.js\|`).MatchString(got) {
		t.Fatalf("import result %q", got)
	}
}

func TestWindowsImportMetaResolveKeepsDrive(t *testing.T) {
	rt := newRunFileRuntime(t)
	defer rt.Close()
	dir := writeRunFileFixtures(t, map[string]string{
		"entry.mjs": `globalThis.__result = import.meta.resolve('/nonexistent/module.js');`,
	})
	if err := ramune.RunFile(rt, filepath.Join(dir, "entry.mjs"), ramune.RunFileOptions{}); err != nil {
		t.Fatal(err)
	}
	got := evalRunFileString(t, rt, "globalThis.__result")
	if !regexp.MustCompile(`^file:///[A-Za-z]:/nonexistent/module\.js$`).MatchString(got) {
		t.Fatalf("import.meta.resolve result %q", got)
	}
}
