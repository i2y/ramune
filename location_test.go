package ramune_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/i2y/ramune"
)

// newLocatedRuntime returns a runtime made with WithLocation(href). It skips
// only when the engine itself is not available, so a WithLocation failure
// fails the test.
func newLocatedRuntime(t *testing.T, href string) *ramune.Runtime {
	t.Helper()
	newWebFetchRuntime(t).Close()
	r, err := ramune.New(ramune.NodeCompat(), ramune.WithFetch(), ramune.WithLocation(href))
	if err != nil {
		t.Fatalf("New with WithLocation(%q): %v", href, err)
	}
	return r
}

// WithLocation gives the global a WorkerLocation, as HTML defines it for
// workers: https://html.spec.whatwg.org/multipage/workers.html#worker-locations
func TestLocationIsAWorkerLocation(t *testing.T) {
	r := newLocatedRuntime(t, "HTTPS://user:pw@Example.COM:8443/app/../app/index.html?q=1#frag")
	defer r.Close()
	runWebFetchScript(t, r, `
		var href = 'https://user:pw@example.com:8443/app/index.html?q=1#frag';
		checkEq(location.href, href, 'href, the URL serialized');
		checkEq(location.origin, 'https://example.com:8443', 'origin');
		checkEq(location.protocol, 'https:', 'protocol');
		checkEq(location.host, 'example.com:8443', 'host');
		checkEq(location.hostname, 'example.com', 'hostname');
		checkEq(location.port, '8443', 'port');
		checkEq(location.pathname, '/app/index.html', 'pathname');
		checkEq(location.search, '?q=1', 'search');
		checkEq(location.hash, '#frag', 'hash');
		checkEq(String(location), href, 'the stringifier');
		checkEq(location.toString(), href, 'toString');
		checkEq(Object.prototype.toString.call(location), '[object WorkerLocation]', 'class string');
		checkEq(location, globalThis.location, 'the same object each time');
		check(location instanceof WorkerLocation, 'an instance of WorkerLocation');
		checkEq(Object.keys(location).length, 0, 'no own properties');
		checkEq(Object.keys(WorkerLocation.prototype).join(), 'href,origin,protocol,host,hostname,port,pathname,search,hash,toString', 'the members');

		var d = Object.getOwnPropertyDescriptor(globalThis, 'location');
		check(typeof d.get === 'function' && d.set === undefined && d.enumerable && d.configurable, 'location is a read-only attribute of the global');
		checkEq(d.get.name, 'get location', 'its getter name');
		checkEq(d.get.call(undefined), location, 'its getter with no this');
		checkThrows(TypeError, function() { d.get.call({}); }, 'its getter on another object');
		d = Object.getOwnPropertyDescriptor(globalThis, 'WorkerLocation');
		check(d.writable && !d.enumerable && d.configurable, 'WorkerLocation is an interface object');
		checkThrows(TypeError, function() { new WorkerLocation(); }, 'no constructor');
		checkThrows(TypeError, function() { WorkerLocation(); }, 'nor a call');
		d = Object.getOwnPropertyDescriptor(WorkerLocation, 'prototype');
		check(!d.writable && !d.enumerable && !d.configurable, 'the prototype property');
		d = Object.getOwnPropertyDescriptor(WorkerLocation.prototype, 'href');
		check(d.enumerable && d.configurable && d.set === undefined, 'href is a read-only attribute');
		checkEq(d.get.name, 'get href', 'its getter name');
		checkThrows(TypeError, function() { d.get.call({}); }, 'a getter on another object');
		checkThrows(TypeError, function() { new d.get(); }, 'getters are no constructors');
		checkThrows(TypeError, function() { WorkerLocation.prototype.toString.call({}); }, 'toString on another object');
		checkThrows(TypeError, function() { 'use strict'; location.href = 'https://other.example/'; }, 'href has no setter');
		checkThrows(TypeError, function() { 'use strict'; globalThis.location = null; }, 'nor has location');
		checkEq(location.href, href, 'unchanged');
	`)
}

