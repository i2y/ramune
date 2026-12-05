package ramune

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
)

func newURLPatternTestRuntime(t *testing.T) *Runtime {
	t.Helper()
	r, err := New(WithWinterTC())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	return r
}

func evalURLPatternScript(t *testing.T, r *Runtime, script string) {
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

func TestURLPatternConstructorsAndCanonicalization(t *testing.T) {
	r := newURLPatternTestRuntime(t)
	defer r.Close()

	evalURLPatternScript(t, r, `(function(){
		function eq(got, want, label) { if (got !== want) return label + ': got ' + got + ', want ' + want; return ''; }
		var absolute = new URLPattern('https://example.com/books/:id');
		var e = eq(absolute.protocol, 'https', 'absolute protocol') ||
			eq(absolute.hostname, 'example.com', 'absolute hostname') ||
			eq(absolute.pathname, '/books/:id', 'absolute pathname') ||
			eq(absolute.port, '', 'absolute default port');
		if (e) return e;

		var relative = new URLPattern('/books/:id', 'https://example.com/shelf/');
		e = eq(relative.protocol, 'https', 'base protocol') ||
			eq(relative.hostname, 'example.com', 'base hostname') ||
			eq(relative.pathname, '/books/:id', 'base pathname');
		if (e) return e;

		var init = new URLPattern({ hostname: 'example.com', pathname: '/users/:id', baseURL: 'https://ignored.example/base' });
		e = eq(init.hostname, 'example.com', 'init hostname') || eq(init.pathname, '/users/:id', 'init pathname');
		if (e) return e;

		var c = new URLPattern({
			username: 'user name',
			password: 'p ss',
			hostname: 'faß.EXAMPLE',
			pathname: '/café x',
			search: '?q=ü mlaut',
			hash: '#fr ag'
		});
		e = eq(c.username, 'user%20name', 'canonical username') ||
			eq(c.password, 'p%20ss', 'canonical password') ||
			eq(c.hostname, 'xn--fa-hia.example', 'canonical IDN hostname') ||
			eq(c.pathname, '/caf%C3%A9%20x', 'canonical pathname') ||
			eq(c.search, 'q=%C3%BC%20mlaut', 'canonical search') ||
			eq(c.hash, 'fr%20ag', 'canonical hash');
		if (e) return e;
		e = eq(new URLPattern({ protocol: 'HTTPS' }).protocol, 'https', 'canonical protocol');
		if (e) return e;
		return eq(new URLPattern({ protocol: 'http', port: '80' }).port, '', 'canonical default port');
	})()`)
}

func TestURLPatternMatchingFeatures(t *testing.T) {
	r := newURLPatternTestRuntime(t)
	defer r.Close()

	evalURLPatternScript(t, r, `(function(){
		function yes(got, label) { if (!got) return label + ': got false'; return ''; }
		function no(got, label) { if (got) return label + ': got true'; return ''; }
		var e = yes(new URLPattern({ pathname: '/users/:id' }).test('https://example.com/users/42'), 'named group test') ||
			no(new URLPattern({ pathname: '/users/:id' }).test('https://example.com/users'), 'named group mismatch') ||
			yes(new URLPattern({ pathname: '/users/:id(\\d+)' }).test('https://example.com/users/42'), 'regexp group match') ||
			no(new URLPattern({ pathname: '/users/:id(\\d+)' }).test('https://example.com/users/abc'), 'regexp group mismatch') ||
			yes(new URLPattern({ pathname: '/files/*' }).test('https://example.com/files/a/b'), 'wildcard match') ||
			yes(new URLPattern({ pathname: '/users/:id?' }).test('https://example.com/users'), 'optional absent') ||
			yes(new URLPattern({ pathname: '/users/:id?' }).test('https://example.com/users/42'), 'optional present') ||
			yes(new URLPattern({ pathname: '/users/:id+' }).test('https://example.com/users/a/b'), 'repeated group') ||
			no(new URLPattern({ pathname: '/users/:id+' }).test('https://example.com/users'), 'repeated group absent') ||
			yes(new URLPattern({ pathname: '/AbC/:x' }, { ignoreCase: true }).test('https://example.com/abc/DEF'), 'ignoreCase') ||
			no(new URLPattern({ pathname: '/AbC/:x' }).test('https://example.com/abc/DEF'), 'case sensitive');
		if (e) return e;
		if (!new URLPattern({ pathname: '/x/:id(\\d+)' }).hasRegExpGroups) return 'hasRegExpGroups true';
		if (new URLPattern({ pathname: '/x/:id/*' }).hasRegExpGroups) return 'hasRegExpGroups false';
		return '';
	})()`)
}

func TestURLPatternExecResultShape(t *testing.T) {
	r := newURLPatternTestRuntime(t)
	defer r.Close()

	evalURLPatternScript(t, r, `(function(){
		var p = new URLPattern({ hostname: '{*.}?example.com', pathname: '/users/:id(\\d+)' });
		var result = p.exec('https://www.example.com/users/42?q=1#h');
		if (!result) return 'exec did not match';
		if (!Array.isArray(result.inputs) || result.inputs.length !== 1 || result.inputs[0] !== 'https://www.example.com/users/42?q=1#h') return 'inputs';
		var components = ['protocol', 'username', 'password', 'hostname', 'port', 'pathname', 'search', 'hash'];
		for (var i = 0; i < components.length; i++) {
			var part = result[components[i]];
			if (!part || typeof part.input !== 'string' || !part.groups || typeof part.groups !== 'object') return 'component shape ' + components[i];
		}
		if (result.protocol.input !== 'https') return 'protocol input';
		if (result.hostname.input !== 'www.example.com' || result.hostname.groups['0'] !== 'www') return 'hostname result';
		if (result.pathname.input !== '/users/42' || result.pathname.groups.id !== '42') return 'pathname result';
		if (result.search.input !== 'q=1') return 'search input';
		if (result.hash.input !== 'h') return 'hash input';
		if (p.exec('https://www.example.com/users/abc?q=1#h') !== null) return 'exec mismatch';
		var withBase = p.exec('/users/42', 'https://www.example.com/');
		if (!withBase || withBase.inputs.length !== 2 || withBase.inputs[0] !== '/users/42' || withBase.inputs[1] !== 'https://www.example.com/') return 'base inputs';
		var optional = new URLPattern({ pathname: '/users/:id?' }).exec('https://example.com/users');
		if (!optional || optional.pathname.groups.id !== undefined) return 'unmatched optional group';
		return '';
	})()`)
}

func TestURLPatternInvalidPatternsThrowTypeError(t *testing.T) {
	r := newURLPatternTestRuntime(t)
	defer r.Close()

	evalURLPatternScript(t, r, `(function(){
		function typeError(fn, label) {
			try { fn(); } catch (e) { if (e instanceof TypeError) return ''; return label + ': wrong error ' + e; }
			return label + ': did not throw';
		}
		return typeError(function() { new URLPattern('relative/path'); }, 'relative constructor string') ||
			typeError(function() { new URLPattern({ pathname: '/foo:bar(baz' }); }, 'unclosed regexp group') ||
			typeError(function() { new URLPattern({ pathname: '/((capture))' }); }, 'capturing group') ||
			typeError(function() { new URLPattern({ pathname: '/:a/:a' }); }, 'duplicate group name') ||
			typeError(function() { new URLPattern({ port: 'not-a-port' }); }, 'invalid port');
	})()`)
}

func TestURLPatternWebIDLShape(t *testing.T) {
	r := newURLPatternTestRuntime(t)
	defer r.Close()

	evalURLPatternScript(t, r, `(function(){
		var desc = Object.getOwnPropertyDescriptor(globalThis, 'URLPattern');
		if (!desc || desc.enumerable || !desc.writable || !desc.configurable) return 'global descriptor';
		if (URLPattern.length !== 0) return 'constructor length';
		if (URLPattern.name !== 'URLPattern') return 'constructor name';
		try { URLPattern(); return 'constructor without new'; } catch (e) { if (!(e instanceof TypeError)) return 'constructor without new error type'; }
		var proto = URLPattern.prototype;
		if (Object.prototype.toString.call(proto) !== '[object URLPattern]') return 'toStringTag';
		var tag = Object.getOwnPropertyDescriptor(proto, Symbol.toStringTag);
		if (!tag || tag.writable || tag.enumerable || !tag.configurable || tag.value !== 'URLPattern') return 'toStringTag descriptor';
		var operations = ['test', 'exec'];
		for (var i = 0; i < operations.length; i++) {
			var name = operations[i], op = Object.getOwnPropertyDescriptor(proto, name);
			if (!op || !op.enumerable || !op.writable || !op.configurable || typeof op.value !== 'function') return name + ' descriptor';
			if (op.value.length !== 0) return name + ' length';
			try { op.value.call({}, {}); return name + ' brand check'; } catch (e) { if (!(e instanceof TypeError)) return name + ' brand error type'; }
		}
		var attributes = ['protocol', 'username', 'password', 'hostname', 'port', 'pathname', 'search', 'hash', 'hasRegExpGroups'];
		for (var j = 0; j < attributes.length; j++) {
			var attr = attributes[j], access = Object.getOwnPropertyDescriptor(proto, attr);
			if (!access || !access.enumerable || !access.configurable || typeof access.get !== 'function') return attr + ' descriptor';
			try { access.get.call({}); return attr + ' brand check'; } catch (e) { if (!(e instanceof TypeError)) return attr + ' brand error type'; }
		}
		var instance = new URLPattern({});
		if (Object.getOwnPropertyNames(instance).length !== 0 || Object.getOwnPropertySymbols(instance).length !== 0) return 'instance own properties';
		if (typeof module !== 'undefined' || typeof exports !== 'undefined' || typeof require !== 'undefined') return 'CommonJS wrapper pollution';
		return '';
	})()`)
}

func TestURLPatternPolyfillSourceMatchesVendored(t *testing.T) {
	sum := sha256.Sum256([]byte(urlPatternPolyfillSource))
	const expectedSHA256 = "d6ecd662e46969288153fcf4ba0479ec756ad9a3c57ef6a5a18bcd8e7f1656d7"
	if got := hex.EncodeToString(sum[:]); got != expectedSHA256 {
		t.Fatalf("urlPatternPolyfillSource SHA-256 = %s, want %s", got, expectedSHA256)
	}

	const vendored = ".cache/vendor/urlpattern-polyfill-10.1.0/package/dist/urlpattern.cjs"
	contents, err := os.ReadFile(vendored)
	if os.IsNotExist(err) {
		t.Skipf("vendored source %s is not present", vendored)
	}
	if err != nil {
		t.Fatal(err)
	}
	vendoredSum := sha256.Sum256(contents)
	if vendoredSum != sum {
		t.Fatalf("vendored source SHA-256 = %x, urlPatternPolyfillSource = %x", vendoredSum, sum)
	}
}
