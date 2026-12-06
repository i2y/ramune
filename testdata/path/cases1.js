// Differential cases for Node.js's path module, run by testdata/buffer/run.js:
// every function of path.posix and path.win32 over the same inputs. resolve
// and relative resolve from a fixed directory, and their use of the working
// directory is checked as relations, so that the results hold in any
// directory; an error message that shows the working directory shows <cwd>.
'use strict';
const path = require('path');

const cwd = process.cwd();
const winCwd = path.win32.resolve(cwd);
function mask(value) {
  if (typeof value === 'string') return value.split(winCwd).join('<cwd>').split(cwd).join('<cwd>');
  if (Array.isArray(value)) return value.map(mask);
  if (value !== null && typeof value === 'object') {
    const out = {};
    for (const key of Object.keys(value)) out[key] = mask(value[key]);
    return out;
  }
  return value;
}

function attempt(fn) {
  try {
    return { value: mask(fn()) };
  } catch (e) {
    return { error: e.name, code: e.code === undefined ? null : e.code, message: mask(String(e.message)) };
  }
}

const inputs = [
  '', '.', '..', '/', '//', '///', '/a', 'a', 'a/', 'a//b', '/a/b/c/', '///a//b/',
  'a/b/../c', 'a/./b', './a', '../a/b', '../../', '/..', '/../a', 'a/..', 'a/../..',
  'file.txt', '.bashrc', '.bashrc.txt', 'a.b.c', 'dir/.hidden', 'x/y.', 'x/y..', '..a',
  'a..', '.a.', 'é/ü.ß', 'a\\b', 'a\\b\\', '\\a', '\\\\', 'C:', 'C:.', 'C:..', 'C:a',
  'C:\\', 'C:/', 'C:\\a\\..\\b', 'c:/a/b/', 'C:\\a\\b\\c.d', '\\\\server', '\\\\server\\',
  '\\\\server\\share', '\\\\server\\share\\', '\\\\server\\share\\x\\y', '//server/share/x',
  '\\\\?\\C:\\a', '\\\\.\\pipe\\name', 'a:b', 'con', 'C:con', '/a/b\0c',
];
const pairs = [];
for (const a of ['', '.', '/', 'a', '/a/b', 'a/b', '../c', 'C:\\x', 'C:', '\\\\s\\h\\p', 'C:\\x\\y']) {
  for (const b of ['', '.', '..', 'b', '/b', 'b/../c', 'C:\\z', 'D:', '\\\\s\\h\\q', '/a/b/c']) pairs.push([a, b]);
}

const cases = [];
function add(fn) { cases.push(fn); }
const base = { posix: '/base/dir', win32: 'C:\\base\\dir' };

for (const flavor of ['posix', 'win32']) {
  const p = path[flavor];
  const from = base[flavor];
  // A win32 path on another drive than the fixed directory's resolves from
  // that drive's working directory (process.env['=D:'] or the process's).
  const fixed = (x) => flavor === 'posix' || !/^[A-Za-z]:/.test(x) || /^[Cc]:/.test(x);
  const fixedInputs = inputs.filter(fixed);
  const fixedPairs = pairs.filter(([a, b]) => fixed(a) && fixed(b));
  for (const name of ['normalize', 'isAbsolute', 'dirname', 'basename', 'extname', 'parse']) {
    add(() => inputs.map((input) => [input, attempt(() => p[name](input))]));
  }
  add(() => fixedInputs.map((input) => [input,
    attempt(() => p.toNamespacedPath(input === '' || p.isAbsolute(input) ? input : p.join(from, input)))]));
  add(() => inputs.map((input) => [input, attempt(() => p.basename(input, '.txt')), attempt(() => p.basename(input, 'c')),
    attempt(() => p.basename(input, input))]));
  add(() => fixedInputs.map((input) => [input, attempt(() => p.resolve(from, input)), attempt(() => p.resolve('/x', input))]));
  add(() => inputs.map((input) => [input, attempt(() => p.resolve(input) === p.resolve(process.cwd(), input))]));
  add(() => pairs.map(([a, b]) => [a, b, attempt(() => p.join(a, b)), attempt(() => p.join(a, b, '..', 'z'))]));
  add(() => fixedPairs.map(([a, b]) => [a, b, attempt(() => p.resolve(from, a, b))]));
  add(() => fixedPairs.map(([a, b]) => {
    const fa = p.resolve(from, a);
    const fb = p.resolve(from, b);
    return [a, b, attempt(() => p.relative(fa, fb)), attempt(() => p.relative(fb, fa))];
  }));
  add(() => pairs.map(([a, b]) => [a, b, attempt(() => p.resolve(a, b) === p.resolve(process.cwd(), a, b)),
    attempt(() => p.relative(a, b) === p.relative(p.resolve(a), p.resolve(b)))]));
  add(() => [
    {}, { root: '/' }, { dir: 'a' }, { base: 'b.c' }, { name: 'n', ext: 'e' }, { name: 'n', ext: '.e' },
    { dir: '/x', base: 'y', name: 'ignored', ext: '.ignored' }, { root: 'C:\\', dir: 'C:\\', base: 'f' },
    { root: '/', dir: '/', name: 'n' }, { dir: 'd', name: 'n', ext: '' },
  ].map((object) => attempt(() => p.format(object))));
  add(() => [
    ['a/b.js', '**/*.js'], ['a/b.js', '*.js'], ['a\\b.js', '**/*.js'], ['/x/y', '/x/*'], ['.hidden', '*'],
    ['a/b', 'a/{b,c}'], ['abc', 'a?c'], ['ABC', 'abc'], ['C:\\a\\b', 'C:/a/*'],
  ].map(([target, pattern]) => attempt(() => p.matchesGlob(target, pattern))));
  add(() => ({
    sep: p.sep, delimiter: p.delimiter, posix: p.posix === path.posix, win32: p.win32 === path.win32,
    makeLong: p._makeLong === p.toNamespacedPath,
  }));
  // Arguments of the wrong type.
  add(() => [
    attempt(() => p.join('a', 1)), attempt(() => p.resolve(null)), attempt(() => p.normalize({})),
    attempt(() => p.isAbsolute(undefined)), attempt(() => p.dirname(1)), attempt(() => p.basename('a', 1)),
    attempt(() => p.extname(Symbol.iterator)), attempt(() => p.relative('a', 2)), attempt(() => p.parse(true)),
    attempt(() => p.format(null)), attempt(() => p.format('x')), attempt(() => p.toNamespacedPath(1)),
    attempt(() => p.matchesGlob(1, 'a')), attempt(() => p.matchesGlob('a', 1)),
  ]);
}

// The module itself.
add(() => ({
  same: require('path') === path.posix || require('path') === path.win32,
  posixModule: require('path/posix') === path.posix,
  win32Module: require('path/win32') === path.win32,
  nodeScheme: require('node:path') === path,
  keys: Object.keys(path).sort(),
}));

module.exports = cases;
