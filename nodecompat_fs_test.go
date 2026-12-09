package ramune_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestFsReadFileCallback(t *testing.T) {
	r := sharedNodeCompat(t)

	// Write a temp file to read back.
	tmp := filepath.Join(t.TempDir(), "cb_test.txt")
	if err := os.WriteFile(tmp, []byte("callback data"), 0o644); err != nil {
		t.Fatal(err)
	}

	// fs.readFile uses setTimeout(cb, 0) so we need EvalAsync to drive the event loop.
	v, err := r.EvalAsync(`
		new Promise(function(resolve, reject) {
			var fs = require('fs');
			fs.readFile(` + strconv.Quote(tmp) + `, 'utf8', function(err, data) {
				if (err) reject(err);
				else resolve(data);
			});
		})
	`)
	if err != nil {
		t.Fatalf("EvalAsync failed: %v", err)
	}
	defer v.Close()

	s, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	if s != "callback data" {
		t.Fatalf("got %q, want %q", s, "callback data")
	}
}

func TestFsPromisesReadFile(t *testing.T) {
	r := sharedNodeCompat(t)

	tmp := filepath.Join(t.TempDir(), "promise_read.txt")
	if err := os.WriteFile(tmp, []byte("promise data"), 0o644); err != nil {
		t.Fatal(err)
	}

	v, err := r.EvalAsync(`
		(async function() {
			var fs = require('fs');
			return await fs.promises.readFile(` + strconv.Quote(tmp) + `, 'utf8');
		})()
	`)
	if err != nil {
		t.Fatalf("EvalAsync failed: %v", err)
	}
	defer v.Close()

	s, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	if s != "promise data" {
		t.Fatalf("got %q, want %q", s, "promise data")
	}
}

func TestFsPromisesWriteReadRoundTrip(t *testing.T) {
	r := sharedNodeCompat(t)

	tmp := filepath.Join(t.TempDir(), "roundtrip.txt")

	v, err := r.EvalAsync(`
		(async function() {
			var fs = require('fs');
			await fs.promises.writeFile(` + strconv.Quote(tmp) + `, 'round trip content');
			return await fs.promises.readFile(` + strconv.Quote(tmp) + `, 'utf8');
		})()
	`)
	if err != nil {
		t.Fatalf("EvalAsync failed: %v", err)
	}
	defer v.Close()

	s, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	if s != "round trip content" {
		t.Fatalf("got %q, want %q", s, "round trip content")
	}

	// Verify file was actually written to disk.
	data, err := os.ReadFile(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "round trip content") {
		t.Fatalf("file content: %q", string(data))
	}
}

// TestFsMkdtemp checks fs.mkdtempSync against Node's: the directory it
// makes, its arguments and options, and the warning for a prefix that ends
// with X, whose X's mkdtemp(3) of macOS takes for part of the template.
func TestFsMkdtemp(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()
	dir, err := realPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dirJSON, _ := json.Marshal(dir)
	v, err := r.EvalAsync(`(async function() {
		var fs = require('fs'), path = require('path'), url = require('url');
		var dir = ` + string(dirJSON) + `;
		var warnings = [];
		process.on('warning', function(w) { warnings.push(w.name + ': ' + w.message); });
		// A message has the directory as it is, or as inspect quotes it,
		// with each backslash of a Windows path escaped.
		function attempt(f) {
			try { return f(); } catch (e) { return e.name + ' ' + e.code + ': ' + e.message.split(dir.replace(/\\/g, '\\\\')).join('<dir>').split(dir).join('<dir>'); }
		}
		var out = {};
		out.plain = fs.mkdtempSync(dir + '/a-');
		var bytes = fs.mkdtempSync(new Uint8Array(Buffer.from(dir + '/b-')), 'buffer');
		out.buffer = Buffer.isBuffer(bytes) ? bytes.toString() : 'not a Buffer';
		out.hex = Buffer.from(fs.mkdtempSync(dir + '/h-', { encoding: 'hex' }), 'hex').toString();
		out.url = fs.mkdtempSync(url.pathToFileURL(dir + '/u-'));
		out.x1 = fs.mkdtempSync(dir + '/x-X');
		out.x2 = fs.mkdtempSync(dir + '/x-X');
		out.nul = attempt(function() { return fs.mkdtempSync(dir + '/n\u0000'); });
		out.nulBytes = attempt(function() { return fs.mkdtempSync(new Uint8Array([47, 0])); });
		out.number = attempt(function() { return fs.mkdtempSync(5); });
		out.encoding = attempt(function() { return fs.mkdtempSync(dir + '/e-', 'xyz'); });
		out.options = attempt(function() { return fs.mkdtempSync(dir + '/o-', 5); });
		out.callback = await new Promise(function(resolve) {
			fs.mkdtemp(dir + '/c-', function(err, made) { resolve(err ? String(err) : made); });
		});
		out.promise = await fs.promises.mkdtemp(dir + '/p-');
		await new Promise(function(resolve) { setImmediate(resolve); });
		out.warnings = warnings;
		return JSON.stringify(out);
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	text, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatal(err)
	}
	random := "[A-Za-z0-9]{6}"
	xRandom := "X" + random
	if runtime.GOOS == "darwin" {
		xRandom = "[A-Za-z0-9]{7}"
	}
	for key, pattern := range map[string]string{
		"plain": "a-" + random, "buffer": "b-" + random, "hex": "h-" + random, "url": "u-" + random,
		"x1": "x-" + xRandom, "x2": "x-" + xRandom, "callback": "c-" + random, "promise": "p-" + random,
	} {
		made, _ := out[key].(string)
		separator := `/`
		if key == "url" && runtime.GOOS == "windows" {
			separator = `\`
		}
		if !regexp.MustCompile(`^` + regexp.QuoteMeta(dir) + regexp.QuoteMeta(separator) + pattern + `$`).MatchString(made) {
			t.Errorf("%s: made %q, want %s%s%s", key, made, dir, separator, pattern)
			continue
		}
		info, err := os.Stat(made)
		if err != nil || !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o700) {
			t.Errorf("%s: %q is not a directory with mode 0700 (%v)", key, made, err)
		}
	}
	for key, want := range map[string]string{
		"nul":      "TypeError ERR_INVALID_ARG_VALUE: The argument 'prefix' must be a string, Uint8Array, or URL without null bytes. Received '<dir>/n\\x00'",
		"nulBytes": "TypeError ERR_INVALID_ARG_VALUE: The argument 'prefix' must be a string, Uint8Array, or URL without null bytes. Received Uint8Array(2) [ 47, 0 ]",
		"number":   "TypeError ERR_INVALID_ARG_TYPE: The \"prefix\" argument must be of type string or an instance of Buffer or URL. Received type number (5)",
		"encoding": "TypeError ERR_INVALID_ARG_VALUE: The argument 'encoding' is invalid encoding. Received 'xyz'",
		"options":  "TypeError ERR_INVALID_ARG_TYPE: The \"options\" argument must be one of type string or object. Received type number (5)",
	} {
		if out[key] != want {
			t.Errorf("%s: got %q, want %q", key, out[key], want)
		}
	}
	warnings, _ := json.Marshal(out["warnings"])
	if want := `["Warning: mkdtemp() and mkstemp() templates ending with X are not portable. For details see: https://nodejs.org/api/fs.html"]`; string(warnings) != want {
		t.Errorf("warnings: got %s, want %s", warnings, want)
	}
}
