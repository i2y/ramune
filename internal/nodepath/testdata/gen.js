// Writes node.json: what Node's path.posix and path.win32 give for the
// inputs below, for the differential test of package nodepath. Run it with
// the Node version lib/path.js is from (v26.14.0):
//
//   node internal/nodepath/testdata/gen.js > internal/nodepath/testdata/node.json
//
// resolve reads the working directory: process.cwd() and, for path.win32,
// the drives' directories in process.env['=X:']. Both are replaced with the
// fixed values below, so that the results hold on any machine.
'use strict';
const path = require('path');

const cwd = { posix: '/fixed/cwd', win32: 'C:\\fixed\\cwd' };
// D: has a directory, E:'s is on another drive (so Node takes E:'s root),
// F: has none (so Node takes process.cwd(), which is on C:, and then F:'s
// root), G:'s differs in case only, and H:'s is a UNC path.
const env = {
  '=D:': 'D:\\dcwd',
  '=E:': 'C:\\elsewhere',
  '=G:': 'g:\\lower',
  '=H:': '\\\\srv\\share\\h',
};

// Single paths: those of testdata/path/cases1.js and more.
const inputs = [
  '', '.', '..', '/', '//', '///', '/a', 'a', 'a/', 'a//b', '/a/b/c/', '///a//b/',
  'a/b/../c', 'a/./b', './a', '../a/b', '../../', '/..', '/../a', 'a/..', 'a/../..',
  'file.txt', '.bashrc', '.bashrc.txt', 'a.b.c', 'dir/.hidden', 'x/y.', 'x/y..', '..a',
  'a..', '.a.', 'é/ü.ß', 'a\\b', 'a\\b\\', '\\a', '\\\\', 'C:', 'C:.', 'C:..', 'C:a',
  'C:\\', 'C:/', 'C:\\a\\..\\b', 'c:/a/b/', 'C:\\a\\b\\c.d', '\\\\server', '\\\\server\\',
  '\\\\server\\share', '\\\\server\\share\\', '\\\\server\\share\\x\\y', '//server/share/x',
  '\\\\?\\C:\\a', '\\\\.\\pipe\\name', 'a:b', 'con', 'C:con', '/a/b\0c',
  // Dots and separators.
  '...', '.a', 'a.', '../..', 'a/b/../../..', './.', '/./', '/../', '/a/b//', 'a//',
  '\\', '/\\', '\\/', '\\\\\\', '\\/a\\b', '///a', '.\\a', '..\\a', 'a\\..\\..\\b',
  '/a/.b', '/a/b.', '/a/..b', 'a/.../b', '.../a', '/.', '/..', '//.', '//..', '//a',
  '//a/b', '/a/b/..', '/a/b/../', 'a/b/./', 'x.y/', 'x.y//', '.x/', '..x/', 'a..b',
  // Drives.
  'c:', 'C:\\..', 'C:\\..\\..', 'C:a\\..', 'C:..\\a', 'C:/a/../..', 'c:a/b', '1:',
  '1:\\a', 'é:', 'é:\\x', 'Ä:\\x', 'C:a:b', 'C::', 'Z:', 'z:\\', 'C:\\\\', 'C://a',
  // UNC paths and device roots.
  '\\\\server\\share\\..', '\\\\server\\share\\..\\..', '\\\\server\\\\share', '//s//h/x',
  '\\\\?\\UNC\\server\\share\\x', '\\\\.\\', '\\\\?\\', '\\\\.', '\\\\?', '\\\\.\\x',
  '\\\\?\\x', '\\\\a', '\\\\a\\', '\\\\a\\\\', '\\\\a\\b\\', '\\\\?\\C:', '\\\\.\\C:\\a',
  '\\/server\\share', '/\\server/share\\x',
  // Colons and reserved device names.
  'a:', ':a', ':', '::', 'a:\\b', 'a:/', 'ab:c:d', 'x/y:z', 'a:b:\\', 'a\\b:c', 'a:b\\c:',
  'CON', 'CONx', 'CON:', 'con:', 'CON:x', 'CON:\\x', 'COM1', 'COM1:', 'com1:x',
  'COM0:', 'COM10:', 'LPT9:', 'LPT¹:', 'COM²:', 'lpt³:x', 'NUL.txt', 'nul:', 'NULx',
  'AUX:', 'prn:', 'PRN', 'PRNx', 'a\\CON:b', 'C:\\CON:', 'C:CON:', 'CON\\x', 'x:CON',
  'CONé', 'CON😀', 'NULé:', 'COMé:', '\\\\?\\COM1:', '\\\\.\\COM1:', '\\\\?\\COM1:\\x',
  '\\\\.\\CON:x', '\\\\?\\NUL', '\\\\?\\a:b', 'ıON:', 'ſ', 'conﬀ:',
  // Other characters.
  'é', '😀', 'a/😀/..', 'ü\\é.txt', 'a/é.', '/é/../ü', '😀.😀', '.😀', 'é..', '\0', 'a\0b/..',
];

