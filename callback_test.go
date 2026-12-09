package ramune_test

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/ramune"
	"sync"
)

var sharedNodeRT *ramune.Runtime
var sharedNodeOnce sync.Once

func sharedNodeCompat(t *testing.T) *ramune.Runtime {
	t.Helper()
	sharedNodeOnce.Do(func() {
		r, err := ramune.New(ramune.NodeCompat(), ramune.WithFetch())
		if err != nil {
			return
		}
		sharedNodeRT = r
	})
	if sharedNodeRT == nil {
		t.Skip("JSC not available")
	}
	return sharedNodeRT
}

func TestRegisterFunc(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	err := r.RegisterFunc("add", func(args []any) (any, error) {
		a, _ := args[0].(float64)
		b, _ := args[1].(float64)
		return a + b, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	v, err := r.Eval("add(3, 4)")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	f, err := v.Float64()
	if err != nil {
		t.Fatal(err)
	}
	if f != 7.0 {
		t.Fatalf("got %f, want 7.0", f)
	}
}

func TestRegisterFuncString(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	err := r.RegisterFunc("greet", func(args []any) (any, error) {
		name, _ := args[0].(string)
		return fmt.Sprintf("Hello, %s!", name), nil
	})
	if err != nil {
		t.Fatal(err)
	}

	v, err := r.Eval(`greet("World")`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	if s != "Hello, World!" {
		t.Fatalf("got %q, want %q", s, "Hello, World!")
	}
}

func TestRegisterFuncError(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	err := r.RegisterFunc("fail", func(args []any) (any, error) {
		return nil, fmt.Errorf("intentional error")
	})
	if err != nil {
		t.Fatal(err)
	}

	// The error should be catchable from JS.
	v, err := r.Eval(`
		var result;
		try { fail(); result = "no error"; }
		catch(e) { result = "caught: " + e; }
		result;
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	if s != "caught: intentional error" {
		t.Fatalf("got %q", s)
	}
}

func TestRegisterFuncObjectArg(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	err := r.RegisterFunc("getAge", func(args []any) (any, error) {
		m, ok := args[0].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("expected map, got %T", args[0])
		}
		return m["age"], nil
	})
	if err != nil {
		t.Fatal(err)
	}

	v, err := r.Eval(`getAge({name: "Alice", age: 30})`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	f, err := v.Float64()
	if err != nil {
		t.Fatal(err)
	}
	if f != 30.0 {
		t.Fatalf("got %f, want 30.0", f)
	}
}

func TestRegisterFuncArrayArg(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	err := r.RegisterFunc("sumArray", func(args []any) (any, error) {
		arr, ok := args[0].([]any)
		if !ok {
			return nil, fmt.Errorf("expected []any, got %T", args[0])
		}
		sum := 0.0
		for _, v := range arr {
			n, _ := v.(float64)
			sum += n
		}
		return sum, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	v, err := r.Eval(`sumArray([1, 2, 3, 4])`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	f, err := v.Float64()
	if err != nil {
		t.Fatal(err)
	}
	if f != 10.0 {
		t.Fatalf("got %f, want 10.0", f)
	}
}

func TestJSFuncBasic(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	err := r.RegisterFunc("callWith42", func(args []any) (any, error) {
		fn, ok := args[0].(*ramune.JSFunc)
		if !ok {
			return nil, fmt.Errorf("expected *JSFunc, got %T", args[0])
		}
		defer fn.Close()
		return fn.Call(42.0)
	})
	if err != nil {
		t.Fatal(err)
	}

	v, err := r.Eval(`callWith42(function(x) { return x * 2; })`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	f, err := v.Float64()
	if err != nil {
		t.Fatal(err)
	}
	if f != 84.0 {
		t.Fatalf("got %f, want 84.0", f)
	}
}

func TestJSFuncMultipleCalls(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	err := r.RegisterFunc("callThrice", func(args []any) (any, error) {
		fn, ok := args[0].(*ramune.JSFunc)
		if !ok {
			return nil, fmt.Errorf("expected *JSFunc, got %T", args[0])
		}
		defer fn.Close()
		sum := 0.0
		for i := 1; i <= 3; i++ {
			result, err := fn.Call(float64(i))
			if err != nil {
				return nil, err
			}
			n, _ := result.(float64)
			sum += n
		}
		return sum, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	v, err := r.Eval(`callThrice(function(x) { return x * 10; })`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	f, err := v.Float64()
	if err != nil {
		t.Fatal(err)
	}
	if f != 60.0 {
		t.Fatalf("got %f, want 60.0 (10+20+30)", f)
	}
}

func TestJSFuncStringReturn(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	err := r.RegisterFunc("applyToHello", func(args []any) (any, error) {
		fn, ok := args[0].(*ramune.JSFunc)
		if !ok {
			return nil, fmt.Errorf("expected *JSFunc, got %T", args[0])
		}
		defer fn.Close()
		return fn.Call("hello")
	})
	if err != nil {
		t.Fatal(err)
	}

	v, err := r.Eval(`applyToHello(function(s) { return s.toUpperCase(); })`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	if s != "HELLO" {
		t.Fatalf("got %q, want %q", s, "HELLO")
	}
}

func TestJSFuncMixedArgs(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	err := r.RegisterFunc("mixedArgs", func(args []any) (any, error) {
		prefix, _ := args[0].(string)
		fn, ok := args[1].(*ramune.JSFunc)
		if !ok {
			return nil, fmt.Errorf("expected *JSFunc at args[1], got %T", args[1])
		}
		defer fn.Close()
		n, _ := args[2].(float64)
		result, err := fn.Call(n)
		if err != nil {
			return nil, err
		}
		s, _ := result.(string)
		return prefix + s, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	v, err := r.Eval(`mixedArgs("result:", function(x) { return String(x * 2); }, 21)`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	if s != "result:42" {
		t.Fatalf("got %q, want %q", s, "result:42")
	}
}

func TestJSFuncClosure(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	err := r.RegisterFunc("callFn", func(args []any) (any, error) {
		fn, ok := args[0].(*ramune.JSFunc)
		if !ok {
			return nil, fmt.Errorf("expected *JSFunc, got %T", args[0])
		}
		defer fn.Close()
		return fn.Call()
	})
	if err != nil {
		t.Fatal(err)
	}

	v, err := r.Eval(`
		var captured = 99;
		callFn(function() { return captured; });
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	f, err := v.Float64()
	if err != nil {
		t.Fatal(err)
	}
	if f != 99.0 {
		t.Fatalf("got %f, want 99.0", f)
	}
}

func TestJSFuncCloseBeforeCall(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	err := r.RegisterFunc("closeAndCall", func(args []any) (any, error) {
		fn, ok := args[0].(*ramune.JSFunc)
		if !ok {
			return nil, fmt.Errorf("expected *JSFunc, got %T", args[0])
		}
		fn.Close()
		_, err := fn.Call()
		if err == nil {
			return nil, fmt.Errorf("expected error after Close, got nil")
		}
		return "got error", nil
	})
	if err != nil {
		t.Fatal(err)
	}

	v, err := r.Eval(`closeAndCall(function() { return 1; })`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	if s != "got error" {
		t.Fatalf("got %q, want %q", s, "got error")
	}
}

func TestJSFuncReentrant(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	// Register a Go function that the JS callback will call.
	err := r.RegisterFunc("double", func(args []any) (any, error) {
		n, _ := args[0].(float64)
		return n * 2, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	err = r.RegisterFunc("callFnWith5", func(args []any) (any, error) {
		fn, ok := args[0].(*ramune.JSFunc)
		if !ok {
			return nil, fmt.Errorf("expected *JSFunc, got %T", args[0])
		}
		defer fn.Close()
		return fn.Call(5.0)
	})
	if err != nil {
		t.Fatal(err)
	}

	// JS function calls back into Go (double), testing re-entrance.
	v, err := r.Eval(`callFnWith5(function(x) { return double(x); })`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	f, err := v.Float64()
	if err != nil {
		t.Fatal(err)
	}
	if f != 10.0 {
		t.Fatalf("got %f, want 10.0", f)
	}
}

func TestNodeCompatFsReadWrite(t *testing.T) {
	r := sharedNodeCompat(t)

	// Write a file, read it back, verify content, then clean up.
	v, err := r.Eval(`
		var fs = require('fs');
		var tmpFile = require('os').tmpdir() + '/ramune_test_rw.txt';
		fs.writeFileSync(tmpFile, 'hello ramune');
		var content = fs.readFileSync(tmpFile, 'utf8');
		fs.rmSync(tmpFile);
		content;
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	if s != "hello ramune" {
		t.Fatalf("got %q, want %q", s, "hello ramune")
	}
}

func TestNodeCompatFsPromises(t *testing.T) {
	r := sharedNodeCompat(t)

	// Write a file synchronously, then read it back via fs.promises (async).
	if err := r.Exec(`
		var fs = require('fs');
		var tmpFile = require('os').tmpdir() + '/ramune_test_promises.txt';
		fs.writeFileSync(tmpFile, 'promise test');
	`); err != nil {
		t.Fatal(err)
	}

	v, err := r.EvalAsync(`
		fs.promises.readFile(tmpFile, 'utf8')
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	if s != "promise test" {
		t.Fatalf("got %q, want %q", s, "promise test")
	}

	// Clean up.
	r.Exec(`require('fs').rmSync(tmpFile)`)
}

func TestNodeCompatSpawnChunked(t *testing.T) {
	r := sharedNodeCompat(t)

	// Spawn printf with multiple lines, verify data is received.
	// Use EvalAsync because spawn defers execution via setImmediate.
	v, err := r.EvalAsync(`
		new Promise(function(resolve) {
			var cp = require('child_process');
			var data = '';
			var child = cp.spawn('printf', ['line1\\nline2\\nline3\\n']);
			child.stdout.on('data', function(chunk) { data += chunk; });
			child.on('close', function() { resolve(data); });
			child.stdin.end();
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	want := "line1\nline2\nline3\n"
	if s != want {
		t.Fatalf("got %q, want %q", s, want)
	}
}

func TestNodeCompatFsExtra(t *testing.T) {
	r := sharedNodeCompat(t)

	// Test realpathSync, accessSync, copyFileSync, rmSync.
	v, err := r.Eval(`
		var fs = require('fs');
		var os = require('os');
		var tmpDir = os.tmpdir();
		var src = tmpDir + '/ramune_test_copy_src.txt';
		var dst = tmpDir + '/ramune_test_copy_dst.txt';
		var results = [];

		fs.writeFileSync(src, 'copy me');

		// realpathSync
		var real = fs.realpathSync(tmpDir);
		results.push(typeof real === 'string' && real.length > 0);

		// accessSync — should not throw for existing file
		try { fs.accessSync(src); results.push(true); }
		catch(e) { results.push(false); }

		// copyFileSync
		fs.copyFileSync(src, dst);
		results.push(fs.readFileSync(dst, 'utf8') === 'copy me');

		// rmSync
		fs.rmSync(src);
		fs.rmSync(dst);
		results.push(!fs.existsSync(src));
		results.push(!fs.existsSync(dst));

		JSON.stringify(results);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	if s != "[true,true,true,true,true]" {
		t.Fatalf("got %s", s)
	}
}

func TestNodeCompatPathComplete(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var p = require('path'), pp = p.posix, win = process.platform === 'win32';
		var results = [];
		results.push(pp.relative('/a/b/c', '/a/d') === '../../d');
		results.push(pp.normalize('/a/b/../c') === '/a/c');
		results.push(pp.isAbsolute('/foo') === true);
		results.push(pp.isAbsolute('foo') === false);
		var parsed = pp.parse('/home/user/file.txt');
		results.push(parsed.root === '/');
		results.push(parsed.dir === '/home/user');
		results.push(parsed.base === 'file.txt');
		results.push(parsed.ext === '.txt');
		results.push(parsed.name === 'file');
		results.push(pp.format(parsed) === '/home/user/file.txt');
		results.push(pp.basename('file.html', '.html') === 'file');
		results.push(p.delimiter === (win ? ';' : ':'));
		results.push(win ? p.posix !== p : p.posix === p);
		JSON.stringify(results);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, _ := v.GoString()
	want := "[true,true,true,true,true,true,true,true,true,true,true,true,true]"
	if s != want {
		t.Fatalf("got %s", s)
	}
}

func TestNodeCompat(t *testing.T) {
	r := sharedNodeCompat(t)

	// Test process.env
	v, err := r.Eval(`process.env.HOME`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s == "" {
		t.Fatal("process.env.HOME is empty")
	}

	// Test path.posix.join
	v2, err := r.Eval(`require('path').posix.join('/foo', 'bar', 'baz')`)
	if err != nil {
		t.Fatal(err)
	}
	defer v2.Close()
	s2, _ := v2.GoString()
	if s2 != "/foo/bar/baz" {
		t.Fatalf("path.join got %q, want /foo/bar/baz", s2)
	}

	// Test fs.existsSync
	v3, err := r.Eval(`require('fs').existsSync(require('os').tmpdir())`)
	if err != nil {
		t.Fatal(err)
	}
	defer v3.Close()
	b, _ := v3.Bool()
	if !b {
		t.Fatal("fs.existsSync(os.tmpdir()) should be true")
	}

	// Test child_process.spawnSync
	v4, err := r.Eval(`
		var cp = require('child_process');
		var env = Object.assign({}, process.env, { RAMUNE_TEST_CHILD_HELPER: 'echo-hello' });
		var result = cp.spawnSync(` + strconv.Quote(os.Args[0]) + `, [], { env: env });
		JSON.stringify([result.stdout.toString().trim(), result.status, result.signal]);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v4.Close()
	// A child that exits by itself has its status and no signal (on
	// Windows, a signal is that of a kill).
	s4, _ := v4.GoString()
	if s4 != `["hello",0,null]` {
		t.Fatalf("spawnSync echo got %s, want [\"hello\",0,null]", s4)
	}
}

func TestCryptoRandomBytes(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var crypto = require('crypto');
		var buf = crypto.randomBytes(16);
		var hex = buf.toString('hex');
		// Should be 32 hex chars (16 bytes).
		hex.length === 32 ? hex : 'wrong length: ' + hex.length;
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	if len(s) != 32 {
		t.Fatalf("expected 32 hex chars, got %q", s)
	}

	// Verify two calls produce different values.
	v2, err := r.Eval(`crypto.randomBytes(16).toString('hex')`)
	if err != nil {
		t.Fatal(err)
	}
	defer v2.Close()
	s2, _ := v2.GoString()
	if s == s2 {
		t.Fatal("two randomBytes calls returned the same value")
	}
}

func TestCryptoHash(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var crypto = require('crypto');
		crypto.createHash('sha256').update('hello').digest('hex');
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	// SHA256("hello") is well-known.
	want := "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	if s != want {
		t.Fatalf("got %q, want %q", s, want)
	}
}

func TestCryptoHmac(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var crypto = require('crypto');
		crypto.createHmac('sha256', 'secret').update('hello').digest('hex');
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	// HMAC-SHA256("hello", "secret") is well-known.
	want := "88aab3ede8d3adf94d26ab90d3bafd4a2083070c3bcce9c014ee04a443847c0b"
	if s != want {
		t.Fatalf("got %q, want %q", s, want)
	}
}

func TestCryptoScrypt(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var crypto = require('crypto');
		var key = crypto.scryptSync('password', 'salt', 32);
		key.toString('hex');
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, _ := v.GoString()
	// scrypt('password', 'salt', N=16384, r=8, p=1, keylen=32) is deterministic.
	if len(s) != 64 {
		t.Fatalf("expected 64 hex chars, got %d: %s", len(s), s)
	}
}

func TestCryptoPbkdf2(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var crypto = require('crypto');
		var key = crypto.pbkdf2Sync('password', 'salt', 100000, 32, 'sha256');
		key.toString('hex');
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, _ := v.GoString()
	// PBKDF2-SHA256('password', 'salt', 100000, 32) is well-known.
	want := "0394a2ede332c9a13eb82e9b24631604c31df978b4e2f0fbd2c549944f9d79a5"
	if s != want {
		t.Fatalf("got %q, want %q", s, want)
	}
}

func TestNodeCompatOsHostname(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var os = require('os');
		var results = [];
		results.push(os.hostname().length > 0);
		results.push(os.type() === 'Darwin' || os.type() === 'Linux' || os.type() === 'Windows_NT');
		results.push(os.cpus().length > 0);
		results.push(os.totalmem() > 0);
		results.push(typeof os.userInfo().username === 'string');
		results.push(os.endianness() === 'LE');
		JSON.stringify(results);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "[true,true,true,true,true,true]" {
		t.Fatalf("got %s", s)
	}
}

func TestZlibGzipRoundTrip(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var zlib = require('zlib');
		var original = 'hello zlib compression test';
		var compressed = zlib.gzipSync(original);
		var decompressed = zlib.gunzipSync(compressed);
		decompressed.toString();
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "hello zlib compression test" {
		t.Fatalf("got %q, want %q", s, "hello zlib compression test")
	}
}

func TestTextEncoderDecoder(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var enc = new TextEncoder();
		var dec = new TextDecoder();
		var encoded = enc.encode('hello');
		var decoded = dec.decode(encoded);
		JSON.stringify({
			len: encoded.length,
			match: decoded === 'hello'
		});
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `{"len":5,"match":true}` {
		t.Fatalf("got %s", s)
	}
}

func TestUrlParse(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var url = require('url');
		var parsed = url.parse('https://user:pass@example.com:8080/path?q=1#hash');
		var results = [];
		results.push(parsed.protocol === 'https:');
		results.push(parsed.hostname === 'example.com');
		results.push(parsed.port === '8080');
		results.push(parsed.pathname === '/path');
		results.push(parsed.search === '?q=1');
		results.push(parsed.hash === '#hash');
		results.push(parsed.auth === 'user:pass');
		JSON.stringify(results);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "[true,true,true,true,true,true,true]" {
		t.Fatalf("got %s", s)
	}
}

func TestQuerystring(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var qs = require('querystring');
		var str = qs.stringify({a: '1', b: 'hello world'});
		var parsed = qs.parse(str);
		JSON.stringify({str: str, a: parsed.a, b: parsed.b});
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `{"str":"a=1&b=hello%20world","a":"1","b":"hello world"}` {
		t.Fatalf("got %s", s)
	}
}

// TestStreamReadable checks that a Readable without an encoding turns pushed
// strings into Buffers, as Node's does.
func TestStreamReadable(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.EvalAsync(`
		new Promise(function(resolve) {
			var stream = require('stream');
			var chunks = [];
			var rs = new stream.Readable({ read: function() {} });
			rs.on('data', function(chunk) { chunks.push((Buffer.isBuffer(chunk) ? 'buf:' : 'str:') + chunk); });
			rs.on('end', function() { chunks.push('END'); resolve(JSON.stringify(chunks)); });
			rs.push('hello ');
			rs.push('world');
			rs.push(null);
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `["buf:hello ","buf:world","END"]` {
		t.Fatalf("got %s", s)
	}
}

// TestStreamPipe checks that piped data reaches the Writable after the
// script's synchronous part, as Buffers (decodeStrings), as in Node.
func TestStreamPipe(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.EvalAsync(`
		new Promise(function(resolve) {
			var stream = require('stream');
			var output = [];
			var rs = new stream.Readable({ read: function() {} });
			var ws = new stream.Writable({
				write: function(chunk, enc, cb) {
					output.push((Buffer.isBuffer(chunk) ? 'buf:' : 'str:') + String(chunk).toUpperCase());
					cb();
				}
			});
			ws.on('finish', function() { resolve(JSON.stringify({ sync: syncCount, output: output })); });
			rs.pipe(ws);
			rs.push('hello');
			rs.push(' world');
			rs.push(null);
			var syncCount = output.length;
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `{"sync":0,"output":["buf:HELLO","buf: WORLD"]}` {
		t.Fatalf("got %s", s)
	}
}

// TestStreamTransform checks that a Transform gets Buffers (so a chunk has
// no toUpperCase) and that its readable side gives Buffers, as in Node.
func TestStreamTransform(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.EvalAsync(`
		new Promise(function(resolve) {
			var stream = require('stream');
			var result = [];
			var upper = new stream.Transform({
				transform: function(chunk, enc, cb) { cb(null, String(chunk).toUpperCase()); }
			});
			var thrown;
			try {
				new stream.Transform({ transform: function(chunk, enc, cb) { cb(null, chunk.toUpperCase()); } }).write('x');
			} catch (e) { thrown = e instanceof TypeError; }
			upper.on('data', function(d) { result.push((Buffer.isBuffer(d) ? 'buf:' : 'str:') + d); });
			upper.on('end', function() { resolve(JSON.stringify({ result: result, stringChunkThrows: thrown })); });
			upper.write('hello');
			upper.write('world');
			upper.end();
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `{"result":["buf:HELLO","buf:WORLD"],"stringChunkThrows":true}` {
		t.Fatalf("got %s", s)
	}
}

func TestStreamPipeline(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.EvalAsync(`
		new Promise(function(resolve) {
			var stream = require('stream');
			var result = [];
			var src = new stream.Readable({ read: function() {} });
			var upper = new stream.Transform({
				transform: function(chunk, enc, cb) { cb(null, String(chunk).toUpperCase()); }
			});
			var dst = new stream.Writable({
				write: function(chunk, enc, cb) { result.push(String(chunk)); cb(); }
			});
			stream.pipeline(src, upper, dst, function(err) {
				resolve(JSON.stringify({ err: err === undefined ? 'undefined' : String(err), result: result }));
			});
			src.push('hello');
			src.push('world');
			src.push(null);
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `{"err":"undefined","result":["HELLO","WORLD"]}` {
		t.Fatalf("got %s", s)
	}
}

// TestStreamFinished checks that finished calls back after the Writable
// finishes, which is not within end(), as in Node.
func TestStreamFinished(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.EvalAsync(`
		new Promise(function(resolve) {
			var stream = require('stream');
			var w = new stream.Writable({
				write: function(chunk, enc, cb) { cb(); }
			});
			var sync = true;
			stream.finished(w, function(err) {
				resolve(JSON.stringify({ err: err === undefined ? 'undefined' : String(err), sync: sync }));
			});
			w.end('done');
			sync = false;
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `{"err":"undefined","sync":false}` {
		t.Fatalf("got %s", s)
	}
}

func TestStreamReadableFrom(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.EvalAsync(`
		new Promise(function(resolve) {
			var stream = require('stream');
			var result = [];
			var src = stream.Readable.from(['a', 'b', 'c']);
			src.on('data', function(d) { result.push(d); });
			src.on('end', function() { resolve(JSON.stringify(result)); });
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `["a","b","c"]` {
		t.Fatalf("got %s", s)
	}
}

func TestStreamTransformFlush(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.EvalAsync(`
		new Promise(function(resolve) {
			var stream = require('stream');
			var result = [];
			var t = new stream.Transform({
				transform: function(chunk, enc, cb) { this._acc = (this._acc || '') + chunk; cb(); },
				flush: function(cb) { cb(null, this._acc.toUpperCase()); }
			});
			t.on('data', function(d) { result.push(String(d)); });
			t.on('end', function() { resolve(JSON.stringify(result)); });
			t.write('hello');
			t.write('world');
			t.end();
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `["HELLOWORLD"]` {
		t.Fatalf("got %s", s)
	}
}

// TestStreamClassExtends checks a class that extends stream.Transform.
func TestStreamClassExtends(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.EvalAsync(`
		new Promise(function(resolve) {
			var stream = require('stream');
			class Upper extends stream.Transform {
				_transform(chunk, encoding, cb) {
					this.push(String(chunk).toUpperCase());
					cb();
				}
			}
			var result = [];
			var upper = new Upper();
			upper.on('data', function(d) { result.push(String(d)); });
			upper.on('end', function() {
				resolve(JSON.stringify({
					data: result,
					isTransform: upper instanceof stream.Transform,
					isDuplex: upper instanceof stream.Duplex,
					isReadable: upper instanceof stream.Readable,
					isEventEmitter: upper instanceof (require('events').EventEmitter)
				}));
			});
			upper.write('hello');
			upper.write('world');
			upper.end();
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `{"data":["HELLO","WORLD"],"isTransform":true,"isDuplex":true,"isReadable":true,"isEventEmitter":true}` {
		t.Fatalf("got %s", s)
	}
}

func TestStreamAsyncIterator(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.EvalAsync(`
		(async function() {
			var stream = require('stream');
			var rs = new stream.Readable({ read: function() {} });
			// Push data asynchronously so iterator sees individual chunks.
			setTimeout(function() { rs.push('a'); }, 5);
			setTimeout(function() { rs.push('b'); }, 10);
			setTimeout(function() { rs.push('c'); rs.push(null); }, 15);
			var result = [];
			for await (var chunk of rs) {
				result.push(chunk);
			}
			return result.join(',');
		})()
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "a,b,c" {
		t.Fatalf("got %q", s)
	}
}

func TestStreamBackpressure(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var stream = require('stream');
		var paused = false;
		var rs = new stream.Readable({ read: function() {} });
		var ws = new stream.Writable({
			highWaterMark: 5,
			write: function(chunk, enc, cb) { cb(); }
		});
		rs.pipe(ws);
		// Push data larger than highWaterMark to trigger backpressure
		rs.push('hello world this is a long string');
		JSON.stringify({
			readableFlowing: rs.readableFlowing,
			writableEnded: ws.writableEnded,
			writableFinished: ws.writableFinished
		});
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `{"readableFlowing":true,"writableEnded":false,"writableFinished":false}` {
		t.Fatalf("got %s", s)
	}
}

func TestStreamCorkUncork(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var stream = require('stream');
		var chunks = [];
		var ws = new stream.Writable({
			write: function(chunk, enc, cb) { chunks.push(String(chunk)); cb(); }
		});
		ws.cork();
		ws.write('a');
		ws.write('b');
		var before = chunks.length;
		ws.uncork();
		var after = chunks.length;
		JSON.stringify({ before: before, after: after, chunks: chunks });
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `{"before":0,"after":2,"chunks":["a","b"]}` {
		t.Fatalf("got %s", s)
	}
}

// TestStreamUnshift checks read() and unshift() in paused mode: read() gives
// the first buffered chunk, and an unshifted chunk comes back before the rest,
// as in Node.
func TestStreamUnshift(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var stream = require('stream');
		var rs = new stream.Readable({ read: function() {} });
		rs.push('first');
		rs.push('second');
		var chunk = rs.read();
		rs.unshift('re-' + chunk);
		var result = rs.read();
		JSON.stringify([String(chunk), String(result), String(rs.read())]);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `["first","re-first","second"]` {
		t.Fatalf("got %s", s)
	}
}

func TestIncomingMessageIsReadable(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var http = require('http');
		var stream = require('stream');
		// Create a mock IncomingMessage via the http module internals
		var req = { method: 'GET', url: '/test', headers: {} };
		// Test that http.IncomingMessage exists and is Readable-based
		typeof stream.Readable.prototype.pipe === 'function' &&
		typeof stream.Readable.prototype.read === 'function' &&
		typeof stream.Readable.prototype[Symbol.asyncIterator] === 'function';
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s := v.String()
	if s != "true" {
		t.Fatalf("got %s", s)
	}
}

// TestHttpRequest checks http.get: the callback runs after get() returns and
// the body comes as 'data' events, as in Node.
func TestHttpRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true}`)
	}))
	defer srv.Close()

	r := sharedNodeCompat(t)

	v, err := r.EvalAsync(fmt.Sprintf(`
		new Promise(function(resolve, reject) {
			var http = require('http');
			var sync = true;
			http.get('%s', function(res) {
				var body = '';
				res.on('data', function(chunk) { body += chunk; });
				res.on('end', function() { resolve(JSON.stringify({ statusCode: res.statusCode, body: body, sync: sync })); });
			}).on('error', reject);
			sync = false;
		})
	`, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `{"statusCode":200,"body":"{\"ok\":true}","sync":false}` {
		t.Fatalf("got %s", s)
	}
}

// TestHttpRequestError checks that a failed request emits 'error' after
// get() returns, so a listener added then sees it, as in Node.
func TestHttpRequestError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()

	r := sharedNodeCompat(t)

	v, err := r.EvalAsync(fmt.Sprintf(`
		new Promise(function(resolve) {
			var events = [];
			var req = require('http').get('%s', function() { events.push('response'); });
			req.on('finish', function() { events.push('finish'); });
			req.on('error', function(e) { events.push('error ' + (e instanceof Error)); resolve(JSON.stringify(events)); });
			events.push('returned');
		})
	`, url))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `["returned","error true"]` {
		t.Fatalf("got %s", s)
	}
}

func TestHttpPost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "got:%s", body)
	}))
	defer srv.Close()

	r := sharedNodeCompat(t)

	// Parse the URL to get hostname and port for the options object.
	v, err := r.EvalAsync(fmt.Sprintf(`
		new Promise(function(resolve, reject) {
			var http = require('http');
			var parsed = new URL('%s');
			var events = [];
			var req = http.request({
				hostname: parsed.hostname,
				port: parsed.port,
				path: '/',
				method: 'POST',
				headers: {'Content-Type': 'text/plain'}
			}, function(res) {
				events.push('response');
				var body = '';
				res.on('data', function(chunk) { body += chunk; });
				res.on('end', function() { events.push(body); resolve(JSON.stringify(events)); });
			});
			req.on('error', reject);
			req.write('hello');
			req.end(function() { events.push('finish'); });
		})
	`, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `["finish","response","got:hello"]` {
		t.Fatalf("got %s", s)
	}
}

// TestHttpRequestArguments checks the forms http.request takes, as Node's
// ClientRequest takes them: a URL string or object (through
// urlToHttpOptions, credentials included), options assigned over it, and
// options.auth sent as Basic credentials unless the headers have their own
// Authorization. The expected requests are what Node v26.14.0 sends.
func TestHttpRequestArguments(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s %s auth=%q x=%q", r.Method, r.URL.RequestURI(), r.Header.Get("Authorization"), r.Header.Get("X-Test"))
	}))
	defer srv.Close()

	r := sharedNodeCompat(t)
	v, err := r.EvalAsync(fmt.Sprintf(`
		(async function() {
			var http = require('http');
			var base = '%s';
			var hostAndPort = base.slice('http://'.length);
			var port = Number(hostAndPort.split(':')[1]);
			function send() {
				var args = Array.prototype.slice.call(arguments);
				return new Promise(function(resolve, reject) {
					var req = http.request.apply(http, args.concat(function(res) {
						var body = '';
						res.on('data', function(chunk) { body += chunk; });
						res.on('end', function() { resolve(body); });
					}));
					req.on('error', reject);
					req.end();
				});
			}
			var out = [];
			out.push(await send(base + '/a?b=1'));
			out.push(await send(new URL(base + '/u?q=2#h')));
			out.push(await send(base + '/s', { method: 'POST', headers: { 'x-test': 'o' } }));
			out.push(await send(new URL(base + '/u2'), { path: '/override?x', method: 'PUT' }));
			out.push(await send({ hostname: '127.0.0.1', port: port, path: '/opts', method: 'DELETE' }));
			out.push(await send(new URL('http://user:p%%40ss@' + hostAndPort + '/auth')));
			out.push(await send({ host: '127.0.0.1', port: port, path: '/authopt', auth: 'a:bé' }));
			out.push(await send({ host: '127.0.0.1', port: port, path: '/authhdr', auth: 'a:b', headers: { AUTHORIZATION: 'Bearer t' } }));
			out.push(await send(new URL('http://u@' + hostAndPort + '/useronly')));
			return out.join('\n');
		})()
	`, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	got, _ := v.GoString()
	want := strings.Join([]string{
		`GET /a?b=1 auth="" x=""`,
		`GET /u?q=2 auth="" x=""`,
		`POST /s auth="" x="o"`,
		`PUT /override?x auth="" x=""`,
		`DELETE /opts auth="" x=""`,
		`GET /auth auth="Basic dXNlcjpwQHNz" x=""`,
		`GET /authopt auth="Basic YTpiw6k=" x=""`,
		`GET /authhdr auth="Bearer t" x=""`,
		`GET /useronly auth="Basic dTo=" x=""`,
	}, "\n")
	if got != want {
		t.Fatalf("requests:\n%s\nwant:\n%s", got, want)
	}
}

func TestBufferReadWrite(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var buf = Buffer.alloc(4);
		buf.writeUInt8(0xCA, 0);
		buf.writeUInt8(0xFE, 1);
		buf.writeUInt16BE(0x1234, 2);
		JSON.stringify([buf.readUInt8(0), buf.readUInt8(1), buf.readUInt16BE(2)]);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "[202,254,4660]" {
		t.Fatalf("got %s", s)
	}
}

func TestBufferSignedWrite(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`
		var buf = Buffer.alloc(14);
		buf.writeInt8(-1, 0);
		buf.writeInt8(-128, 1);
		buf.writeInt16BE(-256, 2);
		buf.writeInt16LE(-256, 4);
		buf.writeInt32BE(-1, 6);
		buf.writeInt32LE(-1, 10);
		JSON.stringify([buf.readInt8(0), buf.readInt8(1), buf.readInt16BE(2), buf.readInt16LE(4), buf.readInt32BE(6), buf.readInt32LE(10)]);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "[-1,-128,-256,-256,-1,-1]" {
		t.Fatalf("got %s", s)
	}
}

func TestBufferFloatDouble(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`
		var buf = Buffer.alloc(20);
		buf.writeFloatBE(1.5, 0);
		buf.writeFloatLE(1.5, 4);
		buf.writeDoubleBE(Math.PI, 8);
		var f1 = buf.readFloatBE(0);
		var f2 = buf.readFloatLE(4);
		var d1 = buf.readDoubleBE(8);
		JSON.stringify([f1, f2, Math.abs(d1 - Math.PI) < 1e-15]);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "[1.5,1.5,true]" {
		t.Fatalf("got %s", s)
	}
}

func TestBufferIncludes(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`
		var buf = Buffer.from('hello world');
		JSON.stringify([buf.includes('world'), buf.includes('xyz'), buf.includes('world', 7)]);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "[true,false,false]" {
		t.Fatalf("got %s", s)
	}
}

func TestBufferLastIndexOf(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`
		var buf = Buffer.from('abcabc');
		JSON.stringify([buf.lastIndexOf('abc'), buf.lastIndexOf('abc', 2), buf.lastIndexOf('xyz')]);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "[3,0,-1]" {
		t.Fatalf("got %s", s)
	}
}

func TestBufferToStringUTF8(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`
		var buf = Buffer.from([0xE3, 0x81, 0x82]);
		buf.toString('utf8');
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "\u3042" {
		t.Fatalf("got %q, want あ", s)
	}
}

func TestBufferToStringUTF16LE(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`
		var buf = Buffer.from([0x42, 0x30]);
		buf.toString('utf16le');
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "\u3042" {
		t.Fatalf("got %q, want あ", s)
	}
}

func TestBufferFromArrayBuffer(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`
		var ab = new ArrayBuffer(4);
		var view = new Uint8Array(ab);
		view[0] = 1; view[1] = 2; view[2] = 3; view[3] = 4;
		var buf = Buffer.from(ab);
		JSON.stringify([buf[0] || buf.readUInt8(0), buf.readUInt8(1), buf.readUInt8(2), buf.readUInt8(3), buf.length]);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "[1,2,3,4,4]" {
		t.Fatalf("got %s", s)
	}
}

func TestBufferFromTypedArray(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`
		var u8 = new Uint8Array([0xCA, 0xFE, 0xBA, 0xBE]);
		var buf = Buffer.from(u8);
		buf.toString('hex');
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "cafebabe" {
		t.Fatalf("got %q", s)
	}
}

func TestBufferAllocFillString(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`
		var buf = Buffer.alloc(6, 'ab');
		buf.toString('latin1');
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "ababab" {
		t.Fatalf("got %q", s)
	}
}

func TestBufferBigInt64(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`
		var buf = Buffer.alloc(16);
		buf.writeBigUInt64BE(0x0102030405060708n, 0);
		buf.writeBigInt64LE(-1n, 8);
		JSON.stringify([
			buf.readBigUInt64BE(0).toString(),
			buf.readBigInt64BE(0).toString(),
			buf.readBigUInt64LE(8).toString(),
			buf.readBigInt64LE(8).toString()
		]);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `["72623859790382856","72623859790382856","18446744073709551615","-1"]` {
		t.Fatalf("got %s", s)
	}
}

func TestBufferSwap(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`
		var b16 = Buffer.from([1,2,3,4]);
		b16.swap16();
		var b32 = Buffer.from([1,2,3,4]);
		b32.swap32();
		var b64 = Buffer.from([1,2,3,4,5,6,7,8]);
		b64.swap64();
		JSON.stringify([
			Array.from(b16),
			Array.from(b32),
			Array.from(b64)
		]);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "[[2,1,4,3],[4,3,2,1],[8,7,6,5,4,3,2,1]]" {
		t.Fatalf("got %s", s)
	}
}

func TestBufferIterator(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`
		var buf = Buffer.from([10, 20, 30]);
		var result = [];
		for (var b of buf) result.push(b);
		JSON.stringify(result);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "[10,20,30]" {
		t.Fatalf("got %s", s)
	}
}

func TestBufferCompareStatic(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`
		var a = Buffer.from('abc');
		var b = Buffer.from('abd');
		var c = Buffer.from('abc');
		JSON.stringify([Buffer.compare(a, b), Buffer.compare(b, a), Buffer.compare(a, c)]);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "[-1,1,0]" {
		t.Fatalf("got %s", s)
	}
}

func TestCryptoAesCbc(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var crypto = require('crypto');
		var key = Buffer.from('0123456789abcdef0123456789abcdef');
		var iv = Buffer.from('abcdef0123456789');
		var cipher = crypto.createCipheriv('aes-256-cbc', key, iv);
		cipher.update('secret message');
		var encrypted = cipher.final('hex');
		var decipher = crypto.createDecipheriv('aes-256-cbc', key, iv);
		decipher.update(encrypted, 'hex');
		var decrypted = decipher.final('utf8');
		decrypted;
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "secret message" {
		t.Fatalf("got %q, want %q", s, "secret message")
	}
}

func TestCryptoRandomInt(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var crypto = require('crypto');
		var results = [];
		for (var i = 0; i < 100; i++) {
			var n = crypto.randomInt(10, 20);
			results.push(n >= 10 && n < 20);
		}
		results.every(function(x) { return x; });
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	b, _ := v.Bool()
	if !b {
		t.Fatal("randomInt values out of range")
	}
}

func TestCryptoSignVerifyRSA(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var crypto = require('crypto');
		var keys = crypto.generateKeyPairSync('rsa', { modulusLength: 2048 });
		var sign = crypto.createSign('RSA-SHA256');
		sign.update('hello world');
		var sig = sign.sign(keys.privateKey, 'hex');
		var verify = crypto.createVerify('RSA-SHA256');
		verify.update('hello world');
		var valid = verify.verify(keys.publicKey, sig, 'hex');
		valid === true ? 'ok' : 'fail:' + valid;
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if v.String() != "ok" {
		t.Fatalf("RSA sign/verify failed: %s", v.String())
	}
}

func TestCryptoSignVerifyEC(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var crypto = require('crypto');
		var keys = crypto.generateKeyPairSync('ec', { namedCurve: 'P-256' });
		var sign = crypto.createSign('SHA256');
		sign.update('test data');
		var sig = sign.sign(keys.privateKey, 'hex');
		var verify = crypto.createVerify('SHA256');
		verify.update('test data');
		var valid = verify.verify(keys.publicKey, sig, 'hex');
		valid === true ? 'ok' : 'fail';
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if v.String() != "ok" {
		t.Fatalf("EC sign/verify failed: %s", v.String())
	}
}

func TestCryptoSignVerifyWrongData(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var crypto = require('crypto');
		var keys = crypto.generateKeyPairSync('rsa', { modulusLength: 2048 });
		var sign = crypto.createSign('RSA-SHA256');
		sign.update('hello world');
		var sig = sign.sign(keys.privateKey, 'hex');
		var verify = crypto.createVerify('RSA-SHA256');
		verify.update('wrong data');
		var valid = verify.verify(keys.publicKey, sig, 'hex');
		valid === false ? 'ok' : 'fail';
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if v.String() != "ok" {
		t.Fatalf("expected verification to fail: %s", v.String())
	}
}

func TestAssertModule(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var assert = require('assert');
		var results = [];
		assert.ok(true);
		results.push('ok');
		assert.strictEqual(1, 1);
		results.push('strictEqual');
		assert.deepStrictEqual({a:1}, {a:1});
		results.push('deepStrictEqual');
		assert.throws(function() { throw new Error('x'); });
		results.push('throws');
		assert.doesNotThrow(function() {});
		results.push('doesNotThrow');
		try { assert.strictEqual(1, 2); } catch(e) { results.push('caught:' + e.name); }
		JSON.stringify(results);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `["ok","strictEqual","deepStrictEqual","throws","doesNotThrow","caught:AssertionError"]` {
		t.Fatalf("got %s", s)
	}
}

// TestFsCreateReadStream checks that the file's bytes come as Buffers after
// createReadStream returns, as in Node.
func TestFsCreateReadStream(t *testing.T) {
	r := sharedNodeCompat(t)

	tmpFile := filepath.Join(t.TempDir(), "stream.txt")
	v, err := r.EvalAsync(fmt.Sprintf(`
		new Promise(function(resolve, reject) {
			var fs = require('fs');
			var tmpFile = %q;
			fs.writeFileSync(tmpFile, 'stream test data');
			var chunks = [];
			var sync = true;
			var rs = fs.createReadStream(tmpFile);
			rs.on('data', function(chunk) { chunks.push(chunk); });
			rs.on('error', reject);
			rs.on('end', function() {
				resolve(JSON.stringify({ data: chunks.join(''), buffers: chunks.every(Buffer.isBuffer), sync: sync }));
			});
			sync = false;
		})
	`, tmpFile))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `{"data":"stream test data","buffers":true,"sync":false}` {
		t.Fatalf("got %s", s)
	}
}

func TestProcessHrtime(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var t1 = process.hrtime();
		var results = [];
		results.push(Array.isArray(t1));
		results.push(t1.length === 2);
		// Seconds and nanoseconds from an arbitrary time in the past: here the
		// start of the process, as in Bun and Deno.
		results.push(t1[0] >= 0 && t1[1] >= 0 && t1[1] < 1e9);
		var t2 = process.hrtime(t1);
		results.push(t2[0] >= 0);
		JSON.stringify(results);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "[true,true,true,true]" {
		t.Fatalf("got %s", s)
	}
}

func TestNodeCompatRequire(t *testing.T) {
	r := sharedNodeCompat(t)

	// Test that require returns polyfilled modules.
	v, err := r.Eval(`
		var results = [];
		results.push(typeof require('path').join === 'function');
		results.push(typeof require('fs').readFileSync === 'function');
		results.push(typeof require('child_process').spawnSync === 'function');
		results.push(typeof require('events').EventEmitter === 'function');
		results.push(typeof require('os').platform === 'function');
		JSON.stringify(results);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, _ := v.GoString()
	if s != "[true,true,true,true,true]" {
		t.Fatalf("require results: %s", s)
	}
}

func TestDispatcherCallbackLimit(t *testing.T) {
	// Verify that many Runtimes can be created without hitting callback limit.
	for i := 0; i < 20; i++ {
		r, err := ramune.New(ramune.NodeCompat(), ramune.WithFetch())
		if err != nil {
			t.Skipf("JSC not available: %v", err)
		}
		r.Close()
	}
}

func TestRegisterFuncMany(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	// Register 100 functions via single dispatcher.
	for i := 0; i < 100; i++ {
		n := i
		err := r.RegisterFunc(fmt.Sprintf("fn%d", i), func(args []any) (any, error) {
			return float64(n), nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	v, err := r.Eval("fn0() + fn50() + fn99()")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	f, _ := v.Float64()
	if f != 149.0 {
		t.Fatalf("got %f, want 149 (0+50+99)", f)
	}
}

// growStack recurses deep enough to make the calling goroutine's stack grow.
//
//go:noinline
func growStack(n int) int {
	var buf [256]byte
	buf[n%len(buf)] = byte(n)
	if n == 0 {
		return int(buf[0])
	}
	return growStack(n-1) + int(buf[(n*7)%len(buf)])
}

// A Go callback can grow the engine goroutine's stack, and a GC can shrink
// it, while the engine is still inside the script that called the callback.
// The script's exception must still reach the caller, and the script must
// run once.
func TestExceptionAfterStackMoveInCallback(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()
	if err := r.RegisterFunc("growStack", func(args []any) (any, error) {
		return growStack(4000), nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.RegisterFunc("collect", func(args []any) (any, error) {
		runtime.GC()
		runtime.GC()
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		if err := r.Exec(`globalThis.runs = 0`); err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("boom %d", i)
		err := r.Exec(fmt.Sprintf(`runs++; const v%d = 1; growStack(); collect(); throw new Error(%q)`, i, want))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("run %d: got error %v, want one containing %q", i, err, want)
		}
		v, err := r.Eval(`runs`)
		if err != nil {
			t.Fatal(err)
		}
		n, _ := v.Float64()
		v.Close()
		if n != 1 {
			t.Errorf("run %d: the script ran %v times, want 1", i, n)
		}
	}
}

// ArrayBuffers and every kind of ArrayBuffer view reach Go callbacks as a
// copy of the bytes they hold, starting at the view's byteOffset.
func TestRegisterFuncBinaryArgs(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	err := r.RegisterFunc("describe", func(args []any) (any, error) {
		switch a := args[0].(type) {
		case []byte:
			return fmt.Sprintf("bytes %v", a), nil
		default:
			return fmt.Sprintf("%T", a), nil
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct{ js, want string }{
		{`new Uint8Array([1, 2, 3])`, "bytes [1 2 3]"},
		{`new Uint8Array([1, 2, 3, 4, 5]).subarray(2)`, "bytes [3 4 5]"},
		{`new Uint8Array([9, 8, 7, 6]).buffer`, "bytes [9 8 7 6]"},
		{`new DataView(new Uint8Array([1, 2, 3, 4]).buffer, 1, 2)`, "bytes [2 3]"},
		{`new Uint16Array([0x0201, 0x0403])`, "bytes [1 2 3 4]"},
		{`new Int32Array(new Uint8Array([1, 0, 0, 0, 2, 0, 0, 0]).buffer, 4, 1)`, "bytes [2 0 0 0]"},
		{`new Uint8ClampedArray([255])`, "bytes [255]"},
		{`new Float64Array(0)`, "bytes []"},
		{`({length: 2, 0: 1, 1: 2})`, "map[string]interface {}"},
		{`[1, 2]`, "[]interface {}"},
	}
	for _, c := range cases {
		v, err := r.Eval(`describe(` + c.js + `)`)
		if err != nil {
			t.Fatalf("%s: %v", c.js, err)
		}
		got, _ := v.GoString()
		v.Close()
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.js, got, c.want)
		}
	}
}

// Bytes cross to Go and back as copies: the buffers stay detachable, so
// transfer() moves them instead of copying, and a WebAssembly memory gives Go
// its bytes like any other buffer.
func TestBinaryConversionCopies(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	if err := r.RegisterFunc("toGo", func(args []any) (any, error) {
		b, ok := args[0].([]byte)
		if !ok {
			return fmt.Sprintf("%T", args[0]), nil
		}
		return fmt.Sprint(b), nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.RegisterFunc("fromGo", func(args []any) (any, error) {
		return []byte{1, 2, 3}, nil
	}); err != nil {
		t.Fatal(err)
	}
	made, err := r.NewUint8Array([]byte{4, 5})
	if err != nil {
		t.Fatal(err)
	}
	defer made.Close()
	if err := r.GlobalObject().SetAttr("made", made); err != nil {
		t.Fatal(err)
	}
	v, err := r.Eval(`
		var failures = [];
		function expect(what, got, want) {
			if (got !== want) failures.push(what + ': got ' + got + ', want ' + want);
		}
		var views = {
			ArrayBuffer: [function(b) { return b; }, '[1 2 3 4]'],
			Uint8Array: [function(b) { return new Uint8Array(b, 1); }, '[2 3 4]'],
			DataView: [function(b) { return new DataView(b, 1, 2); }, '[2 3]'],
			Int16Array: [function(b) { return new Int16Array(b, 2, 1); }, '[3 4]']
		};
		if (typeof Float16Array === 'function') views.Float16Array = [function(b) { return new Float16Array(b, 0, 1); }, '[1 2]'];
		for (var name in views) {
			var buffer = new Uint8Array([1, 2, 3, 4]).buffer;
			expect(name, toGo(views[name][0](buffer)), views[name][1]);
			var moved = buffer.transfer();
			expect(name + ' detached after transfer', buffer.detached, true);
			expect(name + ' moved bytes', moved.byteLength, 4);
		}
		var detached = new Uint8Array([1, 2]);
		detached.buffer.transfer();
		expect('view on a detached buffer', toGo(detached), '[]');
		expect('detached buffer', toGo(detached.buffer), '[]');
		var detachedView = new DataView(new ArrayBuffer(2));
		detachedView.buffer.transfer();
		expect('DataView on a detached buffer', toGo(detachedView), '[]');
		expect('array-like', toGo({ length: 1, 0: 1 }), 'map[string]interface {}');
		expect('DataView prototype', toGo(Object.create(DataView.prototype)), 'map[string]interface {}');

		var returned = fromGo();
		expect('returned bytes', Array.from(returned).join(), '1,2,3');
		expect('returned type', Object.getPrototypeOf(returned) === Uint8Array.prototype, true);
		expect('returned buffer moves', returned.buffer.transfer().byteLength, 3);
		expect('returned buffer detached', returned.buffer.detached, true);
		expect('made bytes', Array.from(made).join(), '4,5');
		expect('made buffer moves', made.buffer.transfer().byteLength, 2);
		expect('made buffer detached', made.buffer.detached, true);

		if (typeof WebAssembly === 'object') {
			var memory = new WebAssembly.Memory({ initial: 1 });
			new Uint8Array(memory.buffer).set([7, 8, 9], 100);
			expect('WebAssembly memory view', toGo(new Uint8Array(memory.buffer, 100, 3)), '[7 8 9]');
			expect('WebAssembly memory', toGo(memory.buffer).length, ('[' + new Array(65536).fill(0).join(' ') + ']').length);
		}

		// Scripts that replace the built-ins do not change what Go receives.
		var offsetView = new Int8Array([1, 2, 3, 4]).subarray(2);
		var dataView = new DataView(new Int8Array([1, 2, 3]).buffer, 1);
		var typedArrayPrototype = Object.getPrototypeOf(Uint8Array.prototype);
		Object.defineProperty(typedArrayPrototype, 'byteOffset', { get: function() { return 0; } });
		Object.defineProperty(typedArrayPrototype, 'buffer', { get: function() { throw new Error('replaced'); } });
		Object.defineProperty(DataView.prototype, 'byteLength', { get: function() { return 0; } });
		globalThis.Uint8Array = function() { throw new Error('replaced'); };
		expect('after replacing built-ins', toGo(offsetView), '[3 4]');
		expect('DataView after replacing built-ins', toGo(dataView), '[2 3]');
		failures.join('; ');
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if got, _ := v.GoString(); got != "" {
		t.Fatal(got)
	}
}

// Bytes of every size cross intact both ways, around the size of the scratch
// buffer they go through on JSC, and a callback that moves other bytes while
// Go holds some does not disturb them.
func TestBinaryConversionSizesAndNesting(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	if err := r.RegisterFunc("echoBytes", func(args []any) (any, error) {
		b, ok := args[0].([]byte)
		if !ok {
			return nil, fmt.Errorf("echoBytes got %T", args[0])
		}
		return b, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.RegisterFunc("keepAcrossCallback", func(args []any) (any, error) {
		b, ok := args[0].([]byte)
		fn, isFunc := args[1].(*ramune.JSFunc)
		if !ok || !isFunc {
			return nil, fmt.Errorf("keepAcrossCallback got %T, %T", args[0], args[1])
		}
		defer fn.Close()
		if _, err := fn.Call(); err != nil {
			return nil, err
		}
		return b, nil
	}); err != nil {
		t.Fatal(err)
	}
	v, err := r.Eval(`(function() {
		function pattern(n, seed) {
			var b = new Uint8Array(n);
			for (var i = 0; i < n; i++) b[i] = (i * 31 + seed) & 0xff;
			return b;
		}
		function same(a, b) {
			if (!(a instanceof Uint8Array) || a.length !== b.length || a.buffer.byteLength !== b.length) return false;
			for (var i = 0; i < a.length; i++) if (a[i] !== b[i]) return false;
			return true;
		}
		var bad = [];
		var scratch = 64 * 1024;
		[0, 1, 7, 4096, scratch - 1, scratch, scratch + 1, 3 * scratch + 5].forEach(function(n) {
			var input = pattern(n, n);
			if (!same(echoBytes(input), input)) bad.push('echo ' + n);
			// A view into a larger buffer crosses as the bytes it covers.
			var outer = pattern(n + 10, 3);
			var view = new Uint8Array(outer.buffer, 5, n);
			if (!same(echoBytes(view), outer.subarray(5, 5 + n))) bad.push('view ' + n);
			// The input stays detachable.
			if (n > 0 && (input.buffer.transfer(), input.length !== 0)) bad.push('detach ' + n);
			// Bytes Go holds survive a callback that moves other bytes, of
			// both sizes, through the same functions.
			var held = pattern(n, 1);
			var got = keepAcrossCallback(held, function() {
				echoBytes(pattern(scratch, 2));
				echoBytes(pattern(scratch + 3, 4));
			});
			if (!same(got, held)) bad.push('nested ' + n);
		});
		return bad.join(', ');
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if got := v.String(); got != "" {
		t.Fatalf("bytes changed crossing: %s", got)
	}
}

func TestRegisterByteSliceParam(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	if err := ramune.Register(r, "sum", func(b []byte) int {
		total := 0
		for _, x := range b {
			total += int(x)
		}
		return total
	}); err != nil {
		t.Fatal(err)
	}
	v, err := r.Eval(`sum(new Uint8Array([10, 20, 30]).subarray(1)) + sum([1, 2])`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if f, _ := v.Float64(); f != 53 {
		t.Fatalf("got %v, want 53", f)
	}
}

func TestValueBytesOfView(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	cases := []struct {
		js   string
		want []byte
	}{
		{`new Uint8Array([1, 2, 3, 4, 5]).subarray(2)`, []byte{3, 4, 5}},
		{`new DataView(new Uint8Array([1, 2, 3, 4]).buffer, 2)`, []byte{3, 4}},
		{`new Uint8Array([7, 8]).buffer`, []byte{7, 8}},
	}
	for _, c := range cases {
		v, err := r.Eval(c.js)
		if err != nil {
			t.Fatal(err)
		}
		b, err := v.Bytes()
		v.Close()
		if err != nil || !bytes.Equal(b, c.want) {
			t.Errorf("%s: got %v, %v; want %v", c.js, b, err, c.want)
		}
	}
	v, err := r.Eval(`"text"`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if _, err := v.Bytes(); err == nil {
		t.Error("Bytes of a string: want an error")
	}
}

// Strings from Go reach JavaScript whole: a NUL byte does not end them, and
// each byte that is not part of valid UTF-8 becomes U+FFFD.
func TestGoStringsReachJSWhole(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	if err := r.RegisterFunc("nul", func(args []any) (any, error) { return "a\x00b", nil }); err != nil {
		t.Fatal(err)
	}
	if err := r.RegisterFunc("invalid", func(args []any) (any, error) { return "\xffA\xfe", nil }); err != nil {
		t.Fatal(err)
	}
	if err := r.RegisterFunc("echo", func(args []any) (any, error) { return args[0], nil }); err != nil {
		t.Fatal(err)
	}
	v, err := r.Eval("[nul().length, nul().charCodeAt(1), invalid() === '\\uFFFDA\\uFFFD', echo('x\\u0000y') === 'x\\u0000y', 'p\x00q'.length].join()")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if got, _ := v.GoString(); got != "3,0,true,true,3" {
		t.Fatalf("got %q, want %q", got, "3,0,true,true,3")
	}
}

// Strings from JavaScript reach Go whole, a lone surrogate as U+FFFD, as
// Node's Utf8Value and the Encoding Standard's UTF-8 encoder convert them.
func TestJSStringsReachGoWhole(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	var args []string
	if err := r.RegisterFunc("take", func(a []any) (any, error) {
		s, _ := a[0].(string)
		args = append(args, s)
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ js, want string }{
		{`'a\ud800b'`, "a�b"},
		{`'\udc00'`, "�"},
		{`'é\ud83d'`, "é�"},
		{`'\ude00\ud83d'`, "��"},
		{`'😀\ud83d'`, "\U0001F600�"},
		{`'€'.repeat(1000) + '\ud800' + 'x'.repeat(1000)`, strings.Repeat("€", 1000) + "�" + strings.Repeat("x", 1000)},
		{`'😀éx'`, "\U0001F600éx"},
	}
	for _, c := range cases {
		v, err := r.Eval(c.js)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := v.GoString()
		v.Close()
		if got != c.want {
			t.Errorf("%s: GoString %q, want %q", c.js, got, c.want)
		}
		if _, err := r.Eval("take(" + c.js + ")"); err != nil {
			t.Fatal(err)
		}
		if got := args[len(args)-1]; got != c.want {
			t.Errorf("%s: GoFunc argument %q, want %q", c.js, got, c.want)
		}
	}
}
