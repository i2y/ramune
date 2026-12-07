package ramune_test

import (
	"strings"
	"testing"

	"github.com/i2y/ramune"
)

func evalWebURLScript(t *testing.T, r *ramune.Runtime, script string) {
	t.Helper()
	v, err := r.Eval(script)
	if err != nil {
		t.Fatalf("%s: %v", script, err)
	}
	defer v.Close()
	if s := v.String(); s != "" {
		t.Fatalf("%s: %s", script, s)
	}
}

func webURLTestRuntime(t *testing.T, winter bool) *ramune.Runtime {
	t.Helper()
	var r *ramune.Runtime
	var err error
	if winter {
		r, err = ramune.New(ramune.WithWinterTC())
	} else {
		r, err = ramune.New(ramune.NodeCompat())
	}
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	return r
}

func TestWebURLConformance(t *testing.T) {
	r := webURLTestRuntime(t, false)
	defer r.Close()
	evalWebURLScript(t, r, `(function(){
		var u = new URL('../x?y=1#z', 'https://user:pass@example.com:8443/a/b?q=0');
		if (u.href !== 'https://user:pass@example.com:8443/x?y=1#z') return 'relative '+u.href;
		u = new URL('http://faß.ExAmPlE/');
		if (u.href !== 'http://xn--fa-hia.example/') return 'idna '+u.href;
		u = new URL('http://192.168.257/');
		if (u.hostname !== '192.168.1.1') return 'ipv4 '+u.hostname;
		u = new URL('http://[0:0:0:0:0:0:13.1.68.3]/');
		if (u.hostname !== '[::d01:4403]') return 'ipv6 '+u.hostname;
		u = new URL('non-special:cannot-be-a-base-url- x');
		if (u.pathname !== 'cannot-be-a-base-url- x') return 'opaque '+u.pathname;
		u = new URL('https://example.com/a/b?x=1#f');
		u.pathname = '../c';
		u.port = '443';
		u.search = '?q=1';
		u.hash = '#frag ment';
		if (u.href !== 'https://example.com/c?q=1#frag%20ment') return 'setters '+u.href;
		if (!URL.canParse('x', 'https://example.com/') || URL.canParse('x')) return 'canParse';
		if (URL.parse('x') !== null || URL.parse('x', 'https://example.com/').href !== 'https://example.com/x') return 'parse';
		return '';
	})()`)
}

func TestWebURLSearchParamsConformance(t *testing.T) {
	r := webURLTestRuntime(t, false)
	defer r.Close()
	evalWebURLScript(t, r, `(function(){
		var p = new URLSearchParams('z=1&a=2&z=3&a');
		if (p.size !== 4 || p.get('z') !== '1' || p.getAll('a').join(',') !== '2,') return 'list';
		p.sort();
		if (p.toString() !== 'a=2&a=&z=1&z=3') return 'sort '+p;
		p.set('a', 'x');
		if (p.toString() !== 'a=x&z=1&z=3') return 'set '+p;
		p.delete('z', '3');
		if (p.toString() !== 'a=x&z=1') return 'delete '+p;
		if (!p.has('z', '1') || p.has('z', '2')) return 'has';
		var u = new URL('https://example.com/?b=2&a=1');
		var sp = u.searchParams;
		if (sp !== u.searchParams) return 'identity';
		sp.append('c', 'x y');
		if (u.search !== '?b=2&a=1&c=x+y') return 'params to url '+u.search;
		u.search = '?d=4';
		if (sp.toString() !== 'd=4') return 'url to params '+sp;
		u.href = 'https://example.com/?e=5';
		if (sp.toString() !== 'e=5') return 'href to params '+sp;
		var iterated = [];
		for (var pair of sp) iterated.push(pair.join('='));
		if (iterated.join(',') !== 'e=5') return 'iteration '+iterated;
		var copy = new URLSearchParams(sp);
		sp.append('x', 'y');
		if (copy.has('x')) return 'copy live';
		try { new URLSearchParams([[1]]); return 'bad pair accepted'; } catch (e) { if (!(e instanceof TypeError)) return 'bad pair error'; }
		return '';
	})()`)
}

func TestWebURLWebIDLShape(t *testing.T) {
	r := webURLTestRuntime(t, false)
	defer r.Close()
	evalWebURLScript(t, r, `(function(){
		if (URL.name !== 'URL' || URLSearchParams.name !== 'URLSearchParams') return 'name';
		try { URL('https://example.com/'); return 'URL without new'; } catch (e) { if (!(e instanceof TypeError)) return 'URL new error'; }
		try { URLSearchParams(); return 'URLSearchParams without new'; } catch (e) { if (!(e instanceof TypeError)) return 'URLSearchParams new error'; }
		if (Object.prototype.toString.call(URL.prototype) !== '[object URL]') return 'URL tag';
		if (Object.prototype.toString.call(URLSearchParams.prototype) !== '[object URLSearchParams]') return 'params tag';
		var d = Object.getOwnPropertyDescriptor(URL.prototype, Symbol.toStringTag);
		if (!d || d.writable || d.enumerable || !d.configurable) return 'tag descriptor';
		if (Object.prototype.propertyIsEnumerable.call(globalThis, 'URL')) return 'enumerable global';
		try { URL.prototype.host; return 'getter this'; } catch (e) { if (!(e instanceof TypeError)) return 'getter error'; }
		try { URLSearchParams.prototype.get.call({}, 'x'); return 'method this'; } catch (e) { if (!(e instanceof TypeError)) return 'method error'; }
		return '';
	})()`)
}

