// Differential cases for Node.js module resolution, run by testdata/buffer/run.js.
// Every fixture is built under one temporary root, and paths in results are masked as
// <root> so that the results hold on any machine.
'use strict';
const fs = require('fs');
const path = require('path');
const os = require('os');
const url = require('url');
const { createRequire } = require('module');

const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'ramune-resolve-')));
const rootURL = url.pathToFileURL(root).href;

// A message may quote a path with JSON.stringify (an "exports" target), which
// escapes each backslash of a win32 path.
const rootJSON = JSON.stringify(root).slice(1, -1);

function mask(value) {
  if (typeof value === 'string') {
    const masked = value
      .split(rootURL).join('file://<root>')
      .split(rootURL.slice('file://'.length)).join('<root>')
      .split(rootJSON).join('<root>')
      .split(root).join('<root>');
    // Separators after a masked root are path separators Node prints with
    // '\\' on win32, escaped as '\\\\' in a JSON string; the masked form uses
    // '/' on every platform.
    return process.platform === 'win32' ? masked.replace(/(<root>)([^\s'"]*)/g, (m, base, rest) => base + rest.replace(/\\\\|\\/g, '/')) : masked;
  }
  if (Array.isArray(value)) return value.map(mask);
  if (value !== null && typeof value === 'object') {
    const proto = Object.getPrototypeOf(value);
    if (proto === Object.prototype || proto === null) {
      const out = {};
      for (const key of Object.keys(value)) out[key] = mask(value[key]);
      return out;
    }
  }
  return value;
}

function write(rel, text) {
  const file = path.join(root, rel);
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, text);
}
function json(rel, value) {
  write(rel, JSON.stringify(value, null, 2));
}
function link(target, rel, type) {
  const file = path.join(root, rel);
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.symlinkSync(target, file, type);
}
function inCase(dir, rel) {
  return path.relative(root, path.join(dir, rel));
}
function writeIn(dir, rel, text) {
  write(inCase(dir, rel), text);
}
function jsonIn(dir, rel, value) {
  json(inCase(dir, rel), value);
}

const CJS = 'module.exports = __filename;';
const ESM_FILE = Symbol('es-module-file');
function esm(rel) {
  return 'export default ' + JSON.stringify(rel) + ';';
}
function posixRel(dir, file) {
  return path.relative(dir, file).split(path.sep).join('/');
}
function writeCJS(dir, rel) {
  writeIn(dir, rel, CJS);
}
function writeESM(dir, rel) {
  writeIn(dir, rel, esm(rel));
}
function writeFiles(dir, files) {
  for (const rel of Object.keys(files || {})) {
    const value = files[rel];
    writeIn(dir, rel, value === ESM_FILE ? esm(rel) : value);
  }
}
function writePackage(dir, name, config, files) {
  const base = path.join(dir, 'node_modules', name);
  if (config !== undefined) jsonIn(base, 'package.json', config);
  for (const rel of Object.keys(files || {})) {
    const value = files[rel];
    const file = path.join(base, rel);
    writeIn(base, rel, value === ESM_FILE ? esm(posixRel(dir, file)) : value);
  }
  return base;
}

// The parent is cut so requireStack contains fixture modules only, never this corpus or
// the harness. Otherwise the probe is exactly the resolution probe used by every case.
const PROBE = `module.parent = null;
module.exports = {
  require: (s) => require(s),
  resolve: (s, options) => require.resolve(s, options),
  paths: (s) => require.resolve.paths(s),
  import: (s) => import(s),
};
`;
function loadProbe(dir) {
  writeIn(dir, 'app/probe.js', PROBE);
  return require(path.join(dir, 'app/probe.js'));
}
function setupPackage(dir, name, config, files) {
  writePackage(dir, name, config, files);
  return loadProbe(dir);
}
function setupExports(dir, exports, files, extra) {
  return setupPackage(dir, 'pkg', Object.assign({ name: 'pkg' }, extra, { exports }), files);
}
function setupImports(dir, imports, files, extra) {
  jsonIn(dir, 'package.json', Object.assign({ name: 'importer' }, extra, { imports }));
  writeFiles(dir, files || {});
  return loadProbe(dir);
}
async function imported(probe, specifier) {
  const ns = await probe.import(specifier);
  return ns.default;
}
function staticEntry(specifier) {
  return 'import x from ' + JSON.stringify(specifier) + '; export default x;';
}
function failure(e) {
  if (e === null || typeof e !== 'object') {
    return { name: null, code: null, message: mask(String(e)) };
  }
  const out = {
    name: e.name,
    code: e.code === undefined ? null : e.code,
    message: mask(String(e.message)),
  };
  for (const key of ['path', 'requestPath', 'url', 'requireStack']) {
    if (Object.prototype.hasOwnProperty.call(e, key) && e[key] !== undefined) out[key] = mask(e[key]);
  }
  return out;
}

// DEP0151's message quotes the resolved file relative to the package, which
// Node prints with '\\' separators on win32; the masked form uses '/'.
function maskWarning(message) {
  const masked = mask(message);
  if (process.platform !== 'win32') return masked;
  return masked.replace(/(resolved file at "|resolving the main entry point ")([^"]*)/, (m, before, file) => before + file.replace(/\\/g, '/'));
}

let warnings = [];
process.on('warning', (warning) => {
  warnings.push({
    code: warning.code === undefined ? null : warning.code,
    name: warning.name,
    message: maskWarning(String(warning.message)),
  });
});
function test(name, body) {
  return async function runCase() {
    warnings = [];
    const dir = path.join(root, name);
    let result;
    try {
      result = mask(await body(dir));
    } catch (e) {
      result = failure(e);
    }
    await new Promise((resolve) => setImmediate(resolve));
    const seen = warnings;
    warnings = [];
    return { result, warnings: seen };
  };
}
const cases = [];
function add(name, body) {
  cases.push(test(name, body));
}

// require.resolve.paths('bare') necessarily continues above the temporary root. Returning
// those entries would expose machine-dependent absolute paths, so the corpus returns the
// deterministic prefix inside <root> and whether lookup continues outside it.
function lookupPaths(paths) {
  if (paths === null) return null;
  const inside = [];
  for (const entry of paths) {
    if (entry !== root && !entry.startsWith(root + path.sep)) break;
    inside.push(entry);
  }
  return { inside, continuesOutsideRoot: inside.length < paths.length };
}

// Resolution table helpers. The names in the tables are fixed; every entry still gets its
// own fixture directory of the same name.
function X(exports, files, extra) {
  return { kind: 'exports', exports, files, extra };
}
function P(config, files, name) {
  return { kind: 'package', name: name || 'pkg', config, files };
}
function I(imports, files, extra) {
  return { kind: 'imports', imports, files, extra };
}
function setupSpec(dir, spec) {
  if (spec.kind === 'exports') return setupExports(dir, spec.exports, spec.files, spec.extra);
  if (spec.kind === 'imports') return setupImports(dir, spec.imports, spec.files, spec.extra);
  return setupPackage(dir, spec.name, spec.config, spec.files);
}
function resolution(name, spec, request, how) {
  add(name, async (dir) => {
    const p = setupSpec(dir, spec);
    if (how === 'require') return p.require(request);
    if (how === 'import') return imported(p, request);
    return p.resolve(request);
  });
}
function resolutions(entries) {
  for (const [name, spec, request, how] of entries) resolution(name, spec, request || 'pkg', how);
}
function setupFiles(dir, files) {
  writeFiles(dir, files);
  return loadProbe(dir);
}

// Relative and absolute requests: files, extension probing, directories and mains.
add('rel-exact-file', async (dir) => setupFiles(dir, { 'app/exact.js': CJS }).require('./exact.js'));
add('rel-extensionless-file-beats-js', async (dir) => setupFiles(dir, { 'app/exact': CJS, 'app/exact.js': CJS }).resolve('./exact'));
add('rel-extension-order-js-json-node', async (dir) => setupFiles(dir, {
  'app/target.js': CJS, 'app/target.json': JSON.stringify({ kind: 'json' }), 'app/target.node': 'not an addon',
}).resolve('./target'));
add('rel-extension-order-json-node', async (dir) => setupFiles(dir, {
  'app/target.json': JSON.stringify({ kind: 'json' }), 'app/target.node': 'not an addon',
}).resolve('./target'));
add('rel-extension-order-node', async (dir) => setupFiles(dir, { 'app/target.node': 'not an addon' }).resolve('./target'));
add('rel-file-beats-directory', async (dir) => setupFiles(dir, { 'app/thing.js': CJS, 'app/thing/index.js': CJS }).resolve('./thing'));
add('rel-directory-index-js', async (dir) => setupFiles(dir, {
  'app/dir/index.js': CJS, 'app/dir/index.json': JSON.stringify({ kind: 'json' }), 'app/dir/index.node': 'not an addon',
}).resolve('./dir'));
add('rel-directory-index-json', async (dir) => setupFiles(dir, {
  'app/dir/index.json': JSON.stringify({ kind: 'json' }), 'app/dir/index.node': 'not an addon',
}).resolve('./dir'));
add('rel-directory-index-node', async (dir) => setupFiles(dir, { 'app/dir/index.node': 'not an addon' }).resolve('./dir'));
add('rel-package-main-exact', async (dir) => {
  jsonIn(dir, 'app/pack/package.json', { main: 'entry.js' });
  writeCJS(dir, 'app/pack/entry.js');
  return loadProbe(dir).require('./pack');
});
add('rel-package-main-no-extension', async (dir) => {
  jsonIn(dir, 'app/pack/package.json', { main: 'entry' });
  writeCJS(dir, 'app/pack/entry.js');
  return loadProbe(dir).resolve('./pack');
});
add('rel-package-main-json-extension', async (dir) => {
  jsonIn(dir, 'app/pack/package.json', { main: 'data' });
  jsonIn(dir, 'app/pack/data.json', { kind: 'json' });
  return loadProbe(dir).resolve('./pack');
});
add('rel-package-main-directory-index', async (dir) => {
  jsonIn(dir, 'app/pack/package.json', { main: 'sub' });
  writeCJS(dir, 'app/pack/sub/index.js');
  return loadProbe(dir).resolve('./pack');
});
add('rel-package-main-directory-index-json', async (dir) => {
  jsonIn(dir, 'app/pack/package.json', { main: 'sub' });
  jsonIn(dir, 'app/pack/sub/index.json', { kind: 'json' });
  return loadProbe(dir).resolve('./pack');
});
add('rel-package-main-beats-index', async (dir) => {
  jsonIn(dir, 'app/pack/package.json', { main: 'other.js' });
  writeCJS(dir, 'app/pack/other.js');
  writeCJS(dir, 'app/pack/index.js');
  return loadProbe(dir).resolve('./pack');
});
add('rel-package-main-missing-index-fallback', async (dir) => {
  jsonIn(dir, 'app/pack/package.json', { main: 'missing.js' });
  writeCJS(dir, 'app/pack/index.js');
  return loadProbe(dir).resolve('./pack');
});
add('rel-package-main-missing-no-index', async (dir) => {
  jsonIn(dir, 'app/pack/package.json', { main: 'missing.js' });
  return loadProbe(dir).require('./pack');
});
add('rel-package-main-empty-string', async (dir) => {
  jsonIn(dir, 'app/pack/package.json', { main: '' });
  writeCJS(dir, 'app/pack/index.js');
  return loadProbe(dir).resolve('./pack');
});
add('rel-request-trailing-slash', async (dir) => setupFiles(dir, { 'app/dir/index.js': CJS }).resolve('./dir/'));
add('rel-request-dot', async (dir) => setupFiles(dir, { 'app/index.js': CJS }).resolve('.'));
add('rel-request-dot-slash', async (dir) => setupFiles(dir, { 'app/index.js': CJS }).resolve('./'));
add('rel-request-dotdot', async (dir) => setupFiles(dir, { 'index.js': CJS }).resolve('..'));
add('rel-request-dotdot-slash', async (dir) => setupFiles(dir, { 'index.js': CJS }).resolve('../'));
add('rel-request-normalizes-dotdot', async (dir) => setupFiles(dir, {
  'app/file.js': CJS, 'app/sub/placeholder.js': '',
}).resolve('./sub/../file.js'));
add('rel-absolute-exact-file', async (dir) => {
  writeCJS(dir, 'app/abs.js');
  return loadProbe(dir).require(path.join(dir, 'app/abs.js'));
});
add('rel-absolute-extension-probing', async (dir) => {
  writeCJS(dir, 'app/abs.js');
  return loadProbe(dir).resolve(path.join(dir, 'app/abs'));
});
add('rel-absolute-directory', async (dir) => {
  writeCJS(dir, 'app/dir/index.js');
  return loadProbe(dir).resolve(path.join(dir, 'app/dir'));
});
add('rel-missing-file-error', async (dir) => loadProbe(dir).require('./missing'));
add('rel-missing-exact-file-error', async (dir) => loadProbe(dir).require('./missing.js'));
add('rel-empty-directory-error', async (dir) => {
  writeIn(dir, 'app/empty/.keep', '');
  return loadProbe(dir).require('./empty');
});
add('rel-json-exact-resolve', async (dir) => setupFiles(dir, {
  'app/data.json': JSON.stringify({ kind: 'json' }),
}).resolve('./data.json'));

// Bare specifiers: node_modules lookup, scoped packages, subpaths and builtins.
add('bare-node-modules-nearest-wins', async (dir) => setupFiles(dir, {
  'app/node_modules/foo/index.js': CJS,
  'node_modules/foo/index.js': CJS,
}).resolve('foo'));
add('bare-node-modules-parent', async (dir) => setupFiles(dir, { 'node_modules/foo/index.js': CJS }).resolve('foo'));
add('bare-scoped-package', async (dir) => setupFiles(dir, { 'node_modules/@scope/pkg/index.js': CJS }).resolve('@scope/pkg'));
add('bare-scoped-package-subpath', async (dir) => setupFiles(dir, {
  'node_modules/@scope/pkg/lib/file.js': CJS,
}).resolve('@scope/pkg/lib/file.js'));
add('bare-package-no-package-json', async (dir) => setupFiles(dir, { 'node_modules/foo/index.js': CJS }).require('foo'));
resolutions([
  ['bare-package-empty-package-json', P({}, { 'index.js': CJS }, 'foo'), 'foo'],
  ['bare-package-main', P({ main: 'custom.js' }, { 'custom.js': CJS }, 'foo'), 'foo', 'require'],
  ['bare-package-main-no-extension', P({ main: 'custom' }, { 'custom.js': CJS }, 'foo'), 'foo'],
  ['bare-package-main-missing-index-fallback', P({ main: 'missing.js' }, { 'index.js': CJS }, 'foo'), 'foo'],
  ['bare-package-main-missing-no-index', P({ main: 'missing.js' }, {}, 'foo'), 'foo'],
  ['bare-package-index-json', P({}, { 'index.json': JSON.stringify({ kind: 'json' }) }, 'foo'), 'foo'],
  ['bare-subpath-exact', P({}, { 'lib/file.js': CJS }, 'foo'), 'foo/lib/file.js'],
  ['bare-subpath-extension-probing', P({}, { 'lib/file.js': CJS }, 'foo'), 'foo/lib/file'],
  ['bare-subpath-json-extension-probing', P({}, { 'lib/data.json': JSON.stringify({ kind: 'json' }) }, 'foo'), 'foo/lib/data'],
  ['bare-subpath-directory-index', P({}, { 'lib/index.js': CJS }, 'foo'), 'foo/lib'],
  ['bare-subpath-nested-package-main', P({}, {
    'lib/package.json': JSON.stringify({ main: 'entry.js' }), 'lib/entry.js': CJS,
  }, 'foo'), 'foo/lib'],
]);
add('bare-builtin-shadowed-by-package', async (dir) => setupFiles(dir, { 'node_modules/fs/index.js': CJS }).resolve('fs'));
add('bare-builtin-name-with-trailing-slash', async (dir) => setupFiles(dir, { 'node_modules/fs/index.js': CJS }).resolve('fs/'));
add('bare-builtin-node-scheme', async (dir) => loadProbe(dir).resolve('node:path'));
add('bare-builtin-plain', async (dir) => loadProbe(dir).resolve('path'));
add('bare-unknown-node-scheme', async (dir) => loadProbe(dir).require('node:no-such-builtin'));
add('bare-package-not-found', async (dir) => loadProbe(dir).require('no-such-package'));
add('bare-scoped-package-not-found', async (dir) => loadProbe(dir).require('@scope/no-such-package'));
add('bare-hash-package-in-node-modules', async (dir) => setupFiles(dir, { 'node_modules/#cjs/index.js': CJS }).resolve('#cjs'));
resolutions([
  ['bare-package-trailing-slash', P({}, { 'index.js': CJS }, 'foo'), 'foo/'],
]);
add('bare-package-json-name', async (dir) => loadProbe(dir).require('package.json'));

// Package "exports": sugar, conditions, arrays, subpaths and null targets.
resolutions([
  ['exports-sugar-string', X('./main.js', { 'main.js': CJS }), 'pkg', 'require'],
  ['exports-sugar-string-subpath-not-exported', X('./main.js', { 'main.js': CJS }), 'pkg/main.js'],
  ['exports-sugar-array-invalid-first', X(['badtarget', './main.js'], { 'main.js': CJS })],
  ['exports-sugar-array-null-first', X([null, './main.js'], { 'main.js': CJS })],
  ['exports-sugar-array-empty', X([], { 'main.js': CJS })],
  ['exports-condition-require', X({ require: './cjs.js', import: './esm.mjs', default: './default.js' }, {
    'cjs.js': CJS, 'esm.mjs': ESM_FILE, 'default.js': CJS,
  })],
  ['exports-condition-default-first', X({ default: './default.js', require: './cjs.js' }, {
    'default.js': CJS, 'cjs.js': CJS,
  })],
  ['exports-condition-inactive-first', X({ browser: './browser.js', require: './cjs.js' }, {
    'browser.js': CJS, 'cjs.js': CJS,
  })],
  ['exports-condition-node', X({ node: './node.js', default: './default.js' }, {
    'node.js': CJS, 'default.js': CJS,
  })],
  ['exports-condition-module-sync', X({ 'module-sync': './sync.js', default: './default.js' }, {
    'sync.js': CJS, 'default.js': CJS,
  })],
  ['exports-condition-node-addons', X({ 'node-addons': './addons.js', default: './default.js' }, {
    'addons.js': CJS, 'default.js': CJS,
  })],
  ['exports-condition-custom-inactive', X({ 'custom-condition': './custom.js', default: './default.js' }, {
    'custom.js': CJS, 'default.js': CJS,
  })],
  ['exports-import-only-from-require', X({ import: './esm.mjs' }, { 'esm.mjs': ESM_FILE }), 'pkg', 'require'],
  ['exports-import-then-require', X({ import: './esm.mjs', require: './cjs.js' }, {
    'esm.mjs': ESM_FILE, 'cjs.js': CJS,
  })],
  ['exports-import-default-from-require', X({ import: './esm.mjs', default: './cjs.js' }, {
    'esm.mjs': ESM_FILE, 'cjs.js': CJS,
  })],
  ['exports-condition-nested', X({
    node: { require: './node-cjs.js', default: './node-default.js' },
    default: './default.js',
  }, { 'node-cjs.js': CJS, 'node-default.js': CJS, 'default.js': CJS })],
  ['exports-condition-nested-inactive', X({
    browser: { require: './browser-cjs.js' },
    default: './default.js',
  }, { 'browser-cjs.js': CJS, 'default.js': CJS })],
  ['exports-dot-key', X({ '.': './main.js' }, { 'main.js': CJS })],
  ['exports-dot-not-exported', X({ './sub': './sub.js' }, { 'sub.js': CJS })],
  ['exports-subpath-exact', X({ '.': './main.js', './sub': './sub.js' }, {
    'main.js': CJS, 'sub.js': CJS,
  }), 'pkg/sub'],
  ['exports-subpath-similar-not-exported', X({ './sub': './file.js' }, { 'file.js': CJS }), 'pkg/sub.js'],
  ['exports-no-extension-resolution', X({ './no-ext': './file' }, { 'file.js': CJS }), 'pkg/no-ext'],
  ['exports-subpath-null', X({ './private': null }, { 'private.js': CJS }), 'pkg/private'],
  ['exports-dot-null', X({ '.': null }, { 'main.js': CJS })],
  ['exports-array-first-valid', X({ './x': ['badtarget', './x.js'] }, { 'x.js': CJS }), 'pkg/x'],
  ['exports-array-invalid-only', X({ './x': ['badtarget'] }, { 'x.js': CJS }), 'pkg/x'],
  ['exports-array-null-only', X({ './x': [null] }, { 'x.js': CJS }), 'pkg/x'],
  ['exports-array-empty', X({ './x': [] }, { 'x.js': CJS }), 'pkg/x'],
  ['exports-array-unmatched-object-then-valid', X({ './x': [{ browser: './no.js' }, './yes.js'] }, {
    'no.js': CJS, 'yes.js': CJS,
  }), 'pkg/x'],
  ['exports-array-nested', X({ './x': [[null, 'badtarget'], ['./x.js']] }, { 'x.js': CJS }), 'pkg/x'],
  ['exports-target-not-starting-dot-slash', X({ './x': 'x.js' }, { 'x.js': CJS }), 'pkg/x'],
  ['exports-target-empty-string', X({ './x': '' }, { 'x.js': CJS }), 'pkg/x'],
  ['exports-target-number', X({ './x': 1234 }, { 'x.js': CJS }), 'pkg/x'],
  ['exports-target-false', X({ './x': false }, { 'x.js': CJS }), 'pkg/x'],
  ['exports-target-escapes-package', X({ './x': '../x.js' }, { 'x.js': CJS }), 'pkg/x'],
  ['exports-target-node-modules-segment', X({ './x': './node_modules/y.js' }, { 'node_modules/y.js': CJS }), 'pkg/x'],
  ['exports-target-dot-segment', X({ './x': './a/./x.js' }, { 'x.js': CJS }), 'pkg/x'],
  ['exports-target-dot-dot-segment', X({ './x': './a/../x.js' }, { 'x.js': CJS }), 'pkg/x'],
  ['exports-target-url', X({ './x': 'https://example.invalid/x.js' }, { 'x.js': CJS }), 'pkg/x'],
  ['exports-config-mixed-subpath-and-condition', X({ '.': './main.js', require: './cjs.js' }, {
    'main.js': CJS, 'cjs.js': CJS,
  })],
  ['exports-config-numeric-condition-key', X({
    './x': { 0: './x.js', default: './default.js' }, '.': './main.js',
  }, { 'x.js': CJS, 'default.js': CJS, 'main.js': CJS }), 'pkg/x'],
  ['exports-null-ignored', X(null, { 'main.js': CJS }, { main: 'main.js' })],
  ['exports-false-value', X(false, { 'main.js': CJS }, { main: 'main.js' })],
  ['exports-number-value', X(5, { 'main.js': CJS }, { main: 'main.js' })],
]);

// Package "exports" patterns, including best-match selection and invalid captures.
resolutions([
  ['exports-pattern-basic', X({ '.': './main.js', './features/*': './src/*.js' }, {
    'main.js': CJS, 'src/x.js': CJS,
  }), 'pkg/features/x'],
  ['exports-pattern-exact-key-wins', X({
    './features/*': './src/*.js', './features/x': './exact.js',
  }, { 'src/x.js': CJS, 'exact.js': CJS }), 'pkg/features/x'],
  ['exports-pattern-trailer', X({ './features/*.js': './src/*.cjs' }, { 'src/x.cjs': CJS }), 'pkg/features/x.js'],
  ['exports-pattern-longest-prefix-wins', X({
    './features/*': './src/*.js', './features/internal/*': './internal/*.js',
  }, { 'src/internal/x.js': CJS, 'internal/x.js': CJS }), 'pkg/features/internal/x'],
  ['exports-pattern-longer-key-wins', X({
    './a/*': './general/*.js', './a/*/trailer': './specific/*.js',
  }, { 'general/x/trailer.js': CJS, 'specific/x.js': CJS }), 'pkg/a/x/trailer'],
  ['exports-pattern-multiple-stars-in-key', X({
    './multi*star*': './one.js', './multi*': './two.js',
  }, { 'one.js': CJS, 'two.js': CJS }), 'pkg/multiXstarY'],
  ['exports-pattern-multiple-stars-in-target', X({ './feature/*': './src/*/*.js' }, { 'src/x/x.js': CJS }), 'pkg/feature/x'],
  ['exports-pattern-null-exclusion', X({
    './features/*': './src/*.js', './features/private/*': null,
  }, { 'src/private/x.js': CJS }), 'pkg/features/private/x'],
  ['exports-pattern-conditions', X({
    './feat/*': { require: './cjs/*.js', default: './def/*.js' },
  }, { 'cjs/x.js': CJS, 'def/x.js': CJS }), 'pkg/feat/x'],
  ['exports-pattern-dotdot-capture', X({ './features/*': './src/*.js' }, { 'x.js': CJS }), 'pkg/features/../x'],
  ['exports-pattern-encoded-dotdot-capture', X({ './features/*': './src/*.js' }, { 'x.js': CJS }), 'pkg/features/%2e%2e/x'],
  ['exports-pattern-dot-capture', X({ './features/*': './src/*.js' }, { 'src/x.js': CJS }), 'pkg/features/./x'],
  ['exports-pattern-encoded-node-modules', X({ './features/*': './src/*.js' }, { 'src/node_modules/x.js': CJS }), 'pkg/features/no%64e_modules'],
  ['exports-pattern-encoded-slash', X({ './features/*': './src/*.js' }, { 'src/x/y.js': CJS }), 'pkg/features/x%2Fy'],
  ['exports-pattern-encoded-backslash', X({ './features/*': './src/*.js' }, { 'src/x/y.js': CJS }), 'pkg/features/x%5Cy'],
  ['exports-target-encoded-space', X({ './space': './sp%20ce.js' }, { 'sp ce.js': CJS }), 'pkg/space'],
  ['exports-target-file-missing', X({ './x': './missing.js' }, {}), 'pkg/x'],
  ['exports-target-directory-cjs', X({ './x': './dir' }, { 'dir/index.js': CJS }), 'pkg/x'],
  ['exports-trailing-slash-pattern-deprecation', X({ './trailing-pattern-slash*': './trailing-pattern-slash*index.js' }, {
    'trailing-pattern-slash/index.js': CJS,
  }), 'pkg/trailing-pattern-slash/'],
  ['exports-double-slash-target-deprecation', X({ './doubleslash': './/asdf.js' }, { 'asdf.js': CJS }), 'pkg/doubleslash'],
  ['exports-double-slash-request-deprecation', X({ './sub/*': './*' }, { 'x.js': CJS }), 'pkg/sub//x.js'],
  ['exports-trailing-slash-null-target', X({ './null/': null, './null/*': './x.js' }, { 'x.js': CJS }), 'pkg/null/subpath'],
]);

// More inactive conditions, percent-encoding through captures, and a leading/trailing
// slash capture deprecation.
resolutions([
  ['exports-condition-deno-inactive', X({ deno: './deno.js', default: './default.js' }, {
    'deno.js': CJS, 'default.js': CJS,
  })],
  ['exports-condition-module-inactive', X({ module: './module.mjs', default: './default.js' }, {
    'module.mjs': ESM_FILE, 'default.js': CJS,
  })],
  ['exports-pattern-encoded-space', X({ './features/*': './src/*.js' }, { 'src/sp ace.js': CJS }), 'pkg/features/sp%20ace'],
  ['exports-pattern-trailing-capture-deprecation', X({ './features/*trailer': './src/*/file.js' }, {
    'src/x/file.js': CJS,
  }), 'pkg/features/x/trailer'],
]);

add('exports-target-absolute-path', async (dir) => {
  const p = setupExports(dir, { './x': path.join(dir, 'x.js') }, { 'x.js': CJS });
  return p.resolve('pkg/x');
});

// Self-references from inside a package.
function selfCase(name, config, files, request, how) {
  add(name, async (dir) => {
    jsonIn(dir, 'package.json', config);
    writeFiles(dir, files);
    const p = loadProbe(dir);
    return how === 'import' ? imported(p, request) : p.resolve(request);
  });
}
selfCase('self-reference-root-with-exports', {
  name: 'selfpkg', exports: { '.': './main.js', './sub': './sub.js' },
}, { 'main.js': CJS, 'sub.js': CJS }, 'selfpkg');
selfCase('self-reference-subpath-with-exports', {
  name: 'selfpkg', exports: { '.': './main.js', './sub': './sub.js' },
}, { 'main.js': CJS, 'sub.js': CJS }, 'selfpkg/sub');
selfCase('self-reference-without-exports', {
  name: 'selfpkg', main: 'main.js',
}, { 'main.js': CJS }, 'selfpkg');
selfCase('self-reference-different-name', {
  name: 'selfpkg', exports: { '.': './main.js' },
}, { 'main.js': CJS }, 'otherpkg');
selfCase('self-reference-scoped-name', {
  name: '@scope/selfpkg', exports: { '.': './main.js' },
}, { 'main.js': CJS }, '@scope/selfpkg');
selfCase('self-reference-unexported-subpath', {
  name: 'selfpkg', exports: { '.': './main.js' },
}, { 'main.js': CJS, 'hidden.js': CJS }, 'selfpkg/hidden.js');
selfCase('self-reference-import-condition', {
  name: 'selfpkg', exports: { '.': { import: './esm.mjs', require: './cjs.js' } },
}, { 'esm.mjs': ESM_FILE, 'cjs.js': CJS }, 'selfpkg', 'import');

// Package "imports" (# specifiers), exact keys, patterns, conditions and targets.
resolutions([
  ['imports-exact', I({ '#test': './test.js' }, { 'test.js': CJS }), '#test', 'require'],
  ['imports-pattern', I({ '#sub/*': './src/*.js' }, { 'src/x.js': CJS }), '#sub/x'],
  ['imports-pattern-trailer', I({ '#sub/*.asdf': './test.js' }, { 'test.js': CJS }), '#sub/x.asdf'],
  ['imports-pattern-longest-wins', I({
    '#sub/*': './general/*.js', '#sub/internal/*': './internal/*.js',
  }, { 'general/internal/x.js': CJS, 'internal/x.js': CJS }), '#sub/internal/x'],
  ['imports-condition-require', I({
    '#branch': { require: './require.js', import: './import.mjs', default: './default.js' },
  }, { 'require.js': CJS, 'import.mjs': ESM_FILE, 'default.js': CJS }), '#branch'],
  ['imports-condition-default-first', I({
    '#branch': { default: './default.js', require: './require.js' },
  }, { 'default.js': CJS, 'require.js': CJS }), '#branch'],
  ['imports-target-relative', I({ '#x': './x.js' }, { 'x.js': CJS }), '#x'],
  ['imports-target-below-base', I({ '#below': '../below.js' }, { 'below.js': CJS }), '#below'],
  ['imports-target-url', I({ '#url': 'some:url' }, {}), '#url'],
  ['imports-name-hash', I({ '#': './test.js' }, { 'test.js': CJS }), '#'],
  ['imports-name-slash-x-exact', I({ '#/x': './test.js' }, { 'test.js': CJS }), '#/x'],
  ['imports-name-slash-x-pattern', I({ '#/*': './src/*.js' }, { 'src/x.js': CJS }), '#/x'],
  ['imports-name-trailing-slash', I({ '#x/': './test.js' }, { 'test.js': CJS }), '#x/'],
  ['imports-not-defined', I({ '#test': './test.js' }, { 'test.js': CJS }), '#missing'],
  ['imports-null-target', I({ '#null': null }, {}), '#null'],
  ['imports-null-condition', I({
    '#x': { require: { default: null }, default: './x.js' },
  }, { 'x.js': CJS }), '#x'],
  ['imports-target-encoded-slash', I({ '#encoded': './..%2F/x.js' }, { 'x.js': CJS }), '#encoded'],
  ['imports-pattern-encoded-slash-capture', I({ '#ext/*': './src/*.js' }, { 'src/x/y.js': CJS }), '#ext/x%2Fy'],
  ['imports-pattern-dotdot-capture', I({ '#sub/*': './src/*.js' }, { 'x.js': CJS }), '#sub/../x'],
  ['imports-pattern-null-exclusion', I({
    '#sub/*': './src/*.js', '#sub/internal/*': null,
  }, { 'src/internal/x.js': CJS }), '#sub/internal/x'],
  ['imports-target-missing-file', I({ '#notfound': './notfound.js' }, {}), '#notfound'],
  ['imports-double-slash-deprecation', I({ '#subpath/*': './sub/*' }, { 'sub/x.js': CJS }), '#subpath//x.js'],
  ['imports-pattern-encoded-space', I({ '#sub/*': './src/*.js' }, { 'src/sp ace.js': CJS }), '#sub/sp%20ace'],
]);
add('imports-target-absolute', async (dir) => {
  const p = setupImports(dir, { '#abs': path.join(dir, 'x.js') }, {});
  return p.resolve('#abs');
});
add('imports-target-bare-package', async (dir) => {
  writePackage(dir, 'dep', {}, { 'index.js': CJS });
  return setupImports(dir, { '#dep': 'dep' }, {}).resolve('#dep');
});
add('imports-target-bare-package-subpath', async (dir) => {
  writePackage(dir, 'dep', {}, { 'sub/file.js': CJS });
  return setupImports(dir, { '#ext/*': 'dep/sub/*' }, {}).resolve('#ext/file.js');
});
add('imports-target-bare-package-with-exports', async (dir) => {
  writePackage(dir, 'dep', { name: 'dep', exports: { './sub/*': './src/*.js' } }, { 'src/x.js': CJS });
  return setupImports(dir, { '#ext/*': 'dep/sub/*' }, {}).resolve('#ext/x');
});
add('imports-no-imports-field-cjs', async (dir) => {
  jsonIn(dir, 'package.json', { name: 'importer' });
  return loadProbe(dir).require('#missing');
});
add('imports-no-package-json-cjs', async (dir) => loadProbe(dir).require('#missing'));

// package.json parsing problems and coercions.
add('pjson-invalid-json-cjs', async (dir) => {
  writeIn(dir, 'node_modules/bad/package.json', '{ not json');
  writeCJS(dir, 'node_modules/bad/index.js');
  return loadProbe(dir).require('bad');
});
add('pjson-invalid-json-esm', async (dir) => {
  writeIn(dir, 'node_modules/bad/package.json', '{ not json');
  writeESM(dir, 'node_modules/bad/index.mjs');
  return imported(loadProbe(dir), 'bad');
});
add('pjson-empty-file', async (dir) => {
  writeIn(dir, 'node_modules/bad/package.json', '');
  writeCJS(dir, 'node_modules/bad/index.js');
  return loadProbe(dir).require('bad');
});
add('pjson-byte-order-mark', async (dir) => {
  writeIn(dir, 'node_modules/bom/package.json', '\ufeff' + JSON.stringify({ main: 'entry.js' }));
  writeCJS(dir, 'node_modules/bom/entry.js');
  return loadProbe(dir).require('bom');
});
resolutions([
  ['pjson-non-string-main-number', P({ main: 5 }, { 'index.js': CJS }), 'pkg'],
  ['pjson-non-string-main-object', P({ main: { nested: true } }, { 'index.js': CJS }), 'pkg'],
  ['pjson-non-string-type-number', P({ type: 5, main: 'main.js' }, { 'main.js': CJS }), 'pkg'],
  ['pjson-non-string-type-object', P({ type: { value: 'module' }, main: 'main.js' }, { 'main.js': CJS }), 'pkg'],
]);
selfCase('pjson-non-string-name-self-reference', {
  name: 5, exports: { '.': './main.js' },
}, { 'main.js': CJS }, '5');

// Symbolic links: real paths, module identity, package links and a pnpm-style layout.
add('symlink-file-realpath-require', async (dir) => {
  writeCJS(dir, 'real/target.js');
  link(path.join(dir, 'real/target.js'), inCase(dir, 'link.js'), 'file');
  const p = loadProbe(dir);
  return [p.require('../link.js'), p.resolve('../link.js')];
});
add('symlink-two-links-one-module', async (dir) => {
  writeIn(dir, 'real/target.js', 'module.exports = {};');
  link(path.join(dir, 'real/target.js'), inCase(dir, 'a.js'), 'file');
  link(path.join(dir, 'real/target.js'), inCase(dir, 'b.js'), 'file');
  const p = loadProbe(dir);
  return [p.require('../a.js') === p.require('../b.js'), p.resolve('../a.js') === p.resolve('../b.js')];
});
add('symlink-directory-index', async (dir) => {
  writeCJS(dir, 'realdir/index.js');
  link(path.join(dir, 'realdir'), inCase(dir, 'linkdir'), 'dir');
  return loadProbe(dir).resolve('../linkdir');
});
add('symlink-package-directory-main', async (dir) => {
  jsonIn(dir, 'realpkg/package.json', { main: 'entry.js' });
  writeCJS(dir, 'realpkg/entry.js');
  link(path.join(dir, 'realpkg'), inCase(dir, 'node_modules/pkglink'), 'dir');
  return loadProbe(dir).require('pkglink');
});
add('symlink-pnpm-peer-layout', async (dir) => {
  jsonIn(dir, 'app/.pnpm/foo@1.0.0/node_modules/foo/package.json', { name: 'foo', main: 'index.js' });
  writeIn(dir, 'app/.pnpm/foo@1.0.0/node_modules/foo/index.js', 'module.exports = require(\'bar\');');
  jsonIn(dir, 'app/.pnpm/foo@1.0.0/node_modules/bar/package.json', { name: 'bar', main: 'index.js' });
  writeCJS(dir, 'app/.pnpm/foo@1.0.0/node_modules/bar/index.js');
  link('../.pnpm/foo@1.0.0/node_modules/foo', inCase(dir, 'app/node_modules/foo'), 'dir');
  return loadProbe(dir).require('foo');
});
add('symlink-broken-file', async (dir) => {
  link(path.join(dir, 'missing.js'), inCase(dir, 'broken.js'), 'file');
  return loadProbe(dir).require('../broken.js');
});
add('symlink-file-import-identity', async (dir) => {
  writeESM(dir, 'real/target.mjs');
  link(path.join(dir, 'real/target.mjs'), inCase(dir, 'link.mjs'), 'file');
  const p = loadProbe(dir);
  const a = await p.import('../link.mjs');
  const b = await p.import('../real/target.mjs');
  return [a === b, a.default];
});
add('symlink-package-import', async (dir) => {
  jsonIn(dir, 'realpkg/package.json', { type: 'module', exports: './main.mjs' });
  writeESM(dir, 'realpkg/main.mjs');
  link(path.join(dir, 'realpkg'), inCase(dir, 'node_modules/pkglink'), 'dir');
  const p = loadProbe(dir);
  const throughLink = await p.import('pkglink');
  const direct = await p.import(url.pathToFileURL(path.join(dir, 'realpkg/main.mjs')).href);
  return [throughLink === direct, throughLink.default];
});
add('symlink-two-links-import-identity', async (dir) => {
  writeESM(dir, 'real/target.mjs');
  link(path.join(dir, 'real/target.mjs'), inCase(dir, 'a.mjs'), 'file');
  link(path.join(dir, 'real/target.mjs'), inCase(dir, 'b.mjs'), 'file');
  const p = loadProbe(dir);
  const a = await p.import('../a.mjs');
  const b = await p.import('../b.mjs');
  return [a === b, a.default];
});
add('symlink-relative-target-file', async (dir) => {
  writeCJS(dir, 'real/target.js');
  link('real/target.js', inCase(dir, 'relative-link.js'), 'file');
  return loadProbe(dir).resolve('../relative-link.js');
});

// require.resolve options.paths and require.resolve.paths().
add('resolve-options-paths-relative-request', async (dir) => {
  writeCJS(dir, 'lib/file.js');
  return loadProbe(dir).resolve('./file', { paths: [path.join(dir, 'lib')] });
});
add('resolve-options-paths-relative-parent-request', async (dir) => {
  writeCJS(dir, 'lib/file.js');
  writeIn(dir, 'lib/sub/placeholder.js', '');
  return loadProbe(dir).resolve('../file', { paths: [path.join(dir, 'lib/sub')] });
});
add('resolve-options-paths-relative-several', async (dir) => {
  writeCJS(dir, 'two/file.js');
  writeIn(dir, 'one/placeholder.js', '');
  return loadProbe(dir).resolve('./file', { paths: [path.join(dir, 'one'), path.join(dir, 'two')] });
});
add('resolve-options-paths-bare-request', async (dir) => {
  writeCJS(dir, 'base/node_modules/foo/index.js');
  return loadProbe(dir).resolve('foo', { paths: [path.join(dir, 'base')] });
});
add('resolve-options-paths-bare-several', async (dir) => {
  writeCJS(dir, 'two/node_modules/foo/index.js');
  writeIn(dir, 'one/placeholder.js', '');
  return loadProbe(dir).resolve('foo', { paths: [path.join(dir, 'one'), path.join(dir, 'two')] });
});
add('resolve-options-paths-bare-order', async (dir) => {
  writeCJS(dir, 'one/node_modules/foo/index.js');
  writeCJS(dir, 'two/node_modules/foo/index.js');
  return loadProbe(dir).resolve('foo', { paths: [path.join(dir, 'one'), path.join(dir, 'two')] });
});
for (const [name, request, options] of [
  ['resolve-options-paths-empty-relative', './file', { paths: [] }],
  ['resolve-options-paths-empty-bare', 'foo', { paths: [] }],
  ['resolve-options-paths-not-array-string', './file', { paths: 'x' }],
  ['resolve-options-paths-not-array-null', './file', { paths: null }],
  ['resolve-options-paths-entry-number-relative', './file', { paths: [1] }],
  ['resolve-options-paths-entry-object-relative', './file', { paths: [{}] }],
  ['resolve-options-paths-entry-number-bare', 'foo', { paths: [1] }],
  ['resolve-options-paths-entry-undefined-bare', 'foo', { paths: [undefined] }],
]) {
  add(name, async (dir) => loadProbe(dir).resolve(request, options));
}
add('resolve-paths-relative-request', async (dir) => loadProbe(dir).paths('./file'));
add('resolve-paths-bare-request', async (dir) => lookupPaths(loadProbe(dir).paths('foo')));
add('resolve-paths-builtin', async (dir) => loadProbe(dir).paths('fs'));
add('resolve-paths-node-builtin', async (dir) => loadProbe(dir).paths('node:fs'));
add('resolve-paths-invalid-request', async (dir) => loadProbe(dir).paths(1));

// module.createRequire from paths, URLs and directories.
function createRequireCase(name, prepare, filename, request, how) {
  add(name, async (dir) => {
    prepare(dir);
    loadProbe(dir);
    const req = createRequire(typeof filename === 'function' ? filename(dir) : filename);
    return how === 'require' ? req(request) : req.resolve(request);
  });
}
createRequireCase('create-require-absolute-file-relative', (dir) => writeCJS(dir, 'app/target.js'),
  (dir) => path.join(dir, 'app/fake.js'), './target');
createRequireCase('create-require-absolute-file-bare', (dir) => writeCJS(dir, 'app/node_modules/foo/index.js'),
  (dir) => path.join(dir, 'app/fake.js'), 'foo');
createRequireCase('create-require-loads-module', (dir) => writeCJS(dir, 'app/target.js'),
  (dir) => path.join(dir, 'app/fake.js'), './target', 'require');
createRequireCase('create-require-directory-trailing-slash', (dir) => writeCJS(dir, 'app/target.js'),
  (dir) => path.join(dir, 'app') + '/', './target');
createRequireCase('create-require-directory-no-trailing-slash', (dir) => {
  writeCJS(dir, 'target.js');
  writeCJS(dir, 'app/target.js');
}, (dir) => path.join(dir, 'app'), './target');
createRequireCase('create-require-file-url-object', (dir) => writeCJS(dir, 'app/target.js'),
  (dir) => url.pathToFileURL(path.join(dir, 'app/fake.js')), './target');
createRequireCase('create-require-file-url-string', (dir) => writeCJS(dir, 'app/target.js'),
  (dir) => url.pathToFileURL(path.join(dir, 'app/fake.js')).href, './target');
for (const [name, argument] of [
  ['create-require-invalid-relative-string', '../'],
  ['create-require-invalid-url-scheme', 'https://example.invalid/module.js'],
  ['create-require-invalid-object', {}],
  ['create-require-invalid-empty-string', ''],
]) {
  add(name, async (dir) => {
    loadProbe(dir);
    return createRequire(argument);
  });
}

// MODULE_NOT_FOUND messages and requireStack shapes.
add('notfound-require-stack-one', async (dir) => loadProbe(dir).require('./missing'));
add('notfound-require-stack-two', async (dir) => {
  writeIn(dir, 'app/second.js', 'require(\'./missing\');');
  return loadProbe(dir).require('./second.js');
});
add('notfound-resolve-require-stack', async (dir) => loadProbe(dir).resolve('./missing'));
add('notfound-bare-require-stack', async (dir) => loadProbe(dir).require('missing-package'));
add('notfound-create-require-stack', async (dir) => {
  loadProbe(dir);
  return createRequire(path.join(dir, 'app/fake.js'))('./missing');
});

// import(): package exports and active import conditions.
resolutions([
  ['import-exports-import-condition', X({ import: './esm.mjs', require: './cjs.js', default: './default.js' }, {
    'esm.mjs': ESM_FILE, 'cjs.js': CJS, 'default.js': CJS,
  }), 'pkg', 'import'],
  ['import-exports-default-first', X({ default: './default.mjs', import: './esm.mjs' }, {
    'default.mjs': ESM_FILE, 'esm.mjs': ESM_FILE,
  }), 'pkg', 'import'],
  ['import-exports-require-only', X({ require: './cjs.js' }, { 'cjs.js': CJS }), 'pkg', 'import'],
  ['import-exports-nested-import', X({
    node: { import: './node-esm.mjs', default: './node-default.mjs' },
    default: './default.mjs',
  }, { 'node-esm.mjs': ESM_FILE, 'node-default.mjs': ESM_FILE, 'default.mjs': ESM_FILE }), 'pkg', 'import'],
  ['import-exports-module-sync', X({ 'module-sync': './sync.mjs', default: './default.mjs' }, {
    'sync.mjs': ESM_FILE, 'default.mjs': ESM_FILE,
  }), 'pkg', 'import'],
  ['import-exports-node-addons', X({ 'node-addons': './addons.mjs', default: './default.mjs' }, {
    'addons.mjs': ESM_FILE, 'default.mjs': ESM_FILE,
  }), 'pkg', 'import'],
  ['import-exports-browser-inactive', X({ browser: './browser.mjs', import: './esm.mjs' }, {
    'browser.mjs': ESM_FILE, 'esm.mjs': ESM_FILE,
  }), 'pkg', 'import'],
  ['import-exports-pattern', X({ './features/*': './src/*.mjs' }, { 'src/x.mjs': ESM_FILE }), 'pkg/features/x', 'import'],
  ['import-exports-null', X({ './x': null }, { 'x.mjs': ESM_FILE }), 'pkg/x', 'import'],
  ['import-exports-invalid-target', X({ './x': '../x.mjs' }, { 'x.mjs': ESM_FILE }), 'pkg/x', 'import'],
  ['import-exports-target-missing', X({ './x': './missing.mjs' }, {}), 'pkg/x', 'import'],
  ['import-exports-target-directory', X({ './x': './dir' }, { 'dir/index.mjs': ESM_FILE }), 'pkg/x', 'import'],
  ['import-exports-encoded-slash', X({ './features/*': './src/*.mjs' }, { 'src/x/y.mjs': ESM_FILE }), 'pkg/features/x%2Fy', 'import'],
  ['import-exports-deno-inactive', X({ deno: './deno.mjs', default: './default.mjs' }, {
    'deno.mjs': ESM_FILE, 'default.mjs': ESM_FILE,
  }), 'pkg', 'import'],
  ['import-exports-module-inactive', X({ module: './module.mjs', default: './default.mjs' }, {
    'module.mjs': ESM_FILE, 'default.mjs': ESM_FILE,
  }), 'pkg', 'import'],
]);

// import(): legacy package mains and index lookup deprecations.
resolutions([
  ['import-main-exact-extension-module-type', P({ type: 'module', main: './main.mjs' }, { 'main.mjs': ESM_FILE }), 'pkg', 'import'],
  ['import-main-js-module-type', P({ type: 'module', main: './main.js' }, { 'main.js': ESM_FILE }), 'pkg', 'import'],
  ['import-main-no-extension-deprecation', P({ type: 'module', main: './main' }, { 'main.js': ESM_FILE }), 'pkg', 'import'],
  ['import-main-directory-index-deprecation', P({ type: 'module', main: './main' }, { 'main/index.js': ESM_FILE }), 'pkg', 'import'],
  ['import-no-main-index-js-deprecation', P({ type: 'module' }, { 'index.js': ESM_FILE }), 'pkg', 'import'],
  ['import-no-main-index-js-commonjs-type', P({}, { 'index.js': CJS }), 'pkg', 'import'],
  ['import-no-main-index-mjs-not-legacy', P({ type: 'module' }, { 'index.mjs': ESM_FILE }), 'pkg', 'import'],
  ['import-main-missing', P({ type: 'module', main: './missing.js' }, {}), 'pkg', 'import'],
]);
add('import-no-package-json-index-js', async (dir) => {
  writePackage(dir, 'pkg', undefined, { 'index.js': CJS });
  return imported(loadProbe(dir), 'pkg');
});

// import(): relative specifiers, file URLs, encoded paths and package-name validation.
add('import-package-not-found', async (dir) => imported(loadProbe(dir), 'no-such-package'));
add('import-scoped-package-not-found', async (dir) => imported(loadProbe(dir), '@scope/no-such-package'));
add('import-missing-relative-file', async (dir) => imported(loadProbe(dir), './missing.mjs'));
add('import-relative-no-extension-hint', async (dir) => {
  writeESM(dir, 'app/x.mjs');
  return imported(loadProbe(dir), './x');
});
add('import-relative-no-extension-js-hint', async (dir) => {
  writeCJS(dir, 'app/x.js');
  return imported(loadProbe(dir), './x');
});
add('import-relative-directory-hint', async (dir) => {
  writeESM(dir, 'app/dir/index.mjs');
  return imported(loadProbe(dir), './dir');
});
add('import-relative-directory-index-js-hint', async (dir) => {
  writeCJS(dir, 'app/dir/index.js');
  return imported(loadProbe(dir), './dir');
});
add('import-relative-empty-directory', async (dir) => {
  writeIn(dir, 'app/empty/.keep', '');
  return imported(loadProbe(dir), './empty');
});
add('import-file-url-absolute', async (dir) => {
  writeESM(dir, 'target.mjs');
  const p = loadProbe(dir);
  return imported(p, url.pathToFileURL(path.join(dir, 'target.mjs')).href);
});
add('import-file-url-missing', async (dir) => {
  const p = loadProbe(dir);
  return imported(p, url.pathToFileURL(path.join(dir, 'missing.mjs')).href);
});
add('import-absolute-no-extension-hint', async (dir) => {
  writeCJS(dir, 'target.js');
  const p = loadProbe(dir);
  return imported(p, path.join(dir, 'target'));
});
add('import-absolute-directory-hint', async (dir) => {
  writeCJS(dir, 'target/index.js');
  const p = loadProbe(dir);
  return imported(p, path.join(dir, 'target'));
});
add('import-relative-percent-encoded-space', async (dir) => {
  writeESM(dir, 'app/a b.mjs');
  return imported(loadProbe(dir), './a%20b.mjs');
});
add('import-relative-space-unencoded', async (dir) => {
  writeESM(dir, 'app/a b.mjs');
  return imported(loadProbe(dir), './a b.mjs');
});
add('import-relative-encoded-slash', async (dir) => {
  writeESM(dir, 'app/a/b.mjs');
  return imported(loadProbe(dir), './a%2Fb.mjs');
});
add('import-relative-encoded-backslash', async (dir) => {
  writeESM(dir, 'app/a/b.mjs');
  return imported(loadProbe(dir), './a%5Cb.mjs');
});
add('import-invalid-package-scope-alone', async (dir) => imported(loadProbe(dir), '@scope'));
add('import-invalid-package-leading-dot', async (dir) => imported(loadProbe(dir), '.hidden'));
add('import-invalid-package-percent', async (dir) => imported(loadProbe(dir), 'bad%name'));
add('import-invalid-package-backslash', async (dir) => imported(loadProbe(dir), 'bad\\name'));
add('import-invalid-package-at-signs', async (dir) => imported(loadProbe(dir), '@as@df'));
add('import-unknown-node-scheme', async (dir) => imported(loadProbe(dir), 'node:no-such-builtin'));
resolutions([
  ['import-bare-subpath-no-exports-exact', P({}, { 'sub/file.mjs': ESM_FILE }), 'pkg/sub/file.mjs', 'import'],
  ['import-bare-subpath-no-exports-no-extension', P({}, { 'sub/file.mjs': ESM_FILE, 'sub/file.js': CJS }), 'pkg/sub/file', 'import'],
]);

// import(): self references and # imports use the same package resolution machinery.
selfCase('import-self-reference-root', {
  name: 'selfpkg', exports: { '.': './main.mjs', './sub': './sub.mjs' },
}, { 'main.mjs': ESM_FILE, 'sub.mjs': ESM_FILE }, 'selfpkg', 'import');
selfCase('import-self-reference-subpath', {
  name: 'selfpkg', exports: { '.': './main.mjs', './sub': './sub.mjs' },
}, { 'main.mjs': ESM_FILE, 'sub.mjs': ESM_FILE }, 'selfpkg/sub', 'import');
selfCase('import-self-reference-without-exports', {
  name: 'selfpkg', main: './main.mjs',
}, { 'main.mjs': ESM_FILE }, 'selfpkg', 'import');
resolutions([
  ['import-imports-exact', I({ '#test': './test.js' }, { 'test.js': CJS }), '#test', 'import'],
  ['import-imports-pattern', I({ '#sub/*': './src/*.mjs' }, { 'src/x.mjs': ESM_FILE }), '#sub/x', 'import'],
  ['import-imports-condition-import', I({
    '#branch': { import: './import.mjs', require: './require.js', default: './default.js' },
  }, { 'import.mjs': ESM_FILE, 'require.js': CJS, 'default.js': CJS }), '#branch', 'import'],
  ['import-imports-not-defined', I({ '#test': './test.js' }, { 'test.js': CJS }), '#missing', 'import'],
  ['import-imports-target-missing', I({ '#notfound': './notfound.mjs' }, {}), '#notfound', 'import'],
]);
add('import-imports-no-imports-field', async (dir) => {
  jsonIn(dir, 'package.json', { name: 'importer' });
  return imported(loadProbe(dir), '#missing');
});

// Static imports in ES modules use import conditions whether the entry is imported or required.
function staticCase(name, spec, specifier, how) {
  add(name, async (dir) => {
    if (spec) setupSpec(dir, spec);
    writeIn(dir, 'app/entry.mjs', staticEntry(specifier));
    const p = loadProbe(dir);
    if (how === 'require') return p.require('./entry.mjs').default;
    return imported(p, './entry.mjs');
  });
}
staticCase('static-import-condition-through-import', X({
  '.': { import: './import.mjs', require: './require.js' },
}, { 'import.mjs': ESM_FILE, 'require.js': CJS }), 'pkg', 'import');
staticCase('static-import-condition-through-require', X({
  '.': { import: './import.mjs', require: './require.js' },
}, { 'import.mjs': ESM_FILE, 'require.js': CJS }), 'pkg', 'require');
staticCase('static-import-require-only-through-import', X({
  '.': { require: './require.js' },
}, { 'require.js': CJS }), 'pkg', 'import');
staticCase('static-import-require-only-through-require', X({
  '.': { require: './require.js' },
}, { 'require.js': CJS }), 'pkg', 'require');
staticCase('static-import-pattern-subpath', X({
  './features/*': './src/*.mjs',
}, { 'src/x.mjs': ESM_FILE }), 'pkg/features/x', 'import');
add('static-import-self-reference', async (dir) => {
  jsonIn(dir, 'package.json', {
    name: 'selfpkg',
    exports: { '.': './main.mjs' },
  });
  writeESM(dir, 'main.mjs');
  writeIn(dir, 'app/entry.mjs', staticEntry('selfpkg'));
  return imported(loadProbe(dir), './entry.mjs');
});
add('static-import-hash-import', async (dir) => {
  jsonIn(dir, 'package.json', {
    name: 'importer',
    imports: { '#dep': './dep.mjs' },
  });
  writeESM(dir, 'dep.mjs');
  writeIn(dir, 'app/entry.mjs', staticEntry('#dep'));
  return imported(loadProbe(dir), './entry.mjs');
});
add('static-import-missing-package', async (dir) => {
  writeIn(dir, 'app/entry.mjs', staticEntry('missing-package'));
  return imported(loadProbe(dir), './entry.mjs');
});

// Paths the loader resolves as Node's path module does: a main that is an absolute path or
// leaves the package, mains and paths entries with dot segments or a trailing separator.
add('loader-path-main-absolute', async (dir) => {
  writeCJS(dir, 'target/main.js');
  const probe = setupPackage(dir, 'pkg', { name: 'pkg', main: path.join(dir, 'target/main.js') });
  return probe.require('pkg');
});
add('loader-path-main-outside-package', async (dir) => {
  writeCJS(dir, 'shared/main.js');
  const probe = setupPackage(dir, 'pkg', { name: 'pkg', main: '../../shared/main.js' });
  return probe.require('pkg');
});
add('loader-path-main-dot-segments', async (dir) => {
  const probe = setupPackage(dir, 'pkg', { name: 'pkg', main: './x/../lib/./main.js' }, { 'lib/main.js': CJS });
  return probe.require('pkg');
});
add('loader-path-main-trailing-separator', async (dir) => {
  const probe = setupPackage(dir, 'pkg', { name: 'pkg', main: 'lib/' }, { 'lib/index.js': CJS });
  return probe.require('pkg');
});
add('loader-path-paths-entry-trailing-separator', async (dir) => {
  writePackage(dir, 'pkg', { name: 'pkg' }, { 'index.js': CJS });
  return loadProbe(dir).resolve('pkg', { paths: [path.join(dir, 'app') + path.sep] });
});
add('loader-path-paths-entry-dot-segments', async (dir) => {
  writePackage(dir, 'pkg', { name: 'pkg' }, { 'index.js': CJS });
  return loadProbe(dir).resolve('pkg', { paths: [path.join(dir, 'app') + '/x/../.'] });
});
add('loader-path-relative-request-paths-entry-trailing-separator', async (dir) => {
  writeCJS(dir, 'lib/file.js');
  return loadProbe(dir).resolve('./file', { paths: [path.join(dir, 'lib') + path.sep] });
});

// Remove the temporary root. Its absence after the run is part of the corpus contract.
add('zz-cleanup', async () => {
  fs.rmSync(root, { recursive: true, force: true });
  return 'removed';
});


// An absolute Windows path is not a valid ESM specifier: Node on win32
// requires a file: URL instead. These cases exercise POSIX's absolute-path
// form, so they cannot share the fixture there.
if (process.platform === 'win32') {
  for (const index of [252, 253]) {
    cases[index] = () => ({ corpusSkip: 'Node on win32 rejects a Windows absolute path in import(); use a file: URL' });
  }
}

module.exports = cases;