// Argument lists for join and resolve.
const lists = [[], [''], ['.'], ['', ''], ['.', '.'], ['', '.']];
for (const input of inputs) lists.push([input]);
const firsts = ['', '.', '/', 'a', '/a/b', 'a/b', '../c', 'C:\\x', 'C:', '\\\\s\\h\\p', 'C:\\x\\y',
  'D:', 'd:x', 'E:x', 'F:', 'G:x', 'H:x', '//s/h', '\\x', 'C:..', '\\\\?\\C:\\a'];
const seconds = ['', '.', '..', 'b', '/b', 'b/../c', 'C:\\z', 'D:', '\\\\s\\h\\q', '/a/b/c',
  'c:y', 'E:', 'f:z', 'G:', 'H:', 'D:\\abs', '\\\\', '..\\..\\..', 'x/', 'CON:', 'é'];
for (const a of firsts) {
  for (const b of seconds) lists.push([a, b]);
}
lists.push(
  ['/a', '/b', 'c'], ['a', '/b', '../c'], ['C:\\a', 'D:b', 'c:d'], ['D:\\a', 'C:b', 'd:c'],
  ['C:', 'D:', 'E:'], ['x', 'y', 'z'], ['/', '/', '/'], ['', '', 'a'], ['a', '', ''],
  ['\\\\s\\h', 'C:x', 'y'], ['C:x', '\\\\s\\h', 'y'], ['\\x', 'C:y'], ['C:y', '\\x'],
  ['//', 'server', 'share'], ['//server', 'share'], ['\\\\\\server', 'share'],
  ['//', '/a'], ['/', '//a'], ['a', 'CON:', 'b'], ['COM1:', 'x'], ['a\\', '\\b'],
  ['D:x', 'D:y', 'D:z'], ['d:', 'D:x'], ['G:', 'g:y'], ['H:', 'x'], ['E:', 'x', '..'],
);

// Directories that are empty or not absolute: where Node's resolve handles
// a relative working directory. Off Windows, path.win32.resolve turns the
// forward slashes of a directory it returns as it is into backslashes,
// which package nodepath (as on Windows) does not, so win32's have none.
const oddCwds = { posix: ['', 'rel/cwd', 'rel\\cwd'], win32: ['', 'rel\\cwd'] };
const oddLists = [[], ['.'], ['a'], ['a', '..'], ['/a'], ['C:a'], ['D:x'], ['\\\\s\\h\\p']];

function withEnvironment(flavor, directory, fn) {
  const savedCwd = process.cwd;
  const savedEnv = Object.getOwnPropertyDescriptor(process, 'env');
  process.cwd = () => directory;
  Object.defineProperty(process, 'env', { value: { ...env }, configurable: true, writable: true });
  try {
    return fn();
  } finally {
    process.cwd = savedCwd;
    Object.defineProperty(process, 'env', savedEnv);
  }
}

function results(flavor) {
  const p = path[flavor];
  const out = {};
  for (const name of ['normalize', 'isAbsolute', 'dirname', 'basename', 'extname']) {
    out[name] = inputs.map((input) => [input, p[name](input)]);
  }
  out.join = lists.map((args) => [args, p.join(...args)]);
  out.resolve = withEnvironment(flavor, cwd[flavor], () => lists.map((args) => [args, p.resolve(...args)]));
  out.oddCwd = [];
  for (const directory of oddCwds[flavor]) {
    const resolved = withEnvironment(flavor, directory, () => oddLists.map((args) => [args, p.resolve(...args)]));
    out.oddCwd.push([directory, resolved]);
  }
  return out;
}

// The JSON has one entry of each list on a line, so that a change shows as
// the lines it touches.
function formatLists(object, indent) {
  const keys = Object.keys(object);
  return keys.map((key, i) => {
    const entries = object[key].map((entry) => indent + '  ' + JSON.stringify(entry));
    const comma = i < keys.length - 1 ? ',' : '';
    return `${indent}${JSON.stringify(key)}: [\n${entries.join(',\n')}\n${indent}]${comma}`;
  }).join('\n');
}

const lines = [
  '{',
  `  "node": ${JSON.stringify(process.version)},`,
  `  "cwd": ${JSON.stringify(cwd)},`,
  `  "env": ${JSON.stringify(env)},`,
  '  "posix": {', formatLists(results('posix'), '    '), '  },',
  '  "win32": {', formatLists(results('win32'), '    '), '  }',
  '}',
];
process.stdout.write(lines.join('\n') + '\n');