// The location is the environment's creation URL: fetch() and Request
// resolve relative URLs against it, and its origin is the environment's.
func TestLocationIsTheCreationURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		fmt.Fprint(w, req.URL.RequestURI())
	}))
	defer srv.Close()
	r := newLocatedRuntime(t, srv.URL+"/app/index.html")
	defer r.Close()
	runWebFetchScript(t, r, fmt.Sprintf(`
		var origin = %q;
		checkEq(await (await fetch('data/item.json?v=1')).text(), '/app/data/item.json?v=1', 'fetch() of a relative URL');
		checkEq(await (await fetch('/root')).text(), '/root', 'of a path-absolute URL');
		checkEq(new Request('x?y').url, origin + '/app/x?y', 'Request');
		checkEq(Response.redirect('/next').headers.get('location'), origin + '/next', 'Response.redirect');

		var blobURL = URL.createObjectURL(new Blob(['hi']));
		checkEq(blobURL.slice(0, origin.length + 6), 'blob:' + origin + '/', 'a blob: URL names the origin');
		checkEq(new URL(blobURL).origin, origin, 'as its origin');
		checkEq(await (await fetch(blobURL)).text(), 'hi', 'and fetch() reads it');

		var messageOrigin = await new Promise(function(resolve) {
			var a = new BroadcastChannel('c'), b = new BroadcastChannel('c');
			b.onmessage = function(e) { a.close(); b.close(); resolve(e.origin); };
			a.postMessage('hi');
		});
		checkEq(messageOrigin, origin, 'the origin of BroadcastChannel messages');
	`, srv.URL))
}

// Without WithLocation the environment has no creation URL and an opaque
// origin, and a location a script defines does not give it one.
func TestLocationAbsent(t *testing.T) {
	r := newWebFetchRuntime(t)
	defer r.Close()
	runWebFetchScript(t, r, `
		checkEq(typeof location, 'undefined', 'no location');
		checkEq(typeof WorkerLocation, 'undefined', 'no WorkerLocation');
		checkEq(URL.createObjectURL(new Blob([])).slice(0, 10), 'blob:null/', 'an opaque origin');
		await checkRejects(TypeError, fetch('relative'), 'a relative URL has no base');
		checkThrows(TypeError, function() { new Request('relative'); }, 'nor has it in Request');
		globalThis.location = { href: 'https://example.com/' };
		checkThrows(TypeError, function() { new Request('relative'); }, 'nor from a location the script defines');
		checkEq(URL.createObjectURL(new Blob([])).slice(0, 10), 'blob:null/', 'whose origin does not count');
		delete globalThis.location;
	`)
}

// WithLocation takes an absolute http or https URL, and needs the web
// platform layer.
func TestLocationRejectsWhatIsNoHTTPURL(t *testing.T) {
	newWebFetchRuntime(t).Close()
	for _, href := range []string{"", "app/index.html", "//example.com/", "file:///tmp/app", "ws://example.com/", "data:text/plain,x", "https://exa mple.com/"} {
		if r, err := ramune.New(ramune.NodeCompat(), ramune.WithLocation(href)); err == nil {
			r.Close()
			t.Errorf("New with WithLocation(%q) succeeded", href)
		}
	}
	if r, err := ramune.New(ramune.WithLocation("https://example.com/")); err == nil {
		r.Close()
		t.Error("New with WithLocation and no web platform layer succeeded")
	}
	for _, opt := range []ramune.Option{ramune.NodeCompat(), ramune.WithWinterTC(), ramune.WithFetch()} {
		r, err := ramune.New(opt, ramune.WithLocation("http://localhost:8080/"))
		if err != nil {
			t.Fatalf("New with WithLocation and a web platform layer: %v", err)
		}
		if got := mustEvalString(t, r, "location.origin"); got != "http://localhost:8080" {
			t.Errorf("location.origin = %q", got)
		}
		r.Close()
	}
}