func TestWebURLWinterTCExposure(t *testing.T) {
	r := webURLTestRuntime(t, true)
	defer r.Close()
	v, err := r.Eval(`typeof URL === 'function' && typeof URLSearchParams === 'function' && new URL('../x', 'https://example.com/a/').href === 'https://example.com/x' && new URLSearchParams('a=1').get('a') === '1'`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if got := v.String(); !strings.Contains(got, "true") {
		t.Fatalf("WinterTC URL exposure: %s", got)
	}
}

// A URL's searchParams list follows its query through every setter, also
// while an iterator walks it, and the JavaScript serializer that runs when
// the list changes keeps the "/." of a path whose first segment is empty.
func TestWebURLSearchParamsFollowQuery(t *testing.T) {
	r := webURLTestRuntime(t, false)
	defer r.Close()
	v, err := r.Eval(`(function(){
		var out = [];
		var u = new URL('http://h/?a=1&b=2');
		var p = u.searchParams, it = p.keys();
		out.push(it.next().value);
		u.search = '?x=9&y=8';
		out.push(it.next().value, p.get('x'));
		u.href = 'http://h/?q=%20';
		out.push(p.get('q'));
		p.append('z', '1');
		out.push(u.search);
		u.pathname = '/p';
		out.push(p.toString(), u.href);
		var v = new URL('http://h/');
		out.push(v.searchParams.size);
		v.search = 'a=b';
		out.push(v.searchParams.get('a'));
		var w = new URL('web+demo:/.//not-a-host/');
		out.push(w.href, w.pathname);
		w.searchParams.append('q', '1');
		out.push(w.href);
		var m = new URL('mailto:a@b?x=1');
		out.push(m.pathname, m.searchParams.get('x'));
		m.searchParams.set('x', '2');
		out.push(m.href);
		var f = new URL('file:///C:/a/../b');
		f.hash = 'h';
		out.push(f.href, f.origin);
		return out.join('|');
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	want := strings.Join([]string{
		"a", "y", "9", " ", "?q=+&z=1", "q=+&z=1", "http://h/p?q=+&z=1",
		"0", "b",
		"web+demo:/.//not-a-host/", "//not-a-host/", "web+demo:/.//not-a-host/?q=1",
		"a@b", "1", "mailto:a@b?x=2",
		"file:///C:/b#h", "null",
	}, "|")
	if got := v.String(); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// Without NodeCompat, URL and URLSearchParams throw the web platform's
// errors, except that a URL that does not parse is node_url.cc's TypeError
// with code, input and base, as with NodeCompat. Their arguments convert as
// Web IDL converts them: URL.parse and URL.canParse throw for a Symbol, and
// a record's own enumerable keys, symbols too, are read.
func TestWebURLErrorsWithoutNodeCompat(t *testing.T) {
	r := webURLTestRuntime(t, true)
	defer r.Close()
	v, err := r.Eval(`(function() {
		function info(fn) {
			try { var value = fn(); return 'returned ' + String(value); }
			catch (e) { return [e.name, e.code, e.message, Object.keys(e).join(','), e.input, e.base].join('|'); }
		}
		var sp = new URLSearchParams('a=1');
		return [
			info(function() { new URL('bad', 'also bad'); }),
			info(function() { var u = new URL('http://a'); u.href = 'bad'; }),
			info(function() { new URL(); }),
			info(function() { return URL.parse(Symbol('s')); }),
			info(function() { return URL.canParse(Symbol('s')); }),
			info(function() { return URL.parse('bad'); }),
			info(function() { return URL.canParse('bad'); }),
			info(function() { return URL.parse(); }),
			info(function() { sp.append('a'); }),
			info(function() { sp.forEach(); }),
			info(function() { sp.forEach(1); }),
			info(function() { URLSearchParams.prototype.get.call({}); }),
			info(function() { new URLSearchParams([[1]]); }),
			info(function() { var o = {}; o[Symbol('k')] = 'v'; new URLSearchParams(o); }),
			info(function() { return URL.createObjectURL('x'); }),
			info(function() { URL.revokeObjectURL(); }),
		].join('\n');
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	want := strings.Join([]string{
		"TypeError|ERR_INVALID_URL|Invalid URL|code,input,base|bad|also bad",
		"TypeError|ERR_INVALID_URL|Invalid URL|code,input|bad|",
		"TypeError||URL requires at least 1 argument, but only 0 present|||",
		"TypeError||Cannot convert a Symbol value to a string|||",
		"TypeError||Cannot convert a Symbol value to a string|||",
		"returned null",
		"returned false",
		"TypeError||parse requires at least 1 argument, but only 0 present|||",
		"TypeError||append requires at least 2 arguments, but only 1 present|||",
		"TypeError||forEach requires at least 1 argument, but only 0 present|||",
		"TypeError||callback is not a function|||",
		"TypeError||Illegal invocation|||",
		"TypeError||Each query pair must contain exactly two items|||",
		"TypeError||Cannot convert a Symbol value to a string|||",
		"TypeError||Failed to execute 'createObjectURL' on 'URL': parameter 1 is not of type 'Blob'.|||",
		"TypeError||Failed to execute 'revokeObjectURL' on 'URL': 1 argument required, but only 0 present.|||",
	}, "\n")
	if got := v.String(); got != want {
		t.Fatalf("errors:\n%s\nwant:\n%s", got, want)
	}
}
