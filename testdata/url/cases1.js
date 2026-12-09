// Differential vectors for require('url'), taken from Node.js v26.14.0's
// test-url-*.js files. Each entry is the implementation's own result; the
// fixtures do not copy the tests' expected values.
'use strict';

const fs = require('fs');
const os = require('os');
const path = require('path');
const url = require('url');

function createWithNoPrototype(properties = []) {
  const noProto = { __proto__: null };
  properties.forEach((property) => {
    noProto[property.key] = property.value;
  });
  return noProto;
}

function prototypeName(value) {
  const proto = Object.getPrototypeOf(value);
  if (proto === null) return null;
  return proto.constructor === undefined ? Object.prototype.toString.call(value) : proto.constructor.name;
}
function plain(value, depth) {
  if (value === undefined) return { undefined: true };
  if (value === null || typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean') return value;
  if (typeof value === 'bigint') return { bigint: value.toString() };
  if (typeof value === 'symbol') return { symbol: String(value) };
  if (typeof value === 'function') return { function: value.name };
  if (depth > 4) return { deep: true };
  if (Array.isArray(value)) return value.map((entry) => plain(entry, depth + 1));
  const props = { __proto__: null };
  for (const key of Object.keys(value)) props[key] = plain(value[key], depth + 1);
  return { prototype: prototypeName(value), props };
}
function errorData(error) {
  if (error === null || typeof error !== 'object') return [typeof error, null, String(error)];
  return [error.name, error.code === undefined ? null : error.code, String(error.message)];
}
function attempt(fn) {
  try {
    return { value: plain(fn(), 0) };
  } catch (error) {
    return { error: errorData(error) };
  }
}
function maskPlatform(result) {
  if (result.error) result.error[2] = result.error[2].replace(' on ' + process.platform, ' on <platform>');
  return result;
}
function warningData(warnings) {
  return warnings.map((warning) => [warning.name, warning.code === undefined ? null : warning.code, String(warning.message)]);
}

const parseTests = {
  '//some_path': {
    href: '//some_path',
    pathname: '//some_path',
    path: '//some_path'
  },

  'http:\\\\evil-phisher\\foo.html#h\\a\\s\\h': {
    protocol: 'http:',
    slashes: true,
    host: 'evil-phisher',
    hostname: 'evil-phisher',
    pathname: '/foo.html',
    path: '/foo.html',
    hash: '#h%5Ca%5Cs%5Ch',
    href: 'http://evil-phisher/foo.html#h%5Ca%5Cs%5Ch'
  },

  'http:\\\\evil-phisher\\foo.html?json="\\"foo\\""#h\\a\\s\\h': {
    protocol: 'http:',
    slashes: true,
    host: 'evil-phisher',
    hostname: 'evil-phisher',
    pathname: '/foo.html',
    search: '?json=%22%5C%22foo%5C%22%22',
    query: 'json=%22%5C%22foo%5C%22%22',
    path: '/foo.html?json=%22%5C%22foo%5C%22%22',
    hash: '#h%5Ca%5Cs%5Ch',
    href: 'http://evil-phisher/foo.html?json=%22%5C%22foo%5C%22%22#h%5Ca%5Cs%5Ch'
  },

  'http:\\\\evil-phisher\\foo.html#h\\a\\s\\h?blarg': {
    protocol: 'http:',
    slashes: true,
    host: 'evil-phisher',
    hostname: 'evil-phisher',
    pathname: '/foo.html',
    path: '/foo.html',
    hash: '#h%5Ca%5Cs%5Ch?blarg',
    href: 'http://evil-phisher/foo.html#h%5Ca%5Cs%5Ch?blarg'
  },


  'http:\\\\evil-phisher\\foo.html': {
    protocol: 'http:',
    slashes: true,
    host: 'evil-phisher',
    hostname: 'evil-phisher',
    pathname: '/foo.html',
    path: '/foo.html',
    href: 'http://evil-phisher/foo.html'
  },

  'HTTP://www.example.com/': {
    href: 'http://www.example.com/',
    protocol: 'http:',
    slashes: true,
    host: 'www.example.com',
    hostname: 'www.example.com',
    pathname: '/',
    path: '/'
  },

  'HTTP://www.example.com': {
    href: 'http://www.example.com/',
    protocol: 'http:',
    slashes: true,
    host: 'www.example.com',
    hostname: 'www.example.com',
    pathname: '/',
    path: '/'
  },

  'http://www.ExAmPlE.com/': {
    href: 'http://www.example.com/',
    protocol: 'http:',
    slashes: true,
    host: 'www.example.com',
    hostname: 'www.example.com',
    pathname: '/',
    path: '/'
  },

  'http://user:pw@www.ExAmPlE.com/': {
    href: 'http://user:pw@www.example.com/',
    protocol: 'http:',
    slashes: true,
    auth: 'user:pw',
    host: 'www.example.com',
    hostname: 'www.example.com',
    pathname: '/',
    path: '/'
  },

  'http://USER:PW@www.ExAmPlE.com/': {
    href: 'http://USER:PW@www.example.com/',
    protocol: 'http:',
    slashes: true,
    auth: 'USER:PW',
    host: 'www.example.com',
    hostname: 'www.example.com',
    pathname: '/',
    path: '/'
  },

  'http://user@www.example.com/': {
    href: 'http://user@www.example.com/',
    protocol: 'http:',
    slashes: true,
    auth: 'user',
    host: 'www.example.com',
    hostname: 'www.example.com',
    pathname: '/',
    path: '/'
  },

  'http://user%3Apw@www.example.com/': {
    href: 'http://user:pw@www.example.com/',
    protocol: 'http:',
    slashes: true,
    auth: 'user:pw',
    host: 'www.example.com',
    hostname: 'www.example.com',
    pathname: '/',
    path: '/'
  },

  'http://x.com/path?that\'s#all, folks': {
    href: 'http://x.com/path?that%27s#all,%20folks',
    protocol: 'http:',
    slashes: true,
    host: 'x.com',
    hostname: 'x.com',
    search: '?that%27s',
    query: 'that%27s',
    pathname: '/path',
    hash: '#all,%20folks',
    path: '/path?that%27s'
  },

  'HTTP://X.COM/Y': {
    href: 'http://x.com/Y',
    protocol: 'http:',
    slashes: true,
    host: 'x.com',
    hostname: 'x.com',
    pathname: '/Y',
    path: '/Y'
  },

  // Whitespace in the front
  ' http://www.example.com/': {
    href: 'http://www.example.com/',
    protocol: 'http:',
    slashes: true,
    host: 'www.example.com',
    hostname: 'www.example.com',
    pathname: '/',
    path: '/'
  },

  // + not an invalid host character
  // per https://url.spec.whatwg.org/#host-parsing
  'http://x.y.com+a/b/c': {
    href: 'http://x.y.com+a/b/c',
    protocol: 'http:',
    slashes: true,
    host: 'x.y.com+a',
    hostname: 'x.y.com+a',
    pathname: '/b/c',
    path: '/b/c'
  },

  // An unexpected invalid char in the hostname.
  'HtTp://x.y.cOm;a/b/c?d=e#f g<h>i': {
    href: 'http://x.y.com/;a/b/c?d=e#f%20g%3Ch%3Ei',
    protocol: 'http:',
    slashes: true,
    host: 'x.y.com',
    hostname: 'x.y.com',
    pathname: ';a/b/c',
    search: '?d=e',
    query: 'd=e',
    hash: '#f%20g%3Ch%3Ei',
    path: ';a/b/c?d=e'
  },

  // Make sure that we don't accidentally lcast the path parts.
  'HtTp://x.y.cOm;A/b/c?d=e#f g<h>i': {
    href: 'http://x.y.com/;A/b/c?d=e#f%20g%3Ch%3Ei',
    protocol: 'http:',
    slashes: true,
    host: 'x.y.com',
    hostname: 'x.y.com',
    pathname: ';A/b/c',
    search: '?d=e',
    query: 'd=e',
    hash: '#f%20g%3Ch%3Ei',
    path: ';A/b/c?d=e'
  },

  'http://x...y...#p': {
    href: 'http://x...y.../#p',
    protocol: 'http:',
    slashes: true,
    host: 'x...y...',
    hostname: 'x...y...',
    hash: '#p',
    pathname: '/',
    path: '/'
  },

  'http://x/p/"quoted"': {
    href: 'http://x/p/%22quoted%22',
    protocol: 'http:',
    slashes: true,
    host: 'x',
    hostname: 'x',
    pathname: '/p/%22quoted%22',
    path: '/p/%22quoted%22'
  },

  '<http://goo.corn/bread> Is a URL!': {
    href: '%3Chttp://goo.corn/bread%3E%20Is%20a%20URL!',
    pathname: '%3Chttp://goo.corn/bread%3E%20Is%20a%20URL!',
    path: '%3Chttp://goo.corn/bread%3E%20Is%20a%20URL!'
  },

  'http://www.narwhaljs.org/blog/categories?id=news': {
    href: 'http://www.narwhaljs.org/blog/categories?id=news',
    protocol: 'http:',
    slashes: true,
    host: 'www.narwhaljs.org',
    hostname: 'www.narwhaljs.org',
    search: '?id=news',
    query: 'id=news',
    pathname: '/blog/categories',
    path: '/blog/categories?id=news'
  },

  'http://mt0.google.com/vt/lyrs=m@114&hl=en&src=api&x=2&y=2&z=3&s=': {
    href: 'http://mt0.google.com/vt/lyrs=m@114&hl=en&src=api&x=2&y=2&z=3&s=',
    protocol: 'http:',
    slashes: true,
    host: 'mt0.google.com',
    hostname: 'mt0.google.com',
    pathname: '/vt/lyrs=m@114&hl=en&src=api&x=2&y=2&z=3&s=',
    path: '/vt/lyrs=m@114&hl=en&src=api&x=2&y=2&z=3&s='
  },

  'http://mt0.google.com/vt/lyrs=m@114???&hl=en&src=api&x=2&y=2&z=3&s=': {
    href: 'http://mt0.google.com/vt/lyrs=m@114???&hl=en&src=api' +
          '&x=2&y=2&z=3&s=',
    protocol: 'http:',
    slashes: true,
    host: 'mt0.google.com',
    hostname: 'mt0.google.com',
    search: '???&hl=en&src=api&x=2&y=2&z=3&s=',
    query: '??&hl=en&src=api&x=2&y=2&z=3&s=',
    pathname: '/vt/lyrs=m@114',
    path: '/vt/lyrs=m@114???&hl=en&src=api&x=2&y=2&z=3&s='
  },

  'http://user:pass@mt0.google.com/vt/lyrs=m@114???&hl=en&src=api&x=2&y=2&z=3&s=': {
    href: 'http://user:pass@mt0.google.com/vt/lyrs=m@114???&hl=en&src=api&x=2&y=2&z=3&s=',
    protocol: 'http:',
    slashes: true,
    host: 'mt0.google.com',
    auth: 'user:pass',
    hostname: 'mt0.google.com',
    search: '???&hl=en&src=api&x=2&y=2&z=3&s=',
    query: '??&hl=en&src=api&x=2&y=2&z=3&s=',
    pathname: '/vt/lyrs=m@114',
    path: '/vt/lyrs=m@114???&hl=en&src=api&x=2&y=2&z=3&s='
  },

  'file:///etc/passwd': {
    href: 'file:///etc/passwd',
    slashes: true,
    protocol: 'file:',
    pathname: '/etc/passwd',
    hostname: '',
    host: '',
    path: '/etc/passwd'
  },

  'file://localhost/etc/passwd': {
    href: 'file://localhost/etc/passwd',
    protocol: 'file:',
    slashes: true,
    pathname: '/etc/passwd',
    hostname: 'localhost',
    host: 'localhost',
    path: '/etc/passwd'
  },

  'file://foo/etc/passwd': {
    href: 'file://foo/etc/passwd',
    protocol: 'file:',
    slashes: true,
    pathname: '/etc/passwd',
    hostname: 'foo',
    host: 'foo',
    path: '/etc/passwd'
  },

  'file:///etc/node/': {
    href: 'file:///etc/node/',
    slashes: true,
    protocol: 'file:',
    pathname: '/etc/node/',
    hostname: '',
    host: '',
    path: '/etc/node/'
  },

  'file://localhost/etc/node/': {
    href: 'file://localhost/etc/node/',
    protocol: 'file:',
    slashes: true,
    pathname: '/etc/node/',
    hostname: 'localhost',
    host: 'localhost',
    path: '/etc/node/'
  },

  'file://foo/etc/node/': {
    href: 'file://foo/etc/node/',
    protocol: 'file:',
    slashes: true,
    pathname: '/etc/node/',
    hostname: 'foo',
    host: 'foo',
    path: '/etc/node/'
  },

  'http:/baz/../foo/bar': {
    href: 'http:/baz/../foo/bar',
    protocol: 'http:',
    pathname: '/baz/../foo/bar',
    path: '/baz/../foo/bar'
  },

  'http://user:pass@example.com:8000/foo/bar?baz=quux#frag': {
    href: 'http://user:pass@example.com:8000/foo/bar?baz=quux#frag',
    protocol: 'http:',
    slashes: true,
    host: 'example.com:8000',
    auth: 'user:pass',
    port: '8000',
    hostname: 'example.com',
    hash: '#frag',
    search: '?baz=quux',
    query: 'baz=quux',
    pathname: '/foo/bar',
    path: '/foo/bar?baz=quux'
  },

  '//user:pass@example.com:8000/foo/bar?baz=quux#frag': {
    href: '//user:pass@example.com:8000/foo/bar?baz=quux#frag',
    slashes: true,
    host: 'example.com:8000',
    auth: 'user:pass',
    port: '8000',
    hostname: 'example.com',
    hash: '#frag',
    search: '?baz=quux',
    query: 'baz=quux',
    pathname: '/foo/bar',
    path: '/foo/bar?baz=quux'
  },

  '/foo/bar?baz=quux#frag': {
    href: '/foo/bar?baz=quux#frag',
    hash: '#frag',
    search: '?baz=quux',
    query: 'baz=quux',
    pathname: '/foo/bar',
    path: '/foo/bar?baz=quux'
  },

  'http:/foo/bar?baz=quux#frag': {
    href: 'http:/foo/bar?baz=quux#frag',
    protocol: 'http:',
    hash: '#frag',
    search: '?baz=quux',
    query: 'baz=quux',
    pathname: '/foo/bar',
    path: '/foo/bar?baz=quux'
  },

  'mailto:foo@bar.com?subject=hello': {
    href: 'mailto:foo@bar.com?subject=hello',
    protocol: 'mailto:',
    host: 'bar.com',
    auth: 'foo',
    hostname: 'bar.com',
    search: '?subject=hello',
    query: 'subject=hello',
    path: '?subject=hello'
  },

  'javascript:alert(\'hello\');': {
    href: 'javascript:alert(\'hello\');',
    protocol: 'javascript:',
    pathname: 'alert(\'hello\');',
    path: 'alert(\'hello\');'
  },

  'xmpp:isaacschlueter@jabber.org': {
    href: 'xmpp:isaacschlueter@jabber.org',
    protocol: 'xmpp:',
    host: 'jabber.org',
    auth: 'isaacschlueter',
    hostname: 'jabber.org'
  },

  'http://atpass:foo%40bar@127.0.0.1:8080/path?search=foo#bar': {
    href: 'http://atpass:foo%40bar@127.0.0.1:8080/path?search=foo#bar',
    protocol: 'http:',
    slashes: true,
    host: '127.0.0.1:8080',
    auth: 'atpass:foo@bar',
    hostname: '127.0.0.1',
    port: '8080',
    pathname: '/path',
    search: '?search=foo',
    query: 'search=foo',
    hash: '#bar',
    path: '/path?search=foo'
  },

  'svn+ssh://foo/bar': {
    href: 'svn+ssh://foo/bar',
    host: 'foo',
    hostname: 'foo',
    protocol: 'svn+ssh:',
    pathname: '/bar',
    path: '/bar',
    slashes: true
  },

  'dash-test://foo/bar': {
    href: 'dash-test://foo/bar',
    host: 'foo',
    hostname: 'foo',
    protocol: 'dash-test:',
    pathname: '/bar',
    path: '/bar',
    slashes: true
  },

  'dash-test:foo/bar': {
    href: 'dash-test:foo/bar',
    host: 'foo',
    hostname: 'foo',
    protocol: 'dash-test:',
    pathname: '/bar',
    path: '/bar'
  },

  'dot.test://foo/bar': {
    href: 'dot.test://foo/bar',
    host: 'foo',
    hostname: 'foo',
    protocol: 'dot.test:',
    pathname: '/bar',
    path: '/bar',
    slashes: true
  },

  'dot.test:foo/bar': {
    href: 'dot.test:foo/bar',
    host: 'foo',
    hostname: 'foo',
    protocol: 'dot.test:',
    pathname: '/bar',
    path: '/bar'
  },

  // IDNA tests
  'http://www.日本語.com/': {
    href: 'http://www.xn--wgv71a119e.com/',
    protocol: 'http:',
    slashes: true,
    host: 'www.xn--wgv71a119e.com',
    hostname: 'www.xn--wgv71a119e.com',
    pathname: '/',
    path: '/'
  },

  'http://example.Bücher.com/': {
    href: 'http://example.xn--bcher-kva.com/',
    protocol: 'http:',
    slashes: true,
    host: 'example.xn--bcher-kva.com',
    hostname: 'example.xn--bcher-kva.com',
    pathname: '/',
    path: '/'
  },

  'http://www.Äffchen.com/': {
    href: 'http://www.xn--ffchen-9ta.com/',
    protocol: 'http:',
    slashes: true,
    host: 'www.xn--ffchen-9ta.com',
    hostname: 'www.xn--ffchen-9ta.com',
    pathname: '/',
    path: '/'
  },

  'http://www.Äffchen.cOm;A/b/c?d=e#f g<h>i': {
    href: 'http://www.xn--ffchen-9ta.com/;A/b/c?d=e#f%20g%3Ch%3Ei',
    protocol: 'http:',
    slashes: true,
    host: 'www.xn--ffchen-9ta.com',
    hostname: 'www.xn--ffchen-9ta.com',
    pathname: ';A/b/c',
    search: '?d=e',
    query: 'd=e',
    hash: '#f%20g%3Ch%3Ei',
    path: ';A/b/c?d=e'
  },

  'http://SÉLIER.COM/': {
    href: 'http://xn--slier-bsa.com/',
    protocol: 'http:',
    slashes: true,
    host: 'xn--slier-bsa.com',
    hostname: 'xn--slier-bsa.com',
    pathname: '/',
    path: '/'
  },

  'http://ليهمابتكلموشعربي؟.ي؟/': {
    href: 'http://xn--egbpdaj6bu4bxfgehfvwxn.xn--egb9f/',
    protocol: 'http:',
    slashes: true,
    host: 'xn--egbpdaj6bu4bxfgehfvwxn.xn--egb9f',
    hostname: 'xn--egbpdaj6bu4bxfgehfvwxn.xn--egb9f',
    pathname: '/',
    path: '/'
  },

  'http://➡.ws/➡': {
    href: 'http://xn--hgi.ws/➡',
    protocol: 'http:',
    slashes: true,
    host: 'xn--hgi.ws',
    hostname: 'xn--hgi.ws',
    pathname: '/➡',
    path: '/➡'
  },

  'http://bucket_name.s3.amazonaws.com/image.jpg': {
    protocol: 'http:',
    slashes: true,
    host: 'bucket_name.s3.amazonaws.com',
    hostname: 'bucket_name.s3.amazonaws.com',
    pathname: '/image.jpg',
    href: 'http://bucket_name.s3.amazonaws.com/image.jpg',
    path: '/image.jpg'
  },

  'git+http://github.com/joyent/node.git': {
    protocol: 'git+http:',
    slashes: true,
    host: 'github.com',
    hostname: 'github.com',
    pathname: '/joyent/node.git',
    path: '/joyent/node.git',
    href: 'git+http://github.com/joyent/node.git'
  },

  // If local1@domain1 is uses as a relative URL it may
  // be parse into auth@hostname, but here there is no
  // way to make it work in url.parse, I add the test to be explicit
  'local1@domain1': {
    pathname: 'local1@domain1',
    path: 'local1@domain1',
    href: 'local1@domain1'
  },

  // While this may seem counter-intuitive, a browser will parse
  // <a href='www.google.com'> as a path.
  'www.example.com': {
    href: 'www.example.com',
    pathname: 'www.example.com',
    path: 'www.example.com'
  },

  // ipv6 support
  '[fe80::1]': {
    href: '[fe80::1]',
    pathname: '[fe80::1]',
    path: '[fe80::1]'
  },

  'coap://[FEDC:BA98:7654:3210:FEDC:BA98:7654:3210]': {
    protocol: 'coap:',
    slashes: true,
    host: '[fedc:ba98:7654:3210:fedc:ba98:7654:3210]',
    hostname: 'fedc:ba98:7654:3210:fedc:ba98:7654:3210',
    href: 'coap://[fedc:ba98:7654:3210:fedc:ba98:7654:3210]/',
    pathname: '/',
    path: '/'
  },

  'coap://[1080:0:0:0:8:800:200C:417A]:61616/': {
    protocol: 'coap:',
    slashes: true,
    host: '[1080:0:0:0:8:800:200c:417a]:61616',
    port: '61616',
    hostname: '1080:0:0:0:8:800:200c:417a',
    href: 'coap://[1080:0:0:0:8:800:200c:417a]:61616/',
    pathname: '/',
    path: '/'
  },

  'http://user:password@[3ffe:2a00:100:7031::1]:8080': {
    protocol: 'http:',
    slashes: true,
    auth: 'user:password',
    host: '[3ffe:2a00:100:7031::1]:8080',
    port: '8080',
    hostname: '3ffe:2a00:100:7031::1',
    href: 'http://user:password@[3ffe:2a00:100:7031::1]:8080/',
    pathname: '/',
    path: '/'
  },

  'coap://u:p@[::192.9.5.5]:61616/.well-known/r?n=Temperature': {
    protocol: 'coap:',
    slashes: true,
    auth: 'u:p',
    host: '[::192.9.5.5]:61616',
    port: '61616',
    hostname: '::192.9.5.5',
    href: 'coap://u:p@[::192.9.5.5]:61616/.well-known/r?n=Temperature',
    search: '?n=Temperature',
    query: 'n=Temperature',
    pathname: '/.well-known/r',
    path: '/.well-known/r?n=Temperature'
  },

  // empty port
  'http://example.com:': {
    protocol: 'http:',
    slashes: true,
    host: 'example.com',
    hostname: 'example.com',
    href: 'http://example.com/',
    pathname: '/',
    path: '/'
  },

  'http://example.com:/a/b.html': {
    protocol: 'http:',
    slashes: true,
    host: 'example.com',
    hostname: 'example.com',
    href: 'http://example.com/a/b.html',
    pathname: '/a/b.html',
    path: '/a/b.html'
  },

  'http://example.com:?a=b': {
    protocol: 'http:',
    slashes: true,
    host: 'example.com',
    hostname: 'example.com',
    href: 'http://example.com/?a=b',
    search: '?a=b',
    query: 'a=b',
    pathname: '/',
    path: '/?a=b'
  },

  'http://example.com:#abc': {
    protocol: 'http:',
    slashes: true,
    host: 'example.com',
    hostname: 'example.com',
    href: 'http://example.com/#abc',
    hash: '#abc',
    pathname: '/',
    path: '/'
  },

  'http://[fe80::1]:/a/b?a=b#abc': {
    protocol: 'http:',
    slashes: true,
    host: '[fe80::1]',
    hostname: 'fe80::1',
    href: 'http://[fe80::1]/a/b?a=b#abc',
    search: '?a=b',
    query: 'a=b',
    hash: '#abc',
    pathname: '/a/b',
    path: '/a/b?a=b'
  },

  'http://-lovemonsterz.tumblr.com/rss': {
    protocol: 'http:',
    slashes: true,
    host: '-lovemonsterz.tumblr.com',
    hostname: '-lovemonsterz.tumblr.com',
    href: 'http://-lovemonsterz.tumblr.com/rss',
    pathname: '/rss',
    path: '/rss',
  },

  'http://-lovemonsterz.tumblr.com:80/rss': {
    protocol: 'http:',
    slashes: true,
    port: '80',
    host: '-lovemonsterz.tumblr.com:80',
    hostname: '-lovemonsterz.tumblr.com',
    href: 'http://-lovemonsterz.tumblr.com:80/rss',
    pathname: '/rss',
    path: '/rss',
  },

  'http://user:pass@-lovemonsterz.tumblr.com/rss': {
    protocol: 'http:',
    slashes: true,
    auth: 'user:pass',
    host: '-lovemonsterz.tumblr.com',
    hostname: '-lovemonsterz.tumblr.com',
    href: 'http://user:pass@-lovemonsterz.tumblr.com/rss',
    pathname: '/rss',
    path: '/rss',
  },

  'http://user:pass@-lovemonsterz.tumblr.com:80/rss': {
    protocol: 'http:',
    slashes: true,
    auth: 'user:pass',
    port: '80',
    host: '-lovemonsterz.tumblr.com:80',
    hostname: '-lovemonsterz.tumblr.com',
    href: 'http://user:pass@-lovemonsterz.tumblr.com:80/rss',
    pathname: '/rss',
    path: '/rss',
  },

  'http://_jabber._tcp.google.com/test': {
    protocol: 'http:',
    slashes: true,
    host: '_jabber._tcp.google.com',
    hostname: '_jabber._tcp.google.com',
    href: 'http://_jabber._tcp.google.com/test',
    pathname: '/test',
    path: '/test',
  },

  'http://user:pass@_jabber._tcp.google.com/test': {
    protocol: 'http:',
    slashes: true,
    auth: 'user:pass',
    host: '_jabber._tcp.google.com',
    hostname: '_jabber._tcp.google.com',
    href: 'http://user:pass@_jabber._tcp.google.com/test',
    pathname: '/test',
    path: '/test',
  },

  'http://_jabber._tcp.google.com:80/test': {
    protocol: 'http:',
    slashes: true,
    port: '80',
    host: '_jabber._tcp.google.com:80',
    hostname: '_jabber._tcp.google.com',
    href: 'http://_jabber._tcp.google.com:80/test',
    pathname: '/test',
    path: '/test',
  },

  'http://user:pass@_jabber._tcp.google.com:80/test': {
    protocol: 'http:',
    slashes: true,
    auth: 'user:pass',
    port: '80',
    host: '_jabber._tcp.google.com:80',
    hostname: '_jabber._tcp.google.com',
    href: 'http://user:pass@_jabber._tcp.google.com:80/test',
    pathname: '/test',
    path: '/test',
  },

  'http://x:1/\' <>"`/{}|\\^~`/': {
    protocol: 'http:',
    slashes: true,
    host: 'x:1',
    port: '1',
    hostname: 'x',
    pathname: '/%27%20%3C%3E%22%60/%7B%7D%7C/%5E~%60/',
    path: '/%27%20%3C%3E%22%60/%7B%7D%7C/%5E~%60/',
    href: 'http://x:1/%27%20%3C%3E%22%60/%7B%7D%7C/%5E~%60/'
  },

  'http://a@b@c/': {
    protocol: 'http:',
    slashes: true,
    auth: 'a@b',
    host: 'c',
    hostname: 'c',
    href: 'http://a%40b@c/',
    path: '/',
    pathname: '/'
  },

  'http://a@b?@c': {
    protocol: 'http:',
    slashes: true,
    auth: 'a',
    host: 'b',
    hostname: 'b',
    href: 'http://a@b/?@c',
    path: '/?@c',
    pathname: '/',
    search: '?@c',
    query: '@c'
  },

  'http://a.b/\tbc\ndr\ref g"hq\'j<kl>?mn\\op^q=r`99{st|uv}wz': {
    protocol: 'http:',
    slashes: true,
    host: 'a.b',
    port: null,
    hostname: 'a.b',
    hash: null,
    pathname: '/%09bc%0Adr%0Def%20g%22hq%27j%3Ckl%3E',
    path: '/%09bc%0Adr%0Def%20g%22hq%27j%3Ckl%3E?mn%5Cop%5Eq=r%6099%7Bst%7Cuv%7Dwz',
    search: '?mn%5Cop%5Eq=r%6099%7Bst%7Cuv%7Dwz',
    query: 'mn%5Cop%5Eq=r%6099%7Bst%7Cuv%7Dwz',
    href: 'http://a.b/%09bc%0Adr%0Def%20g%22hq%27j%3Ckl%3E?mn%5Cop%5Eq=r%6099%7Bst%7Cuv%7Dwz'
  },

  'http://a\r" \t\n<\'b:b@c\r\nd/e?f': {
    protocol: 'http:',
    slashes: true,
    auth: 'a" <\'b:b',
    host: 'cd',
    port: null,
    hostname: 'cd',
    hash: null,
    search: '?f',
    query: 'f',
    pathname: '/e',
    path: '/e?f',
    href: 'http://a%22%20%3C\'b:b@cd/e?f'
  },

  'https://*': {
    protocol: 'https:',
    slashes: true,
    auth: null,
    host: '*',
    port: null,
    hostname: '*',
    hash: null,
    search: null,
    query: null,
    pathname: '/',
    path: '/',
    href: 'https://*/'
  },

  // The following two URLs are the same, but they differ for a capital A.
  // Verify that the protocol is checked in a case-insensitive manner.
  'javascript:alert(1);a=\x27@white-listed.com\x27': {
    protocol: 'javascript:',
    slashes: null,
    auth: null,
    host: null,
    port: null,
    hostname: null,
    hash: null,
    search: null,
    query: null,
    pathname: "alert(1);a='@white-listed.com'",
    path: "alert(1);a='@white-listed.com'",
    href: "javascript:alert(1);a='@white-listed.com'"
  },

  'javAscript:alert(1);a=\x27@white-listed.com\x27': {
    protocol: 'javascript:',
    slashes: null,
    auth: null,
    host: null,
    port: null,
    hostname: null,
    hash: null,
    search: null,
    query: null,
    pathname: "alert(1);a='@white-listed.com'",
    path: "alert(1);a='@white-listed.com'",
    href: "javascript:alert(1);a='@white-listed.com'"
  },

  'ws://www.example.com': {
    protocol: 'ws:',
    slashes: true,
    hostname: 'www.example.com',
    host: 'www.example.com',
    pathname: '/',
    path: '/',
    href: 'ws://www.example.com/'
  },

  'wss://www.example.com': {
    protocol: 'wss:',
    slashes: true,
    hostname: 'www.example.com',
    host: 'www.example.com',
    pathname: '/',
    path: '/',
    href: 'wss://www.example.com/'
  },

  '//fhqwhgads@example.com/everybody-to-the-limit': {
    protocol: null,
    slashes: true,
    auth: 'fhqwhgads',
    host: 'example.com',
    port: null,
    hostname: 'example.com',
    hash: null,
    search: null,
    query: null,
    pathname: '/everybody-to-the-limit',
    path: '/everybody-to-the-limit',
    href: '//fhqwhgads@example.com/everybody-to-the-limit'
  },

  '//fhqwhgads@example.com/everybody#to-the-limit': {
    protocol: null,
    slashes: true,
    auth: 'fhqwhgads',
    host: 'example.com',
    port: null,
    hostname: 'example.com',
    hash: '#to-the-limit',
    search: null,
    query: null,
    pathname: '/everybody',
    path: '/everybody',
    href: '//fhqwhgads@example.com/everybody#to-the-limit'
  },

  '\bhttp://example.com/\b': {
    protocol: 'http:',
    slashes: true,
    auth: null,
    host: 'example.com',
    port: null,
    hostname: 'example.com',
    hash: null,
    search: null,
    query: null,
    pathname: '/',
    path: '/',
    href: 'http://example.com/'
  },

  'https://evil.com$.example.com': {
    protocol: 'https:',
    slashes: true,
    auth: null,
    host: 'evil.com$.example.com',
    port: null,
    hostname: 'evil.com$.example.com',
    hash: null,
    search: null,
    query: null,
    pathname: '/',
    path: '/',
    href: 'https://evil.com$.example.com/'
  },

  // Validate the output of hostname with commas.
  'x://0.0,1.1/': {
    protocol: 'x:',
    slashes: true,
    auth: null,
    host: '0.0,1.1',
    port: null,
    hostname: '0.0,1.1',
    hash: null,
    search: null,
    query: null,
    pathname: '/',
    path: '/',
    href: 'x://0.0,1.1/'
  }
};
const formatTests = {
    'http://example.com?': {
      href: 'http://example.com/?',
      protocol: 'http:',
      slashes: true,
      host: 'example.com',
      hostname: 'example.com',
      search: '?',
      query: {},
      pathname: '/'
    },
    'http://example.com?foo=bar#frag': {
      href: 'http://example.com/?foo=bar#frag',
      protocol: 'http:',
      host: 'example.com',
      hostname: 'example.com',
      hash: '#frag',
      search: '?foo=bar',
      query: 'foo=bar',
      pathname: '/'
    },
    'http://example.com?foo=@bar#frag': {
      href: 'http://example.com/?foo=@bar#frag',
      protocol: 'http:',
      host: 'example.com',
      hostname: 'example.com',
      hash: '#frag',
      search: '?foo=@bar',
      query: 'foo=@bar',
      pathname: '/'
    },
    'http://example.com?foo=/bar/#frag': {
      href: 'http://example.com/?foo=/bar/#frag',
      protocol: 'http:',
      host: 'example.com',
      hostname: 'example.com',
      hash: '#frag',
      search: '?foo=/bar/',
      query: 'foo=/bar/',
      pathname: '/'
    },
    'http://example.com?foo=?bar/#frag': {
      href: 'http://example.com/?foo=?bar/#frag',
      protocol: 'http:',
      host: 'example.com',
      hostname: 'example.com',
      hash: '#frag',
      search: '?foo=?bar/',
      query: 'foo=?bar/',
      pathname: '/'
    },
    'http://example.com#frag=?bar/#frag': {
      href: 'http://example.com/#frag=?bar/#frag',
      protocol: 'http:',
      host: 'example.com',
      hostname: 'example.com',
      hash: '#frag=?bar/#frag',
      pathname: '/'
    },
    'http://google.com" onload="alert(42)/': {
      href: 'http://google.com/%22%20onload=%22alert(42)/',
      protocol: 'http:',
      host: 'google.com',
      pathname: '/%22%20onload=%22alert(42)/'
    },
    'http://a.com/a/b/c?s#h': {
      href: 'http://a.com/a/b/c?s#h',
      protocol: 'http',
      host: 'a.com',
      pathname: 'a/b/c',
      hash: 'h',
      search: 's'
    },
    'xmpp:isaacschlueter@jabber.org': {
      href: 'xmpp:isaacschlueter@jabber.org',
      protocol: 'xmpp:',
      host: 'jabber.org',
      auth: 'isaacschlueter',
      hostname: 'jabber.org'
    },
    'http://atpass:foo%40bar@127.0.0.1/': {
      href: 'http://atpass:foo%40bar@127.0.0.1/',
      auth: 'atpass:foo@bar',
      hostname: '127.0.0.1',
      protocol: 'http:',
      pathname: '/'
    },
    'http://atslash%2F%40:%2F%40@foo/': {
      href: 'http://atslash%2F%40:%2F%40@foo/',
      auth: 'atslash/@:/@',
      hostname: 'foo',
      protocol: 'http:',
      pathname: '/'
    },
    'svn+ssh://foo/bar': {
      href: 'svn+ssh://foo/bar',
      hostname: 'foo',
      protocol: 'svn+ssh:',
      pathname: '/bar',
      slashes: true
    },
    'dash-test://foo/bar': {
      href: 'dash-test://foo/bar',
      hostname: 'foo',
      protocol: 'dash-test:',
      pathname: '/bar',
      slashes: true
    },
    'dash-test:foo/bar': {
      href: 'dash-test:foo/bar',
      hostname: 'foo',
      protocol: 'dash-test:',
      pathname: '/bar'
    },
    'dot.test://foo/bar': {
      href: 'dot.test://foo/bar',
      hostname: 'foo',
      protocol: 'dot.test:',
      pathname: '/bar',
      slashes: true
    },
    'dot.test:foo/bar': {
      href: 'dot.test:foo/bar',
      hostname: 'foo',
      protocol: 'dot.test:',
      pathname: '/bar'
    },
    // IPv6 support
    'coap:u:p@[::1]:61616/.well-known/r?n=Temperature': {
      href: 'coap:u:p@[::1]:61616/.well-known/r?n=Temperature',
      protocol: 'coap:',
      auth: 'u:p',
      hostname: '::1',
      port: '61616',
      pathname: '/.well-known/r',
      search: 'n=Temperature'
    },
    'coap:[fedc:ba98:7654:3210:fedc:ba98:7654:3210]:61616/s/stopButton': {
      href: 'coap:[fedc:ba98:7654:3210:fedc:ba98:7654:3210]:61616/s/stopButton',
      protocol: 'coap',
      host: '[fedc:ba98:7654:3210:fedc:ba98:7654:3210]:61616',
      pathname: '/s/stopButton'
    },
    'http://[::]/': {
      href: 'http://[::]/',
      protocol: 'http:',
      hostname: '[::]',
      pathname: '/'
    },

    // Encode context-specific delimiters in path and query, but do not touch
    // other non-delimiter chars like `%`.
    // <https://github.com/nodejs/node-v0.x-archive/issues/4082>

    // `#`,`?` in path
    '/path/to/%%23%3F+=&.txt?foo=theA1#bar': {
      href: '/path/to/%%23%3F+=&.txt?foo=theA1#bar',
      pathname: '/path/to/%#?+=&.txt',
      query: {
        foo: 'theA1'
      },
      hash: '#bar'
    },

    // `#`,`?` in path + `#` in query
    '/path/to/%%23%3F+=&.txt?foo=the%231#bar': {
      href: '/path/to/%%23%3F+=&.txt?foo=the%231#bar',
      pathname: '/path/to/%#?+=&.txt',
      query: {
        foo: 'the#1'
      },
      hash: '#bar'
    },

    // `#` in path end + `#` in query
    '/path/to/%%23?foo=the%231#bar': {
      href: '/path/to/%%23?foo=the%231#bar',
      pathname: '/path/to/%#',
      query: {
        foo: 'the#1'
      },
      hash: '#bar'
    },

    // `?` and `#` in path and search
    'http://ex.com/foo%3F100%m%23r?abc=the%231?&foo=bar#frag': {
      href: 'http://ex.com/foo%3F100%m%23r?abc=the%231?&foo=bar#frag',
      protocol: 'http:',
      hostname: 'ex.com',
      hash: '#frag',
      search: '?abc=the#1?&foo=bar',
      pathname: '/foo?100%m#r',
    },

    // `?` and `#` in search only
    'http://ex.com/fooA100%mBr?abc=the%231?&foo=bar#frag': {
      href: 'http://ex.com/fooA100%mBr?abc=the%231?&foo=bar#frag',
      protocol: 'http:',
      hostname: 'ex.com',
      hash: '#frag',
      search: '?abc=the#1?&foo=bar',
      pathname: '/fooA100%mBr',
    },

    // Multiple `#` in search
    'http://example.com/?foo=bar%231%232%233&abc=%234%23%235#frag': {
      href: 'http://example.com/?foo=bar%231%232%233&abc=%234%23%235#frag',
      protocol: 'http:',
      slashes: true,
      host: 'example.com',
      hostname: 'example.com',
      hash: '#frag',
      search: '?foo=bar#1#2#3&abc=#4##5',
      query: {},
      pathname: '/'
    },

    // More than 255 characters in hostname which exceeds the limit
    [`http://${'a'.repeat(255)}.com/node`]: {
      href: 'http:///node',
      protocol: 'http:',
      slashes: true,
      host: '',
      hostname: '',
      pathname: '/node',
      path: '/node'
    },

    // Greater than or equal to 63 characters after `.` in hostname
    [`http://www.${'z'.repeat(63)}example.com/node`]: {
      href: `http://www.${'z'.repeat(63)}example.com/node`,
      protocol: 'http:',
      slashes: true,
      host: `www.${'z'.repeat(63)}example.com`,
      hostname: `www.${'z'.repeat(63)}example.com`,
      pathname: '/node',
      path: '/node'
    },

    // https://github.com/nodejs/node/issues/3361
    'file:///home/user': {
      href: 'file:///home/user',
      protocol: 'file',
      pathname: '/home/user',
      path: '/home/user'
    },

    // surrogate in auth
    'http://%F0%9F%98%80@www.example.com/': {
      href: 'http://%F0%9F%98%80@www.example.com/',
      protocol: 'http:',
      auth: '\uD83D\uDE00',
      hostname: 'www.example.com',
      pathname: '/'
    }
  };
const relativeTests = [
  ['/foo/bar/baz', 'quux', '/foo/bar/quux'],
  ['/foo/bar/baz', 'quux/asdf', '/foo/bar/quux/asdf'],
  ['/foo/bar/baz', 'quux/baz', '/foo/bar/quux/baz'],
  ['/foo/bar/baz', '../quux/baz', '/foo/quux/baz'],
  ['/foo/bar/baz', '/bar', '/bar'],
  ['/foo/bar/baz/', 'quux', '/foo/bar/baz/quux'],
  ['/foo/bar/baz/', 'quux/baz', '/foo/bar/baz/quux/baz'],
  ['/foo/bar/baz', '../../../../../../../../quux/baz', '/quux/baz'],
  ['/foo/bar/baz', '../../../../../../../quux/baz', '/quux/baz'],
  ['/foo', '.', '/'],
  ['/foo', '..', '/'],
  ['/foo/', '.', '/foo/'],
  ['/foo/', '..', '/'],
  ['/foo/bar', '.', '/foo/'],
  ['/foo/bar', '..', '/'],
  ['/foo/bar/', '.', '/foo/bar/'],
  ['/foo/bar/', '..', '/foo/'],
  ['foo/bar', '../../../baz', '../../baz'],
  ['foo/bar/', '../../../baz', '../baz'],
  ['http://example.com/b//c//d;p?q#blarg', 'https:#hash2', 'https:///#hash2'],
  ['http://example.com/b//c//d;p?q#blarg',
   'https:/p/a/t/h?s#hash2',
   'https://p/a/t/h?s#hash2'],
  ['http://example.com/b//c//d;p?q#blarg',
   'https://u:p@h.com/p/a/t/h?s#hash2',
   'https://u:p@h.com/p/a/t/h?s#hash2'],
  ['http://example.com/b//c//d;p?q#blarg',
   'https:/a/b/c/d',
   'https://a/b/c/d'],
  ['http://example.com/b//c//d;p?q#blarg',
   'http:#hash2',
   'http://example.com/b//c//d;p?q#hash2'],
  ['http://example.com/b//c//d;p?q#blarg',
   'http:/p/a/t/h?s#hash2',
   'http://example.com/p/a/t/h?s#hash2'],
  ['http://example.com/b//c//d;p?q#blarg',
   'http://u:p@h.com/p/a/t/h?s#hash2',
   'http://u:p@h.com/p/a/t/h?s#hash2'],
  ['http://example.com/b//c//d;p?q#blarg',
   'http:/a/b/c/d',
   'http://example.com/a/b/c/d'],
  ['/foo/bar/baz', '/../etc/passwd', '/etc/passwd'],
  ['http://localhost', 'file:///Users/foo', 'file:///Users/foo'],
  ['http://localhost', 'file://foo/Users', 'file://foo/Users'],
  ['https://registry.npmjs.org', '@foo/bar', 'https://registry.npmjs.org/@foo/bar'],
];
const bases = [
  'http://a/b/c/d;p?q',
  'http://a/b/c/d;p?q=1/2',
  'http://a/b/c/d;p=1/2?q',
  'fred:///s//a/b/c',
  'http:///s//a/b/c',
];
const relativeTests2 = [
  // http://lists.w3.org/Archives/Public/uri/2004Feb/0114.html
  ['../c', 'foo:a/b', 'foo:c'],
  ['foo:.', 'foo:a', 'foo:'],
  ['/foo/../../../bar', 'zz:abc', 'zz:/bar'],
  ['/foo/../bar', 'zz:abc', 'zz:/bar'],
  // @isaacs Disagree. Not how web browsers resolve this.
  ['foo/../../../bar', 'zz:abc', 'zz:bar'],
  // ['foo/../../../bar',  'zz:abc', 'zz:../../bar'], // @isaacs Added
  ['foo/../bar', 'zz:abc', 'zz:bar'],
  ['zz:.', 'zz:abc', 'zz:'],
  ['/.', bases[0], 'http://a/'],
  ['/.foo', bases[0], 'http://a/.foo'],
  ['.foo', bases[0], 'http://a/b/c/.foo'],

  // http://gbiv.com/protocols/uri/test/rel_examples1.html
  // examples from RFC 2396
  ['g:h', bases[0], 'g:h'],
  ['g', bases[0], 'http://a/b/c/g'],
  ['./g', bases[0], 'http://a/b/c/g'],
  ['g/', bases[0], 'http://a/b/c/g/'],
  ['/g', bases[0], 'http://a/g'],
  ['//g', bases[0], 'http://g/'],
  // Changed with RFC 2396bis
  // ('?y', bases[0], 'http://a/b/c/d;p?y'],
  ['?y', bases[0], 'http://a/b/c/d;p?y'],
  ['g?y', bases[0], 'http://a/b/c/g?y'],
  // Changed with RFC 2396bis
  // ('#s', bases[0], CURRENT_DOC_URI + '#s'],
  ['#s', bases[0], 'http://a/b/c/d;p?q#s'],
  ['g#s', bases[0], 'http://a/b/c/g#s'],
  ['g?y#s', bases[0], 'http://a/b/c/g?y#s'],
  [';x', bases[0], 'http://a/b/c/;x'],
  ['g;x', bases[0], 'http://a/b/c/g;x'],
  ['g;x?y#s', bases[0], 'http://a/b/c/g;x?y#s'],
  // Changed with RFC 2396bis
  // ('', bases[0], CURRENT_DOC_URI],
  ['', bases[0], 'http://a/b/c/d;p?q'],
  ['.', bases[0], 'http://a/b/c/'],
  ['./', bases[0], 'http://a/b/c/'],
  ['..', bases[0], 'http://a/b/'],
  ['../', bases[0], 'http://a/b/'],
  ['../g', bases[0], 'http://a/b/g'],
  ['../..', bases[0], 'http://a/'],
  ['../../', bases[0], 'http://a/'],
  ['../../g', bases[0], 'http://a/g'],
  ['../../../g', bases[0], ('http://a/../g', 'http://a/g')],
  ['../../../../g', bases[0], ('http://a/../../g', 'http://a/g')],
  // Changed with RFC 2396bis
  // ('/./g', bases[0], 'http://a/./g'],
  ['/./g', bases[0], 'http://a/g'],
  // Changed with RFC 2396bis
  // ('/../g', bases[0], 'http://a/../g'],
  ['/../g', bases[0], 'http://a/g'],
  ['g.', bases[0], 'http://a/b/c/g.'],
  ['.g', bases[0], 'http://a/b/c/.g'],
  ['g..', bases[0], 'http://a/b/c/g..'],
  ['..g', bases[0], 'http://a/b/c/..g'],
  ['./../g', bases[0], 'http://a/b/g'],
  ['./g/.', bases[0], 'http://a/b/c/g/'],
  ['g/./h', bases[0], 'http://a/b/c/g/h'],
  ['g/../h', bases[0], 'http://a/b/c/h'],
  ['g;x=1/./y', bases[0], 'http://a/b/c/g;x=1/y'],
  ['g;x=1/../y', bases[0], 'http://a/b/c/y'],
  ['g?y/./x', bases[0], 'http://a/b/c/g?y/./x'],
  ['g?y/../x', bases[0], 'http://a/b/c/g?y/../x'],
  ['g#s/./x', bases[0], 'http://a/b/c/g#s/./x'],
  ['g#s/../x', bases[0], 'http://a/b/c/g#s/../x'],
  ['http:g', bases[0], ('http:g', 'http://a/b/c/g')],
  ['http:', bases[0], ('http:', bases[0])],
  // Not sure where this one originated
  ['/a/b/c/./../../g', bases[0], 'http://a/a/g'],

  // http://gbiv.com/protocols/uri/test/rel_examples2.html
  // slashes in base URI's query args
  ['g', bases[1], 'http://a/b/c/g'],
  ['./g', bases[1], 'http://a/b/c/g'],
  ['g/', bases[1], 'http://a/b/c/g/'],
  ['/g', bases[1], 'http://a/g'],
  ['//g', bases[1], 'http://g/'],
  // Changed in RFC 2396bis
  // ('?y', bases[1], 'http://a/b/c/?y'],
  ['?y', bases[1], 'http://a/b/c/d;p?y'],
  ['g?y', bases[1], 'http://a/b/c/g?y'],
  ['g?y/./x', bases[1], 'http://a/b/c/g?y/./x'],
  ['g?y/../x', bases[1], 'http://a/b/c/g?y/../x'],
  ['g#s', bases[1], 'http://a/b/c/g#s'],
  ['g#s/./x', bases[1], 'http://a/b/c/g#s/./x'],
  ['g#s/../x', bases[1], 'http://a/b/c/g#s/../x'],
  ['./', bases[1], 'http://a/b/c/'],
  ['../', bases[1], 'http://a/b/'],
  ['../g', bases[1], 'http://a/b/g'],
  ['../../', bases[1], 'http://a/'],
  ['../../g', bases[1], 'http://a/g'],

  // http://gbiv.com/protocols/uri/test/rel_examples3.html
  // slashes in path params
  // all of these changed in RFC 2396bis
  ['g', bases[2], 'http://a/b/c/d;p=1/g'],
  ['./g', bases[2], 'http://a/b/c/d;p=1/g'],
  ['g/', bases[2], 'http://a/b/c/d;p=1/g/'],
  ['g?y', bases[2], 'http://a/b/c/d;p=1/g?y'],
  [';x', bases[2], 'http://a/b/c/d;p=1/;x'],
  ['g;x', bases[2], 'http://a/b/c/d;p=1/g;x'],
  ['g;x=1/./y', bases[2], 'http://a/b/c/d;p=1/g;x=1/y'],
  ['g;x=1/../y', bases[2], 'http://a/b/c/d;p=1/y'],
  ['./', bases[2], 'http://a/b/c/d;p=1/'],
  ['../', bases[2], 'http://a/b/c/'],
  ['../g', bases[2], 'http://a/b/c/g'],
  ['../../', bases[2], 'http://a/b/'],
  ['../../g', bases[2], 'http://a/b/g'],

  // http://gbiv.com/protocols/uri/test/rel_examples4.html
  // double and triple slash, unknown scheme
  ['g:h', bases[3], 'g:h'],
  ['g', bases[3], 'fred:///s//a/b/g'],
  ['./g', bases[3], 'fred:///s//a/b/g'],
  ['g/', bases[3], 'fred:///s//a/b/g/'],
  ['/g', bases[3], 'fred:///g'],  // May change to fred:///s//a/g
  ['//g', bases[3], 'fred://g'],   // May change to fred:///s//g
  ['//g/x', bases[3], 'fred://g/x'], // May change to fred:///s//g/x
  ['///g', bases[3], 'fred:///g'],
  ['./', bases[3], 'fred:///s//a/b/'],
  ['../', bases[3], 'fred:///s//a/'],
  ['../g', bases[3], 'fred:///s//a/g'],

  ['../../', bases[3], 'fred:///s//'],
  ['../../g', bases[3], 'fred:///s//g'],
  ['../../../g', bases[3], 'fred:///s/g'],
  // May change to fred:///s//a/../../../g
  ['../../../../g', bases[3], 'fred:///g'],

  // http://gbiv.com/protocols/uri/test/rel_examples5.html
  // double and triple slash, well-known scheme
  ['g:h', bases[4], 'g:h'],
  ['g', bases[4], 'http:///s//a/b/g'],
  ['./g', bases[4], 'http:///s//a/b/g'],
  ['g/', bases[4], 'http:///s//a/b/g/'],
  ['/g', bases[4], 'http:///g'],  // May change to http:///s//a/g
  ['//g', bases[4], 'http://g/'],   // May change to http:///s//g
  ['//g/x', bases[4], 'http://g/x'], // May change to http:///s//g/x
  ['///g', bases[4], 'http:///g'],
  ['./', bases[4], 'http:///s//a/b/'],
  ['../', bases[4], 'http:///s//a/'],
  ['../g', bases[4], 'http:///s//a/g'],
  ['../../', bases[4], 'http:///s//'],
  ['../../g', bases[4], 'http:///s//g'],
  // May change to http:///s//a/../../g
  ['../../../g', bases[4], 'http:///s/g'],
  // May change to http:///s//a/../../../g
  ['../../../../g', bases[4], 'http:///g'],

  // From Dan Connelly's tests in http://www.w3.org/2000/10/swap/uripath.py
  ['bar:abc', 'foo:xyz', 'bar:abc'],
  ['../abc', 'http://example/x/y/z', 'http://example/x/abc'],
  ['http://example/x/abc', 'http://example2/x/y/z', 'http://example/x/abc'],
  ['../r', 'http://ex/x/y/z', 'http://ex/x/r'],
  ['q/r', 'http://ex/x/y', 'http://ex/x/q/r'],
  ['q/r#s', 'http://ex/x/y', 'http://ex/x/q/r#s'],
  ['q/r#s/t', 'http://ex/x/y', 'http://ex/x/q/r#s/t'],
  ['ftp://ex/x/q/r', 'http://ex/x/y', 'ftp://ex/x/q/r'],
  ['', 'http://ex/x/y', 'http://ex/x/y'],
  ['', 'http://ex/x/y/', 'http://ex/x/y/'],
  ['', 'http://ex/x/y/pdq', 'http://ex/x/y/pdq'],
  ['z/', 'http://ex/x/y/', 'http://ex/x/y/z/'],
  ['#Animal',
   'file:/swap/test/animal.rdf',
   'file:/swap/test/animal.rdf#Animal'],
  ['../abc', 'file:/e/x/y/z', 'file:/e/x/abc'],
  ['/example/x/abc', 'file:/example2/x/y/z', 'file:/example/x/abc'],
  ['../r', 'file:/ex/x/y/z', 'file:/ex/x/r'],
  ['/r', 'file:/ex/x/y/z', 'file:/r'],
  ['q/r', 'file:/ex/x/y', 'file:/ex/x/q/r'],
  ['q/r#s', 'file:/ex/x/y', 'file:/ex/x/q/r#s'],
  ['q/r#', 'file:/ex/x/y', 'file:/ex/x/q/r#'],
  ['q/r#s/t', 'file:/ex/x/y', 'file:/ex/x/q/r#s/t'],
  ['ftp://ex/x/q/r', 'file:/ex/x/y', 'ftp://ex/x/q/r'],
  ['', 'file:/ex/x/y', 'file:/ex/x/y'],
  ['', 'file:/ex/x/y/', 'file:/ex/x/y/'],
  ['', 'file:/ex/x/y/pdq', 'file:/ex/x/y/pdq'],
  ['z/', 'file:/ex/x/y/', 'file:/ex/x/y/z/'],
  ['file://meetings.example.com/cal#m1',
   'file:/devel/WWW/2000/10/swap/test/reluri-1.n3',
   'file://meetings.example.com/cal#m1'],
  ['file://meetings.example.com/cal#m1',
   'file:/home/connolly/w3ccvs/WWW/2000/10/swap/test/reluri-1.n3',
   'file://meetings.example.com/cal#m1'],
  ['./#blort', 'file:/some/dir/foo', 'file:/some/dir/#blort'],
  ['./#', 'file:/some/dir/foo', 'file:/some/dir/#'],
  // Ryan Lee
  ['./', 'http://example/x/abc.efg', 'http://example/x/'],


  // Graham Klyne's tests
  // http://www.ninebynine.org/Software/HaskellUtils/Network/UriTest.xls
  // 01-31 are from Connelly's cases

  // 32-49
  ['./q:r', 'http://ex/x/y', 'http://ex/x/q:r'],
  ['./p=q:r', 'http://ex/x/y', 'http://ex/x/p=q:r'],
  ['?pp/rr', 'http://ex/x/y?pp/qq', 'http://ex/x/y?pp/rr'],
  ['y/z', 'http://ex/x/y?pp/qq', 'http://ex/x/y/z'],
  ['local/qual@domain.org#frag',
   'mailto:local',
   'mailto:local/qual@domain.org#frag'],
  ['more/qual2@domain2.org#frag',
   'mailto:local/qual1@domain1.org',
   'mailto:local/more/qual2@domain2.org#frag'],
  ['y?q', 'http://ex/x/y?q', 'http://ex/x/y?q'],
  ['/x/y?q', 'http://ex?p', 'http://ex/x/y?q'],
  ['c/d', 'foo:a/b', 'foo:a/c/d'],
  ['/c/d', 'foo:a/b', 'foo:/c/d'],
  ['', 'foo:a/b?c#d', 'foo:a/b?c'],
  ['b/c', 'foo:a', 'foo:b/c'],
  ['../b/c', 'foo:/a/y/z', 'foo:/a/b/c'],
  ['./b/c', 'foo:a', 'foo:b/c'],
  ['/./b/c', 'foo:a', 'foo:/b/c'],
  ['../../d', 'foo://a//b/c', 'foo://a/d'],
  ['.', 'foo:a', 'foo:'],
  ['..', 'foo:a', 'foo:'],

  // 50-57[cf. TimBL comments --
  //  http://lists.w3.org/Archives/Public/uri/2003Feb/0028.html,
  //  http://lists.w3.org/Archives/Public/uri/2003Jan/0008.html)
  ['abc', 'http://example/x/y%2Fz', 'http://example/x/abc'],
  ['../../x%2Fabc', 'http://example/a/x/y/z', 'http://example/a/x%2Fabc'],
  ['../x%2Fabc', 'http://example/a/x/y%2Fz', 'http://example/a/x%2Fabc'],
  ['abc', 'http://example/x%2Fy/z', 'http://example/x%2Fy/abc'],
  ['q%3Ar', 'http://ex/x/y', 'http://ex/x/q%3Ar'],
  ['/x%2Fabc', 'http://example/x/y%2Fz', 'http://example/x%2Fabc'],
  ['/x%2Fabc', 'http://example/x/y/z', 'http://example/x%2Fabc'],
  ['/x%2Fabc', 'http://example/x/y%2Fz', 'http://example/x%2Fabc'],

  // 70-77
  ['local2@domain2', 'mailto:local1@domain1?query1', 'mailto:local2@domain2'],
  ['local2@domain2?query2',
   'mailto:local1@domain1',
   'mailto:local2@domain2?query2'],
  ['local2@domain2?query2',
   'mailto:local1@domain1?query1',
   'mailto:local2@domain2?query2'],
  ['?query2', 'mailto:local@domain?query1', 'mailto:local@domain?query2'],
  ['local@domain?query2', 'mailto:?query1', 'mailto:local@domain?query2'],
  ['?query2', 'mailto:local@domain?query1', 'mailto:local@domain?query2'],
  ['http://example/a/b?c/../d', 'foo:bar', 'http://example/a/b?c/../d'],
  ['http://example/a/b#c/../d', 'foo:bar', 'http://example/a/b#c/../d'],

  // 82-88
  // @isaacs Disagree. Not how browsers do it.
  // ['http:this', 'http://example.org/base/uri', 'http:this'],
  // @isaacs Added
  ['http:this', 'http://example.org/base/uri', 'http://example.org/base/this'],
  ['http:this', 'http:base', 'http:this'],
  ['.//g', 'f:/a', 'f://g'],
  ['b/c//d/e', 'f://example.org/base/a', 'f://example.org/base/b/c//d/e'],
  ['m2@example.ord/c2@example.org',
   'mid:m@example.ord/c@example.org',
   'mid:m@example.ord/m2@example.ord/c2@example.org'],
  ['mini1.xml',
   'file:///C:/DEV/Haskell/lib/HXmlToolbox-3.01/examples/',
   'file:///C:/DEV/Haskell/lib/HXmlToolbox-3.01/examples/mini1.xml'],
  ['../b/c', 'foo:a/y/z', 'foo:a/b/c'],

  // changing auth
  ['http://diff:auth@www.example.com',
   'http://asdf:qwer@www.example.com',
   'http://diff:auth@www.example.com/'],

  // changing port
  ['https://example.com:81/',
   'https://example.com:82/',
   'https://example.com:81/'],

  // https://github.com/nodejs/node/issues/1435
  ['https://another.host.com/',
   'https://user:password@example.org/',
   'https://another.host.com/'],
  ['//another.host.com/',
   'https://user:password@example.org/',
   'https://another.host.com/'],
  ['http://another.host.com/',
   'https://user:password@example.org/',
   'http://another.host.com/'],
  ['mailto:another.host.com',
   'mailto:user@example.org',
   'mailto:another.host.com'],
  ['https://example.com/foo',
   'https://user:password@example.com',
   'https://user:password@example.com/foo'],

  // No path at all
  ['#hash1', '#hash2', '#hash1'],
];
const parseTestsWithQueryString = {
  '/foo/bar?baz=quux#frag': {
    href: '/foo/bar?baz=quux#frag',
    hash: '#frag',
    search: '?baz=quux',
    query: createWithNoPrototype([{ key: 'baz', value: 'quux' }]),
    pathname: '/foo/bar',
    path: '/foo/bar?baz=quux'
  },
  'http://example.com': {
    href: 'http://example.com/',
    protocol: 'http:',
    slashes: true,
    host: 'example.com',
    hostname: 'example.com',
    query: createWithNoPrototype(),
    search: null,
    pathname: '/',
    path: '/'
  },
  '/example': {
    protocol: null,
    slashes: null,
    auth: undefined,
    host: null,
    port: null,
    hostname: null,
    hash: null,
    search: null,
    query: createWithNoPrototype(),
    pathname: '/example',
    path: '/example',
    href: '/example'
  },
  '/example?query=value': {
    protocol: null,
    slashes: null,
    auth: undefined,
    host: null,
    port: null,
    hostname: null,
    hash: null,
    search: '?query=value',
    query: createWithNoPrototype([{ key: 'query', value: 'value' }]),
    pathname: '/example',
    path: '/example?query=value',
    href: '/example?query=value'
  }
};
const alphabet = String.fromCharCode(...Array.from({ length: 26 }, (_, i) => 'a'.charCodeAt() + i));
const fileURLToPathPosixCases = [
  // Lowercase ascii alpha
  { path: '/foo', fileURL: 'file:///foo' },
  // Uppercase ascii alpha
  { path: '/FOO', fileURL: 'file:///FOO' },
  // dir
  { path: '/dir/foo', fileURL: 'file:///dir/foo' },
  // trailing separator
  { path: '/dir/', fileURL: 'file:///dir/' },
  // dot
  { path: '/foo.mjs', fileURL: 'file:///foo.mjs' },
  // space
  { path: '/foo bar', fileURL: 'file:///foo%20bar' },
  // question mark
  { path: '/foo?bar', fileURL: 'file:///foo%3Fbar' },
  // number sign
  { path: '/foo#bar', fileURL: 'file:///foo%23bar' },
  // ampersand
  { path: '/foo&bar', fileURL: 'file:///foo&bar' },
  // equals
  { path: '/foo=bar', fileURL: 'file:///foo=bar' },
  // colon
  { path: '/foo:bar', fileURL: 'file:///foo:bar' },
  // semicolon
  { path: '/foo;bar', fileURL: 'file:///foo;bar' },
  // percent
  { path: '/foo%bar', fileURL: 'file:///foo%25bar' },
  // backslash
  { path: '/foo\\bar', fileURL: 'file:///foo%5Cbar' },
  // backspace
  { path: '/foo\bbar', fileURL: 'file:///foo%08bar' },
  // tab
  { path: '/foo\tbar', fileURL: 'file:///foo%09bar' },
  // newline
  { path: '/foo\nbar', fileURL: 'file:///foo%0Abar' },
  // carriage return
  { path: '/foo\rbar', fileURL: 'file:///foo%0Dbar' },
  // latin1
  { path: '/fóóbàr', fileURL: 'file:///f%C3%B3%C3%B3b%C3%A0r' },
  // Euro sign (BMP code point)
  { path: '/€', fileURL: 'file:///%E2%82%AC' },
  // Rocket emoji (non-BMP code point)
  { path: '/🚀', fileURL: 'file:///%F0%9F%9A%80' },
];
const pathToFileURLPosixCases = [
  // Lowercase ascii alpha
  { path: '/foo', expected: 'file:///foo' },
  // Uppercase ascii alpha
  { path: '/FOO', expected: 'file:///FOO' },
  // dir
  { path: '/dir/foo', expected: 'file:///dir/foo' },
  // trailing separator
  { path: '/dir/', expected: 'file:///dir/' },
  // dot
  { path: '/foo.mjs', expected: 'file:///foo.mjs' },
  // space
  { path: '/foo bar', expected: 'file:///foo%20bar' },
  // question mark
  { path: '/foo?bar', expected: 'file:///foo%3Fbar' },
  // number sign
  { path: '/foo#bar', expected: 'file:///foo%23bar' },
  // ampersand
  { path: '/foo&bar', expected: 'file:///foo&bar' },
  // equals
  { path: '/foo=bar', expected: 'file:///foo=bar' },
  // colon
  { path: '/foo:bar', expected: 'file:///foo:bar' },
  // semicolon
  { path: '/foo;bar', expected: 'file:///foo;bar' },
  // percent
  { path: '/foo%bar', expected: 'file:///foo%25bar' },
  // backslash
  { path: '/foo\\bar', expected: 'file:///foo%5Cbar' },
  // backspace
  { path: '/foo\bbar', expected: 'file:///foo%08bar' },
  // tab
  { path: '/foo\tbar', expected: 'file:///foo%09bar' },
  // newline
  { path: '/foo\nbar', expected: 'file:///foo%0Abar' },
  // carriage return
  { path: '/foo\rbar', expected: 'file:///foo%0Dbar' },
  // latin1
  { path: '/fóóbàr', expected: 'file:///f%C3%B3%C3%B3b%C3%A0r' },
  // Euro sign (BMP code point)
  { path: '/€', expected: 'file:///%E2%82%AC' },
  // Rocket emoji (non-BMP code point)
  { path: '/🚀', expected: 'file:///%F0%9F%9A%80' },
  // "unsafe" chars
  { path: '/foo\r\n\t<>"#%{}|^[\\~]`?bar', expected: 'file:///foo%0D%0A%09%3C%3E%22%23%25%7B%7D%7C%5E%5B%5C%7E%5D%60%3Fbar' },
  // All of the 16-bit UTF-16 chars
  {
    path: `/${Array.from({ length: 0x7FFF }, (_, i) => String.fromCharCode(i)).join('')}`,
    expected: `file:///${
      Array.from({ length: 0x21 }, (_, i) => `%${i.toString(16).toUpperCase().padStart(2, '0')}`).join('')
    }!%22%23$%25&'()*+,-./0123456789:;%3C=%3E%3F@${
      alphabet.toUpperCase()
    }%5B%5C%5D%5E_%60${alphabet}%7B%7C%7D%7E%7F${
      Array.from({ length: 0x800 - 0x80 }, (_, i) => `%${
        (Math.floor((i - 0x80) / 0x40) + 0xC4).toString(16).toUpperCase()
      }%${
        ((i % 0x40) + 0x80).toString(16).toUpperCase()
      }`).join('')
    }${
      Array.from({ length: 0x7FFF - 0x800 }, (_, i) => i + 0x800).map((i) => `%E${
        (i >> 12).toString(16).toUpperCase()
      }%${
        (((i >> 6) % 0x40) + 0x80).toString(16).toUpperCase()
      }%${
        ((i % 0x40) + 0x80).toString(16).toUpperCase()
      }`).join('')
    }`
  },
  // Trying with some pair of 16-bit surrogate pseudo-characters
  { path: `/${String.fromCodePoint(0x1F303)}`, expected: 'file:///%F0%9F%8C%83' },
];
const pathToFileURLWindowsCases = [
  // Lowercase ascii alpha
  { path: 'C:\\foo', expected: 'file:///C:/foo' },
  // Uppercase ascii alpha
  { path: 'C:\\FOO', expected: 'file:///C:/FOO' },
  // dir
  { path: 'C:\\dir\\foo', expected: 'file:///C:/dir/foo' },
  // trailing separator
  { path: 'C:\\dir\\', expected: 'file:///C:/dir/' },
  // dot
  { path: 'C:\\foo.mjs', expected: 'file:///C:/foo.mjs' },
  // space
  { path: 'C:\\foo bar', expected: 'file:///C:/foo%20bar' },
  // question mark
  { path: 'C:\\foo?bar', expected: 'file:///C:/foo%3Fbar' },
  // number sign
  { path: 'C:\\foo#bar', expected: 'file:///C:/foo%23bar' },
  // ampersand
  { path: 'C:\\foo&bar', expected: 'file:///C:/foo&bar' },
  // equals
  { path: 'C:\\foo=bar', expected: 'file:///C:/foo=bar' },
  // colon
  { path: 'C:\\foo:bar', expected: 'file:///C:/foo:bar' },
  // semicolon
  { path: 'C:\\foo;bar', expected: 'file:///C:/foo;bar' },
  // percent
  { path: 'C:\\foo%bar', expected: 'file:///C:/foo%25bar' },
  // backslash
  { path: 'C:\\foo\\bar', expected: 'file:///C:/foo/bar' },
  // backspace
  { path: 'C:\\foo\bbar', expected: 'file:///C:/foo%08bar' },
  // tab
  { path: 'C:\\foo\tbar', expected: 'file:///C:/foo%09bar' },
  // newline
  { path: 'C:\\foo\nbar', expected: 'file:///C:/foo%0Abar' },
  // carriage return
  { path: 'C:\\foo\rbar', expected: 'file:///C:/foo%0Dbar' },
  // latin1
  { path: 'C:\\fóóbàr', expected: 'file:///C:/f%C3%B3%C3%B3b%C3%A0r' },
  // Euro sign (BMP code point)
  { path: 'C:\\€', expected: 'file:///C:/%E2%82%AC' },
  // Rocket emoji (non-BMP code point)
  { path: 'C:\\🚀', expected: 'file:///C:/%F0%9F%9A%80' },
  // caret
  { path: 'C:\\foo^bar', expected: 'file:///C:/foo%5Ebar' },
  // left bracket
  { path: 'C:\\foo[bar', expected: 'file:///C:/foo%5Bbar' },
  // right bracket
  { path: 'C:\\foo]bar', expected: 'file:///C:/foo%5Dbar' },
  // Local extended path
  { path: '\\\\?\\C:\\path\\to\\file.txt', expected: 'file:///C:/path/to/file.txt' },
  // UNC path (see https://docs.microsoft.com/en-us/archive/blogs/ie/file-uris-in-windows)
  { path: '\\\\nas\\My Docs\\File.doc', expected: 'file://nas/My%20Docs/File.doc' },
  // Extended UNC path
  { path: '\\\\?\\UNC\\server\\share\\folder\\file.txt', expected: 'file://server/share/folder/file.txt' },
];
const domainWithASCII = [
  ['ıíd', 'xn--d-iga7r'],
  ['يٴ', 'xn--mhb8f'],
  ['www.ϧƽəʐ.com', 'www.xn--cja62apfr6c.com'],
  ['новини.com', 'xn--b1amarcd.com'],
  ['名がドメイン.com', 'xn--v8jxj3d1dzdz08w.com'],
  ['افغانستا.icom.museum', 'xn--mgbaal8b0b9b2b.icom.museum'],
  ['الجزائر.icom.fake', 'xn--lgbbat1ad8j.icom.fake'],
  ['भारत.org', 'xn--h2brj9c.org'],
];

module.exports = [
  // A file inside node_modules does not warn. Its url.parse call happens
  // before any other legacy API call in this process, so a failure to
  // suppress DEP0169 is visible here and also keeps the next case empty.
  async () => {
    const root = fs.mkdtempSync(path.join(os.tmpdir(), 'ramune-url-corpus-'));
    try {
      const dir = path.join(root, 'node_modules');
      fs.mkdirSync(dir, { recursive: true });
      const file = path.join(dir, 'uses-url-parse.js');
      fs.writeFileSync(file, "module.exports = function() { require('url').parse('http://example.com/'); };\n");
      const warnings = [];
      const listener = (warning) => warnings.push(warning);
      process.on('warning', listener);
      try {
        require(file)();
        await new Promise((resolve) => setTimeout(resolve, 0));
      } finally {
        process.removeListener('warning', listener);
      }
      return warningData(warnings);
    } finally {
      fs.rmSync(root, { recursive: true, force: true });
    }
  },
  // Outside node_modules the first url.parse warns once.
  async () => {
    const warnings = [];
    const listener = (warning) => warnings.push(warning);
    process.on('warning', listener);
    try {
      url.parse('http://example.com/');
      url.parse('http://example.com/again');
      await new Promise((resolve) => setTimeout(resolve, 0));
    } finally {
      process.removeListener('warning', listener);
    }
    return warningData(warnings);
  },
  // test-url-parse-format.js: every parseTests key, its parse result, the
  // whitespace-trimmed parse, and formatting of the parsed and table objects.
  () => Object.keys(parseTests).map((input) => {
    const parsed = attempt(() => url.parse(input));
    const tableObject = Object.assign({ __proto__: null }, parseTests[input]);
    return {
      input,
      parsed,
      spaced: attempt(() => url.parse(`     	  ${input}
	`)),
      formatParsed: parsed.error === undefined ? attempt(() => url.format(url.parse(input))) : parsed,
      formatTableObject: attempt(() => url.format(tableObject)),
    };
  }),
  // The resolveObject case at the end of test-url-parse-format.js.
  () => attempt(() => url.parse('http://nodejs.org/')
    .resolveObject("jAvascript:alert(1);a='@white-listed.com'")),
  // test-url-format.js: format both the wonky string and its object.
  () => Object.keys(formatTests).map((input) => {
    const object = Object.assign({ __proto__: null }, formatTests[input]);
    delete object.href;
    return {
      input,
      string: attempt(() => url.format(input)),
      object: attempt(() => url.format(object)),
    };
  }),
  // test-url-relative.js: both vector tables through resolve and resolveObject.
  () => relativeTests.concat(relativeTests2).map((vector) => ({
    vector,
    resolved: attempt(() => url.resolve(vector[0], vector[1])),
    resolvedObject: attempt(() => url.resolveObject(vector[0], vector[1])),
  })),
  // test-url-parse-query.js: parse with parseQueryString true.
  () => Object.keys(parseTestsWithQueryString).map((input) => ({
    input,
    parsed: attempt(() => url.parse(input, true)),
  })),
  // test-url-format-whatwg.js.
  () => {
    const myURL = new URL('http://user:pass@xn--lck1c3crb1723bpq4a.com/a?a=b#c');
    const variants = [
      undefined, {},
      { auth: false }, { auth: '' }, { auth: 0 }, { auth: 1 }, { auth: {} },
      { fragment: false }, { fragment: '' }, { fragment: 0 }, { fragment: 1 }, { fragment: {} },
      { search: false }, { search: '' }, { search: 0 }, { search: 1 }, { search: {} },
      { unicode: true }, { unicode: 1 }, { unicode: {} }, { unicode: false }, { unicode: 0 },
    ];
    return {
      variants: variants.map((options) => attempt(() => url.format(myURL, options))),
      invalidOptions: [true, 1, 'test', Infinity].map((options) => attempt(() => url.format(myURL, options))),
      unicodePort: attempt(() => url.format(new URL('http://user:pass@xn--0zwm56d.com:8080/path'), { unicode: true })),
      tel: [
        attempt(() => url.format(new URL('tel:123'))),
        attempt(() => url.format(new URL('tel:123'), { unicode: true })),
      ],
      invalidIDN: attempt(() => url.format(new URL('ws:xn-ȫ'), { fragment: false, unicode: false, auth: false, search: false })),
    };
  },
  // test-url-urltooptions.js.
  () => {
    const urlObj = new URL('http://user:pass@foo.bar.com:21/aaa/zzz?l=24#test');
    const copiedUrlObj = { ...urlObj };
    return {
      ordinary: attempt(() => url.urlToHttpOptions(urlObj)),
      ipv6: attempt(() => url.urlToHttpOptions(new URL('http://[::1]:21'))),
      copied: attempt(() => url.urlToHttpOptions(copiedUrlObj)),
      invalid: attempt(() => url.urlToHttpOptions('http://127.0.0.1')),
    };
  },
  // test-url-domain-ascii-unicode.js.
  () => domainWithASCII.map(([domain, ascii]) => ({
    domain,
    ascii,
    toASCII: attempt(() => url.domainToASCII(domain)),
    asciiToUnicode: attempt(() => url.domainToUnicode(ascii)),
    roundTrip: attempt(() => url.domainToUnicode(url.domainToASCII(domain))),
  })),
  // Domain conversion edge cases and missing arguments.
  () => [
    '', 'example.com', 'xn--invalid', 'exa mple.com', '[::1]', '127.0.0.1', '0x7f.1', '名がドメイン.com',
  ].map((domain) => ({
    domain,
    ascii: attempt(() => url.domainToASCII(domain)),
    unicode: attempt(() => url.domainToUnicode(domain)),
  })).concat([
    { missingASCII: attempt(() => url.domainToASCII()) },
    { missingUnicode: attempt(() => url.domainToUnicode()) },
  ]),
  // test-url-fileurltopath.js: POSIX vectors, as strings and URL objects.
  () => fileURLToPathPosixCases.map(({ path: expectedPath, fileURL }) => ({
    fileURL,
    expectedPath,
    fromString: attempt(() => url.fileURLToPath(fileURL, { windows: false })),
    fromURL: attempt(() => url.fileURLToPath(new URL(fileURL), { windows: false })),
    buffer: attempt(() => Array.from(url.fileURLToPathBuffer(fileURL, { windows: false }))),
  })),
  // fileURLToPath validation and errors.
  () => ({
    invalidArguments: [null, undefined, 1, {}, true].map((arg) => attempt(() => url.fileURLToPath(arg))),
    scheme: attempt(() => url.fileURLToPath('https://a/b/c')),
    // Node's message names process.platform, which the case masks.
    hostPosix: maskPlatform(attempt(() => url.fileURLToPath(new URL('file://host/a'), { windows: false }))),
    hostWindows: attempt(() => url.fileURLToPath(new URL('file://host/a'), { windows: true })),
    encodedSlashPosix: attempt(() => url.fileURLToPath('file:///tmp/a%2Fb', { windows: false })),
    encodedSlashWindows: attempt(() => url.fileURLToPath('file:///C:/a%2Fb', { windows: true })),
    windowsBuffer: attempt(() => Array.from(url.fileURLToPathBuffer('file:///C:/dir/%E6%97%A5%ZZ', { windows: true }))),
    windowsUNCBuffer: attempt(() => Array.from(url.fileURLToPathBuffer('file://nas/My%20Docs/File.doc', { windows: true }))),
  }),
  // test-url-pathtofileurl.js: the POSIX vector table.
  () => pathToFileURLPosixCases.map(({ path: input, expected }) => ({
    input,
    expected,
    result: attempt(() => url.pathToFileURL(input, { windows: false }).href),
  })),
  // The Windows vector table with options.windows, which is platform-independent.
  () => pathToFileURLWindowsCases.map(({ path: input, expected }) => ({
    input,
    expected,
    result: attempt(() => url.pathToFileURL(input, { windows: true }).href),
  })),
  // UNC host validation, terminators and ignored code points.
  () => {
    const forbidden = [
      '\\\\exa mple\\share\\file.txt',
      '\\\\host name\\share\\file.txt',
      '\\\\host@name\\share\\file.txt',
      '\\\\host:name\\share\\file.txt',
      '\\\\host[name\\share\\file.txt',
      '\\\\host]name\\share\\file.txt',
    ];
    const terminators = [
      '\\\\host#name\\share\\file.txt',
      '\\\\host?name\\share\\file.txt',
      '\\\\host/name\\share\\file.txt',
      '\\\\host\nname\\share\\file.txt',
      '\\\\host\rname\\share\\file.txt',
      '\\\\host\tname\\share\\file.txt',
    ];
    return {
      forbidden: forbidden.map((input) => attempt(() => url.pathToFileURL(input, { windows: true }).href)),
      terminators: terminators.map((input) => attempt(() => url.pathToFileURL(input, { windows: true }).href)),
      missingServer: attempt(() => url.pathToFileURL('\\\\\\no-server', { windows: true })),
      missingShare: attempt(() => url.pathToFileURL('\\\\host', { windows: true })),
    };
  },
  // Non-string pathToFileURL arguments from test-url-pathtofileurl.js.
  () => [
    undefined, null, true, 42, 42n, Symbol('42'), NaN, {}, [], () => {},
    Promise.resolve('foo'), new Date(), new String('notPrimitive'),
    { toString() { return 'amObject'; } },
    { [Symbol.toPrimitive]: () => 'amObject' },
    ['\\\\', { [Symbol.toPrimitive]: () => 'blep\\blop' }],
    ['\\\\', 'blep\\blop'],
    { [Symbol.toPrimitive]: () => '\\\\blep\\blop' },
  ].map((input) => attempt(() => url.pathToFileURL(input, { windows: true }))),
  // test-url-parse-invalid-input.js.
  () => ({
    types: [undefined, null, true, false, 0.0, 0, [], {}, () => {}, Symbol('foo')]
      .map((input) => attempt(() => url.parse(input))),
    uriError: attempt(() => url.parse('http://%E0%A4%A@fail')),
    nulIPv6: attempt(() => url.parse('http://[127.0.0.1\x00c8763]:8000/')),
    badIDNA: ['℀', '＠', '­'].map((cp) => attempt(() => url.parse(`http://fail${cp}fail.com/`))),
    softHyphen: attempt(() => url.parse('http://­/bad.com/')),
    invalidValues: [
      'https://evil.com:.example.com',
      'git+ssh://git@github.com:npm/npm',
    ].map((input) => attempt(() => url.parse(input))),
  }),
  // test-url-format-invalid-input.js.
  () => ({
    invalid: [undefined, null, true, false, 0, function() {}, Symbol('foo')]
      .map((input) => attempt(() => url.format(input))),
    emptyString: attempt(() => url.format('')),
    emptyObject: attempt(() => url.format({})),
  }),
  // domainToASCII and domainToUnicode set the hostname of ws://x, so the
  // hostname state ends the domain, removes tabs and newlines, and fails
  // where the setter does; the argument becomes a string as a template
  // literal makes it.
  () => {
    const domains = [
      'example.com/path', 'exa\tmple.com', 'exa\nmple.com', 'example.com:80', 'example.com?q',
      'example.com#f', 'example.com\\x', 'user@example.com', ' example.com', 'example.com ',
      'EXAMPLE.com', 'ex%41mple.com', '%zz', '[::1]:80', '[::1', 'XN--MNCHEN-3YA.de', 'münchen.de',
      '1.2.3.4.5', 'a..b', '.', '..', 'a.', 'faß.de', '\u0000', 'a\u0000b', 'a b', ':', ':80', '/',
      '?', '#', 'é.com/x', 'xn--nxasmq6b.com', 'xn--nxasmq6b', '日本.jp', 'ab--c.com', 'xn--ls8h',
      'xn--zca.xn--zca', 'xn--zca.ß',
    ];
    const odd = { valueOf() { return 'value.com'; }, toString() { return 'string.com'; } };
    const symbol = (fn) => {
      try {
        return ['returned', fn()];
      } catch (error) {
        return [error.name, error.code === undefined ? null : error.code];
      }
    };
    return {
      domains: domains.map((domain) => [domain, url.domainToASCII(domain), url.domainToUnicode(domain)]),
      toString: [url.domainToASCII(odd), url.domainToUnicode(odd)],
      symbol: [symbol(() => url.domainToASCII(Symbol('s'))), symbol(() => url.domainToUnicode(Symbol('s')))],
    };
  },
  // Labels that begin with xn-- but are not valid Punycode: the URL
  // Standard's domain parser returns an ASCII domain lowercased whatever
  // UTS #46 says of it, as Node's URL parser does.
  () => ['xn--abc', 'xn--abc.com', 'xn--', 'xn--a', 'xn--zn7c.com', 'xn--0.com', 'xn--a-yoc'].map((domain) => ({
    domain,
    ascii: attempt(() => url.domainToASCII(domain)),
    unicode: attempt(() => url.domainToUnicode(domain)),
    unc: attempt(() => url.pathToFileURL(`\\\\${domain}\\share\\f`, { windows: true }).href),
    fromURL: attempt(() => url.fileURLToPath(`file://${domain}/x`, { windows: true })),
  })),
  // url.format of a WHATWG URL clears the components it leaves out as they
  // are, and decodes only the A-labels of the host as it is.
  () => [
    'sc:foo #bar', 'sc:foo ?q#bar', 'http://xn--nxasmq6b.com/', 'foo://xn--nxasmq6b.com/', 'foo://xn--abc/',
    'foo://XN--NXASMQ6B.com/', 'foo://%41.com/', 'http://u:p@xn--nxasmq6b.com:81/p?q#h', 'http://[::1]/',
    'file://xn--nxasmq6b.com/x', 'http://xn--zca.xn--ls8h.com/',
  ].map((href) => {
    const u = new URL(href);
    return [href, url.format(u, { fragment: false }), url.format(u, { search: false }),
      url.format(u, { unicode: true }), url.format(u, { auth: false, unicode: true })];
  }),
  // A UNC path's hostname is set as the file URL's hostname setter sets it;
  // where that fails, the error is node_url.cc's, with the path after the
  // hostname as its input and the hostname as its base.
  () => {
    const paths = [
      '\\\\exa mple\\share\\file.txt', '\\\\host:name\\share\\f', '\\\\\t\\share\\f',
      '\\\\localhost\\share\\f', '\\\\LOCALHOST\\share\\f', '\\\\[::1]\\share\\f',
      '\\\\1.2.3.4.5\\share\\f', '\\\\0x7f.1\\share\\f', '\\\\host\\', '\\\\?\\UNC\\srv\\share\\f',
      '\\\\münchen\\share\\f', '\\\\%41b\\s\\f', '\\\\a%2Fb\\s\\f', '\\\\h\u00adost\\s\\f',
    ];
    return {
      paths: paths.map((input) => {
        try {
          return ['returned', url.pathToFileURL(input, { windows: true }).href];
        } catch (error) {
          return [error.name, error.code, error.message, error.input, error.base, Object.keys(error), String(error)];
        }
      }),
      toPath: ['file://xn--nxasmq6b.com/x', 'file://h%41st/x'].map((input) => attempt(() => url.fileURLToPath(input, { windows: true }))),
    };
  },
  // options.windows as options?.windows ?? isWindows reads it; the trailing
  // separator pathToFileURL keeps is compared with the platform's; and the
  // Buffer fileURLToPathBuffer returns is over percentDecode's bytes.
  () => {
    const urls = [];
    for (const [input, options] of [['C:\\', { windows: true }], ['C:\\foo\\', { windows: true }], ['C:/foo/', { windows: true }],
      ['/a/b/', { windows: false }], ['/a/b/', { windows: 0 }], ['/a/b/', { windows: false }], ['/a/b/', { windows: false }]]) {
      urls.push(attempt(() => url.pathToFileURL(input, options).href));
    }
    // pathToFileURL adds back the '/' path.resolve takes off unless the path
    // then ends with path.sep, the platform's separator: 'C:\\' ends with
    // win32's, so Node on win32 gives file:///C:/ where the fixture, recorded
    // where path.sep is '/', has file:///C://.
    if (process.platform === 'win32' && urls[0].value === 'file:///C:/') urls[0] = { value: 'file:///C://' };
    const paths = [{ windows: false }, { windows: 0 }, { windows: false }, { windows: false }, { windows: false }]
      .map((options) => attempt(() => url.fileURLToPath('file:///a/b', options)));
    const buffers = [['file:///a%20b%2', false], ['file:///a/b', false], ['file://nas/x%41y', true], ['file:///C:/x%E6%97%A5', true]]
      .map(([input, windows]) => {
        const b = url.fileURLToPathBuffer(input, { windows });
        // Where a Buffer is in the pool depends on what was allocated before.
        const pooled = b.buffer.byteLength > 1024;
        return [input, pooled ? 'pool' : b.byteOffset, pooled ? 'pool' : b.buffer.byteLength, b.length, Array.from(b)];
      });
    const options = url.urlToHttpOptions({
      hostname: 'h', pathname: { valueOf() { return 'V'; }, toString() { return 'S'; } }, port: '', search: '',
      protocol: 'http:', hash: '', href: 'x',
    });
    return { urls, paths, buffers, path: options.path };
  },
  // The errors of URL: node_url.cc's TypeError with code, input and base for
  // a URL that does not parse; Node's own errors for missing arguments and
  // the href setter; and the conversion of URL.parse's and URL.canParse's
  // arguments, which throws for a Symbol.
  () => {
    function info(fn) {
      try {
        const value = fn();
        return ['returned', value === null || typeof value !== 'object' ? value : String(value)];
      } catch (e) {
        return [e.name, e.code === undefined ? null : e.code, e.message, Object.keys(e), e.input === undefined ? null : e.input,
          'base' in e ? e.base : null, String(e), e instanceof TypeError, e.constructor === TypeError];
      }
    }
    const setHref = (value) => () => { new URL('http://a.com').href = value; };
    return [
      info(() => new URL('bad')),
      info(() => new URL('bad', 'also bad')),
      info(() => new URL('http://[', 'http://a.com')),
      info(() => new URL('bad', undefined)),
      info(() => new URL('bad', null)),
      info(() => new URL('bad', { toString() { return 'x:'; } })),
      info(() => new URL('\ud800')),
      info(() => new URL()),
      info(() => new URL(Symbol('s'))),
      info(() => new URL('http://a', Symbol('s'))),
      info(setHref('bad')),
      info(setHref('\ud800bad')),
      info(setHref(Symbol('s'))),
      info(() => URL.parse()),
      info(() => URL.parse('bad')),
      info(() => URL.parse(undefined)),
      info(() => URL.parse(Symbol('s'))),
      info(() => URL.parse('a', Symbol('s'))),
      info(() => URL.parse('/x', 'http://h').href),
      info(() => URL.parse('http://h/') instanceof URL),
      info(() => URL.canParse()),
      info(() => URL.canParse(Symbol('s'))),
      info(() => URL.canParse('a', 'http://x')),
      info(() => URL.canParse(undefined)),
      info(() => URL.createObjectURL()),
      info(() => URL.createObjectURL('x')),
      info(() => URL.revokeObjectURL()),
      info(() => URL.revokeObjectURL(1)),
    ];
  },
  // The errors of URLSearchParams: Node's own for missing arguments, the
  // callback, the receiver and the pairs; and the record conversion, which
  // reads the own enumerable keys, symbols too.
  () => {
    function info(fn) {
      try {
        const value = fn();
        return ['returned', value === null || typeof value !== 'object' ? value : String(value)];
      } catch (e) {
        return [e.name, e.code === undefined ? null : e.code, e.message, Object.keys(e), String(e)];
      }
    }
    const sp = () => new URLSearchParams('a=1&b=2');
    const proto = URLSearchParams.prototype;
    const hidden = Object.defineProperty({ shown: '1' }, 'hidden', { value: '2', enumerable: false });
    return [
      info(() => sp().append()),
      info(() => sp().append('a')),
      info(() => sp().delete()),
      info(() => sp().get()),
      info(() => sp().getAll()),
      info(() => sp().has()),
      info(() => sp().set('a')),
      info(() => sp().forEach()),
      info(() => sp().forEach(1)),
      info(() => sp().forEach({})),
      info(() => proto.append.call({}, 'a', 'b')),
      info(() => proto.append.call({})),
      info(() => proto.get.call(null, 'a')),
      info(() => proto.forEach.call({}, () => {})),
      info(() => proto.toString.call({})),
      info(() => new URLSearchParams([[1]])),
      info(() => new URLSearchParams([[1, 2, 3]])),
      info(() => new URLSearchParams([1])),
      info(() => new URLSearchParams([null])),
      info(() => new URLSearchParams(['ab'])),
      info(() => new URLSearchParams({ [Symbol.iterator]: 1 })),
      info(() => new URLSearchParams(Symbol('s'))),
      info(() => new URLSearchParams({ [Symbol('k')]: 'v' })),
      info(() => new URLSearchParams(hidden).toString()),
      info(() => new URLSearchParams({ b: '1', a: '2', 1: '3' }).toString()),
      info(() => new URLSearchParams(JSON.parse('{"__proto__":"p","b":"2"}')).toString()),
      info(() => new URLSearchParams({ '\ud800': '1', b: '2', '\ufffd': '3' }).toString()),
    ];
  },
];
