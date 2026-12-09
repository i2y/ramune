// Differential cases for require('module'), Node's CommonJS loader, run by
// testdata/buffer/run.js. Every fixture is built under one temporary root, and paths in
// results are masked as <root>. A case that replaces a part of the loader puts it back.
'use strict';
const fs = require('fs');
const path = require('path');
const os = require('os');
const url = require('url');
const Module = require('module');

const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'ramune-module-')));
const rootURL = url.pathToFileURL(root).href;

function mask(value) {
  if (typeof value === 'string') {
    const masked = value
      .split(rootURL).join('file://<root>')
      .split(root).join('<root>')
      .split(__dirname).join('<dir>');
    // Separators after a masked root are path separators Node prints with
    // '\\' on win32; the masked form uses '/' on every platform.
    return process.platform === 'win32' ? masked.replace(/(<(?:root|dir)>)([^\s'"]*)/g, (m, base, rest) => base + rest.replace(/\\/g, '/')) : masked;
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
let caseNumber = 0;
// Each case gets a directory of its own.
function caseDir(name) {
  const dir = path.join(root, String(caseNumber++) + '-' + name);
  fs.mkdirSync(dir, { recursive: true });
  return dir;
}
function write(dir, rel, text) {
  const file = path.join(dir, rel);
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, text);
  return file;
}
function failure(e) {
  if (e === null || typeof e !== 'object') return { thrown: String(e) };
  const out = { name: e.name, code: e.code === undefined ? null : e.code, message: mask(String(e.message)) };
  if (Array.isArray(e.requireStack)) out.requireStack = mask(e.requireStack);
  return out;
}
function attempt(fn) {
  try {
    return { value: mask(fn()) };
  } catch (e) {
    return { error: failure(e) };
  }
}
function describe(object, key) {
  const d = Object.getOwnPropertyDescriptor(object, key);
  if (d === undefined) return 'missing';
  let kind;
  if ('value' in d) kind = typeof d.value === 'function' ? 'function ' + d.value.name + '/' + d.value.length : typeof d.value;
  else kind = 'accessor ' + (d.get ? d.get.name : '-') + ' ' + (d.set ? d.set.name : '-');
  return kind + (d.writable ? ' w' : '') + (d.enumerable ? ' e' : '') + (d.configurable ? ' c' : '');
}
// Warnings process.emitWarning reports while fn runs, and for a tick after.
function withWarnings(fn) {
  const warnings = [];
  const onWarning = (w) => warnings.push(w.name + ': ' + mask(w.message));
  process.on('warning', onWarning);
  let result;
  try {
    result = attempt(fn);
  } catch (e) {
    process.removeListener('warning', onWarning);
    throw e;
  }
  return new Promise((resolve) => setTimeout(resolve, 10)).then(() => {
    process.removeListener('warning', onWarning);
    return { result, warnings };
  });
}
// What Node has and Ramune does not (see the pinned results).
const RAMUNE_LACKS = ['registerHooks', 'register', 'stripTypeScriptTypes', 'findSourceMap', 'SourceMap',
  'getSourceMapsSupport', 'setSourceMapsSupport'];

module.exports = [
  // require('module') is the Module class.
  () => [typeof Module, Module === Module.Module, module.constructor === Module, require('node:module') === Module,
    module instanceof Module, Object.getPrototypeOf(module) === Module.prototype, Module.length, Module.name],
  // Module's own properties, in order, and their descriptors.
  () => Object.getOwnPropertyNames(Module).filter((k) => !RAMUNE_LACKS.includes(k)).map((k) => k + ': ' + describe(Module, k)),
  () => RAMUNE_LACKS.filter((k) => !(k in Module)),
  () => Object.getOwnPropertyNames(Module.prototype).map((k) => k + ': ' + describe(Module.prototype, k)),
  () => [Module.wrapper.slice(), Module.wrap('X'), Array.isArray(Module.wrapper)],
  () => [Object.keys(Module._extensions), Object.getPrototypeOf(Module._extensions), Object.getPrototypeOf(Module._cache),
    Object.getPrototypeOf(Module._pathCache), require.extensions === Module._extensions, require.cache === Module._cache],
  () => [Module.constants, Object.isFrozen(Module.constants), Object.isFrozen(Module.constants.compileCacheStatus),
    Object.getPrototypeOf(Module.constants)],
  // A module object.
  () => {
    const m = new Module('/x/y.js');
    return [Object.keys(m), m.id, m.path, m.filename, m.loaded, m.parent, m.children, m.exports, m.paths, m.isPreloading];
  },
  () => {
    const parent = new Module('/p.js', null);
    const child = new Module('/c.js', parent);
    return [parent.parent, parent.children.length, parent.children[0] === child, child.parent === parent];
  },
  () => Object.keys(new Module()).concat([new Module().id, new Module().path]),
  // The require function.
  () => [Object.getOwnPropertyNames(require), Object.getOwnPropertyNames(require.resolve), require.name, require.length,
    require.resolve.name, require.resolve.length, require.resolve.paths.name,
    // A program's main module, or undefined when the harness is not one.
    describe(require, 'main').replace(/^(object|undefined) /, ''), require.main === process.mainModule],
  () => attempt(() => require(5)),
  () => attempt(() => require('')),
  () => attempt(() => require.resolve(5)),
  () => attempt(() => require.resolve.paths(5)),
  () => attempt(() => require('node:no-such-builtin')),
  () => [require.resolve('node:fs'), require.resolve('fs'), require.resolve.paths('fs'), require.resolve.paths('node:path')],
  () => {
    try {
      return require.resolve('node:no-such-builtin');
    } catch (e) {
      return [e.name, e.code, e.message.split('\n')[0], mask(e.requireStack[0])];
    }
  },
  () => [require('fs') === require('node:fs'), require('console') === console, require('sys') === require('util'),
    require('dns/promises') === require('dns').promises, require('process') === process],
  // module.isBuiltin and module.builtinModules.
  () => ['fs', 'node:fs', 'fs/', 'node:module', 'module', 'node:no-such', 'no-such', '', 5, undefined, 'path/posix',
    'node:path/posix', 'NODE:fs'].map((id) => Module.isBuiltin(id)),
  () => [Object.isFrozen(Module.builtinModules), Module.builtinModules.every((id) => Module.isBuiltin(id)),
    Module.builtinModules.includes('fs'), Module.builtinModules.includes('module'), Module.builtinModules.includes('node:fs')],
  () => Module.builtinModules.filter((id) => {
    try {
      require(id);
      return false;
    } catch {
      return true;
    }
  }),
  // Module._nodeModulePaths and Module._resolveLookupPaths.
  () => [Module._nodeModulePaths('/a/b/c'), Module._nodeModulePaths('/'), Module._nodeModulePaths('/a/node_modules/b'),
    Module._nodeModulePaths('/a/node_modules')],
  () => {
    const parent = new Module('/a/b/c.js', null);
    parent.filename = '/a/b/c.js';
    parent.paths = Module._nodeModulePaths('/a/b');
    return [Module._resolveLookupPaths('./x', parent), Module._resolveLookupPaths('fs', parent),
      Module._resolveLookupPaths('x', parent).slice(0, 3), Module._resolveLookupPaths('./x', new Module('', null)),
      Module._resolveLookupPaths('./x', undefined)];
  },
  // Module._findPath and Module._pathCache.
  () => {
    const dir = caseDir('find-path');
    write(dir, 'lib/a.js', 'module.exports = 1;');
    write(dir, 'lib/b/index.js', 'module.exports = 2;');
    const found = [Module._findPath('./lib/a', [dir]), Module._findPath(path.join(dir, 'lib/b')), Module._findPath('./missing', [dir]),
      Module._findPath('./lib/a', [])];
    const cached = Object.keys(Module._pathCache).filter((k) => k.startsWith('./lib/a\x00' + dir)).length;
    return mask([found, cached]);
  },
  // The module of a file.
  () => {
    const dir = caseDir('module-object');
    const file = write(dir, 'm.js', 'module.exports = { id: module.id, filename: module.filename, loaded: module.loaded, ' +
      'paths: module.paths.slice(0, 2), parentIsCaller: module.parent !== undefined, thisIsExports: this === module.exports, ' +
      'args: arguments.length, dirname: __dirname, requireMain: require.main === process.mainModule };');
    const exported = require(file);
    const m = require.cache[file];
    return mask([exported, m.loaded, m.id === file, Reflect.ownKeys(m).map(String), module.children.includes(m)]);
  },
  // require.cache: deleting an entry loads the module again, and an entry put there is what
  // require gives.
  () => {
    const dir = caseDir('cache-delete');
    const file = write(dir, 'counter.js', 'globalThis.__moduleCaseCount = (globalThis.__moduleCaseCount || 0) + 1; module.exports = globalThis.__moduleCaseCount;');
    const first = require(file);
    const again = require(file);
    delete require.cache[file];
    const third = require(file);
    delete globalThis.__moduleCaseCount;
    return [first, again, third];
  },
  () => {
    const dir = caseDir('cache-inject');
    const file = path.join(dir, 'fake.js');
    write(dir, 'fake.js', 'module.exports = "real";');
    require.cache[file] = { exports: 'injected', loaded: true };
    const injected = require(file);
    delete require.cache[file];
    return [injected, require(file)];
  },
  () => {
    // The cache is checked before a builtin module without the node: scheme loads.
    require.cache.os = { exports: 'cached os', loaded: true };
    try {
      return [require('os'), typeof require('node:os')];
    } finally {
      delete require.cache.os;
    }
  },
  // Module._extensions: a handler of an extension of its own, which require also tries.
  () => {
    const dir = caseDir('extension-handler');
    write(dir, 'data.txt', 'text contents');
    Module._extensions['.txt'] = function(module, filename) {
      module.exports = fs.readFileSync(filename, 'utf8').toUpperCase();
    };
    try {
      return [require(path.join(dir, 'data.txt')), require(path.join(dir, 'data')), require.resolve(path.join(dir, 'data')).endsWith('.txt')];
    } finally {
      delete Module._extensions['.txt'];
    }
  },
  // A hook on .js that rewrites the source before _compile, as pirates and
  // @babel/register do.
  () => {
    const dir = caseDir('compile-hook');
    const file = write(dir, 'hooked.js', 'module.exports = REPLACE_ME + 1;');
    const original = Module._extensions['.js'];
    const seen = [];
    Module._extensions['.js'] = function(module, filename) {
      if (!filename.startsWith(dir)) return original(module, filename);
      const compile = module._compile;
      module._compile = function(code, fileName) {
        module._compile = compile;
        seen.push(mask(fileName));
        return module._compile(code.replace('REPLACE_ME', '41'), fileName);
      };
      return original(module, filename);
    };
    try {
      return [require(file), seen];
    } finally {
      Module._extensions['.js'] = original;
    }
  },
  // A replaced Module._load sees every require and can answer it, as
  // require-in-the-middle and proxyquire do.
  () => {
    const dir = caseDir('load-hook');
    write(dir, 'dep.js', 'module.exports = "dep";');
    const file = write(dir, 'main.js', 'module.exports = [require("./dep"), require("virtual-module"), require("path") === require("node:path")];');
    const original = Module._load;
    const seen = [];
    Module._load = function(request, parent, isMain) {
      if (parent && parent.filename && parent.filename.startsWith(dir)) seen.push([request, mask(parent.id), isMain]);
      if (request === 'virtual-module') return { virtual: true };
      return original.apply(this, arguments);
    };
    try {
      return [mask(require(file)), seen];
    } finally {
      Module._load = original;
    }
  },
  // A replaced Module._resolveFilename maps requests, as module-alias does.
  () => {
    const dir = caseDir('resolve-hook');
    write(dir, 'src/target.js', 'module.exports = "aliased target";');
    const file = write(dir, 'main.js', 'module.exports = [require("@alias/target"), require.resolve("@alias/target")];');
    const original = Module._resolveFilename;
    Module._resolveFilename = function(request, parent, isMain, options) {
      if (request.startsWith('@alias/')) request = path.join(dir, 'src', request.slice('@alias/'.length));
      return original.call(this, request, parent, isMain, options);
    };
    try {
      return mask(require(file));
    } finally {
      Module._resolveFilename = original;
    }
  },
  // Module.prototype.require is what a module's require calls.
  () => {
    const dir = caseDir('prototype-require');
    write(dir, 'dep.js', 'module.exports = "dep";');
    const file = write(dir, 'main.js', 'module.exports = require("./dep");');
    const original = Module.prototype.require;
    const seen = [];
    Module.prototype.require = function(id) {
      if (this.filename && this.filename.startsWith(dir)) seen.push(id);
      return original.call(this, id);
    };
    try {
      return [require(file), seen];
    } finally {
      Module.prototype.require = original;
    }
  },
  // Module.wrap, replaced: modules compile with it.
  () => {
    const dir = caseDir('wrap');
    const file = write(dir, 'wrapped.js', 'module.exports = [typeof injectedByWrap === "undefined" ? null : injectedByWrap, __filename.endsWith("wrapped.js")];');
    const original = Module.wrap;
    Module.wrap = function(script) {
      return original('var injectedByWrap = 7;' + script);
    };
    try {
      return require(file);
    } finally {
      Module.wrap = original;
    }
  },
  // Module.wrapper, changed in place.
  () => {
    const dir = caseDir('wrapper');
    const file = write(dir, 'wrapped.js', 'module.exports = typeof extraFromWrapper === "undefined" ? null : extraFromWrapper;');
    const original = Module.wrapper[0];
    Module.wrapper[0] = original + 'var extraFromWrapper = "from wrapper";';
    try {
      return require(file);
    } finally {
      Module.wrapper[0] = original;
    }
  },
  // A module that the wrapper compiles still has its own import().
  () => {
    const dir = caseDir('wrap-import');
    write(dir, 'dep.js', 'module.exports = "imported dep";');
    const file = write(dir, 'importer.js', 'module.exports = import("./dep.js").then((ns) => ns.default);');
    return require(file);
  },
  // module._compile with source of its own.
  () => {
    const dir = caseDir('compile');
    const m = new Module(path.join(dir, 'virtual.js'), null);
    m.filename = path.join(dir, 'virtual.js');
    m.paths = Module._nodeModulePaths(dir);
    write(dir, 'sibling.js', 'module.exports = "sibling";');
    const result = m._compile('module.exports = [require("./sibling"), __filename.endsWith("virtual.js"), typeof __dirname]; return "returned";', m.filename);
    return [result, m.exports, m.loaded];
  },
  // Module.prototype.load, twice.
  () => {
    const dir = caseDir('load-twice');
    const file = write(dir, 'once.js', 'module.exports = "loaded";');
    const m = new Module(file, null);
    m.load(file);
    const first = [m.exports, m.loaded, m.filename === file, Array.isArray(m.paths)];
    return [first, attempt(() => m.load(file)).error.code];
  },
  // A missing module, and the start of its require stack (the rest is the harness's).
  () => {
    const dir = caseDir('missing');
    const file = write(dir, 'requirer.js', 'module.exports = () => require("./nothing-here");');
    try {
      require(file)();
      return 'found';
    } catch (e) {
      return [e.name, e.code, mask(e.message.split('\n').slice(0, 3)), mask(e.requireStack.slice(0, 2)),
        Object.getOwnPropertyDescriptor(e, 'requireStack').enumerable];
    }
  },
  // A module that throws leaves the cache and its parent's children.
  () => {
    const dir = caseDir('throws');
    const file = write(dir, 'thrower.js', 'throw new Error("thrown at load");');
    const before = module.children.length;
    const result = attempt(() => require(file));
    return [result, require.cache[file] === undefined, module.children.length === before];
  },
  // A require in a cycle gets the exports so far, which warn of properties they do not have.
  () => {
    const dir = caseDir('cycle');
    write(dir, 'a.js', 'exports.early = "early"; require("./b"); exports.late = "late";');
    const b = write(dir, 'b.js', 'const a = require("./a"); module.exports = { early: a.early, late: a.late, esModule: a.__esModule };');
    return withWarnings(() => {
      require(path.join(dir, 'a.js'));
      const a = require(path.join(dir, 'a.js'));
      return [require(b), Object.getPrototypeOf(a) === Object.prototype];
    });
  },
  // JSON modules.
  () => {
    const dir = caseDir('json');
    const file = write(dir, 'data.json', '﻿{"a": [1, 2], "b": null}');
    const exported = require(file);
    return [exported, require.cache[file].loaded, require(path.join(dir, 'data')) === exported];
  },
  () => {
    const dir = caseDir('json-error');
    const file = write(dir, 'bad.json', '{"a": ');
    const result = attempt(() => require(file));
    return [result.error.name, result.error.message.startsWith('<root>/') && result.error.message.includes('bad.json: '),
      require.cache[file] === undefined];
  },
  // module.createRequire.
  () => {
    const dir = caseDir('create-require');
    write(dir, 'target.js', 'module.exports = "target";');
    const fromPath = Module.createRequire(path.join(dir, 'anything.js'));
    const fromURL = Module.createRequire(url.pathToFileURL(path.join(dir, 'anything.js')));
    const fromURLString = Module.createRequire(url.pathToFileURL(path.join(dir, 'anything.js')).href);
    const fromDirectory = Module.createRequire(dir + '/');
    return [fromPath('./target'), fromURL('./target'), fromURLString('./target'), fromDirectory('./target'),
      mask(fromPath.resolve('./target')), Object.getOwnPropertyNames(fromPath)];
  },
  () => [attempt(() => Module.createRequire('relative/path.js')), attempt(() => Module.createRequire(5)),
    attempt(() => Module.createRequire('https://example.com/x.js'))],
  // module.findPackageJSON.
  () => {
    const dir = caseDir('find-package-json');
    write(dir, 'package.json', '{"name": "outer"}');
    write(dir, 'lib/a.js', '');
    write(dir, 'node_modules/dep/package.json', '{"name": "dep", "main": "main.js"}');
    write(dir, 'node_modules/dep/main.js', '');
    const from = path.join(dir, 'lib/a.js');
    return mask([Module.findPackageJSON('./a.js', from), Module.findPackageJSON('dep', from),
      Module.findPackageJSON(url.pathToFileURL(from)), Module.findPackageJSON('../package.json', url.pathToFileURL(from))]);
  },
  () => [attempt(() => Module.findPackageJSON()), attempt(() => Module.findPackageJSON('x', 5))],
  // Module._preloadModules.
  () => {
    const dir = caseDir('preload');
    const file = write(dir, 'preloaded.js', 'module.exports = { preloading: module.isPreloading, parentId: module.parent.id };');
    Module._preloadModules([file]);
    return [require(file), new Module('x').isPreloading];
  },
  // module.syncBuiltinESMExports.
  async () => {
    const ns = await import('node:path');
    const pathModule = require('path');
    const original = pathModule.extname;
    pathModule.extname = () => 'replaced';
    try {
      const before = ns.extname('a.txt');
      Module.syncBuiltinESMExports();
      const after = ns.extname('a.txt');
      return [before, after];
    } finally {
      pathModule.extname = original;
      Module.syncBuiltinESMExports();
    }
  },
  // import() of a CommonJS module goes through Module._load, from no parent.
  async () => {
    const dir = caseDir('import-load-hook');
    const file = write(dir, 'imported.cjs', 'exports.answer = 42;');
    const original = Module._load;
    const seen = [];
    Module._load = function(request, parent, isMain) {
      if (typeof request === 'string' && request.startsWith(dir)) seen.push([mask(request), parent, isMain]);
      return original.apply(this, arguments);
    };
    try {
      const ns = await import(url.pathToFileURL(file).href);
      return [ns.answer, ns.default, seen, require.cache[file].loaded];
    } finally {
      Module._load = original;
    }
  },
  // What a replaced Module._load returns for import() is the module's.
  async () => {
    const dir = caseDir('import-load-answer');
    const file = write(dir, 'replaced.cjs', 'exports.real = true;');
    const original = Module._load;
    Module._load = function(request) {
      if (typeof request === 'string' && request === file) return { replaced: true };
      return original.apply(this, arguments);
    };
    try {
      const ns = await import(url.pathToFileURL(file).href);
      return [ns.default, ns.real, require.cache[file].loaded, require.cache[file].exports];
    } finally {
      Module._load = original;
    }
  },
  // import() of a JSON module shares require's cache.
  async () => {
    const dir = caseDir('import-json');
    const file = write(dir, 'shared.json', '{"shared": true}');
    const ns = await import(url.pathToFileURL(file).href, { with: { type: 'json' } });
    const entry = require.cache[file];
    return [ns.default, require(file) === ns.default, Object.keys(entry), entry instanceof Module];
  },
  // process.dlopen.
  () => [typeof process.dlopen, process.dlopen.name, process.dlopen.length],
  // Accessors that warn when replaced.
  () => [typeof Module._stat, typeof Module._readPackage, Module._readPackage(path.join(root, 'none')).exists],
  // getCompileCacheDir without a compile cache.
  () => [Module.getCompileCacheDir(), typeof Module.flushCompileCache()],
  // Module._initPaths and NODE_PATH.
  () => {
    const dir = caseDir('node-path');
    write(dir, 'global-modules/from-node-path/index.js', 'module.exports = "found through NODE_PATH";');
    const had = Object.prototype.hasOwnProperty.call(process.env, 'NODE_PATH');
    const previous = process.env.NODE_PATH;
    process.env.NODE_PATH = path.join(dir, 'global-modules');
    try {
      Module._initPaths();
      const first = mask(Module.globalPaths[0]);
      const loaded = require('from-node-path');
      return [first, loaded];
    } finally {
      if (had) process.env.NODE_PATH = previous;
      else delete process.env.NODE_PATH;
      Module._initPaths();
    }
  },
];
// _nodeModulePaths and _resolveLookupPaths resolve the POSIX-looking inputs
// of these cases against the current drive on Windows. Their arrays then
// contain drive paths, so the POSIX fixture cannot state them.
if (process.platform === 'win32') {
  for (const index of [22, 23]) {
    module.exports[index] = () => ({ corpusSkip: 'Node on win32 resolves these POSIX-looking module paths against the current drive' });
  }
}
