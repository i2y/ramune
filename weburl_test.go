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
