package ramune_test

import (
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// url.pathToFileURL returns a URL whose path escapes the characters Node
// escapes, and url.fileURLToPath takes file URLs only, as in Node.
func TestURLFilePaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX paths")
	}
	rt := newRunFileRuntime(t)
	defer rt.Close()
	got := evalRunFileString(t, rt, `(() => {
	const { pathToFileURL, fileURLToPath } = require('url');
	const out = [];
	function attempt(f) {
		try {
			const v = f();
			out.push(v instanceof URL ? 'URL ' + v.href : v);
		} catch (e) {
			out.push(e.name + ' ' + e.code + ' ' + e.message);
		}
	}
	for (const p of ['/tmp/a b/c#d?e%f', '/tmp/x/', '/tmp/[x]^|~"q', '/tmp/\\back', '/tmp/ü/日本', '/tmp/tab\there', 'rel/path', '/tmp/x/../y']) {
		attempt(() => pathToFileURL(p));
	}
	for (const u of ['file:///tmp/a%20b', 'file:///tmp/a%2Fb', 'file://host/x', 'https://x/y', 'file:///tmp/%E6%97%A5',
		new URL('file:///tmp/q?x#y'), 5, { href: 'file:///tmp/z', protocol: 'file:', hostname: '', pathname: '/tmp/z' }]) {
		attempt(() => fileURLToPath(u));
	}
	return out.join('\n');
})()`)
	// process.cwd() is the directory getcwd(3) names (processdir.go):
	// os.Getwd would give $PWD, which may name it through a symbolic link.
	cwd, err := syscall.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"URL file:///tmp/a%20b/c%23d%3Fe%25f",
		"URL file:///tmp/x/",
		"URL file:///tmp/%5Bx%5D%5E%7C%7E%22q",
		"URL file:///tmp/%5Cback",
		"URL file:///tmp/%C3%BC/%E6%97%A5%E6%9C%AC",
		"URL file:///tmp/tab%09here",
		"URL file://" + cwd + "/rel/path",
		"URL file:///tmp/y",
		"/tmp/a b",
		"TypeError ERR_INVALID_FILE_URL_PATH File URL path must not include encoded / characters",
		`TypeError ERR_INVALID_FILE_URL_HOST File URL host must be "localhost" or empty on ` + runtime.GOOS,
		"TypeError ERR_INVALID_URL_SCHEME The URL must be of scheme file",
		"/tmp/日",
		"/tmp/q",
		`TypeError ERR_INVALID_ARG_TYPE The "path" argument must be of type string or an instance of URL. Received type number (5)`,
		"/tmp/z",
	}, "\n")
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}
