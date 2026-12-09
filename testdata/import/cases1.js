// Differential cases for import() in CommonJS modules, run by testdata/buffer/run.js. Paths
// in results are masked as <dir>, this directory, so that the results hold on any machine.
'use strict';
const path = require('path');
const util = require('util');
const { pathToFileURL } = require('url');

const dirURL = pathToFileURL(__dirname).href;
function mask(value) {
  if (typeof value !== 'string') return value;
  const masked = value.split(dirURL).join('file://<dir>').split(dirURL.slice('file://'.length)).join('<dir>').split(__dirname).join('<dir>');
  // Once the platform path is masked, its remaining separators are inside the
  // masked part. Print them as '/', so one fixture serves both platforms.
  return process.platform === 'win32' ? masked.replace(/(<dir>)([^\s'"]*)/g, (m, base, rest) => base + rest.replace(/\\/g, '/')) : masked;
}
function failure(e) {
  if (e === null || typeof e !== 'object') return { thrown: String(e) };
  return { name: e.name, code: e.code === undefined ? null : e.code, message: mask(String(e.message)), url: mask(e.url) };
}
function keys(ns) {
  return Reflect.ownKeys(ns).map(String);
}
// attempt(load) is the keys of the namespace load() fulfills with, or how it fails.
function attempt(load) {
  return Promise.resolve().then(load).then((ns) => ({ keys: keys(ns) }), failure);
}
// requireFailure is how require fails: the first lines of its message, which a require
// stack follows, and the first module of the stack.
function requireFailure(e, lines) {
  return { name: e.name, code: e.code, message: mask(e.message.split('\n').slice(0, lines).join('\n')), firstStack: mask(e.requireStack && e.requireStack[0]) };
}
// graphLog(run) is what run() fulfills with, and what the modules of fixtures/graph logged
// while they evaluated for it.
async function graphLog(run) {
  const log = require('./fixtures/graph/log.cjs');
  const start = log.length;
  const result = await run();
  return [result, log.slice(start)];
}

module.exports = [
  // The namespace of a CommonJS module.
  () => import('./fixtures/cjs.js').then((ns) => [keys(ns), Object.getPrototypeOf(ns), Object.isExtensible(ns), Object.isSealed(ns), Object.isFrozen(ns), Object.prototype.toString.call(ns), util.types.isModuleNamespaceObject(ns), util.types.isModuleNamespaceObject({})]),
  () => import('./fixtures/cjs.js').then((ns) => [ns.x, ns.y, ns.default === require('./fixtures/cjs.js'), ns['module.exports'] === ns.default, 'x' in ns, 'z' in ns, ns.z, Symbol.toStringTag in ns]),
  () => import('./fixtures/cjs.js').then((ns) => [Object.getOwnPropertyDescriptor(ns, 'x'), Object.getOwnPropertyDescriptor(ns, Symbol.toStringTag), Object.getOwnPropertyDescriptor(ns, 'z')]),
  // Writes fail: TypeErrors in strict code, false from Reflect.
  () => import('./fixtures/cjs.js').then((ns) => {
    const result = [];
    const writes = [() => { ns.x = 5; }, () => { ns.added = 1; }, () => { delete ns.x; }, () => { Object.defineProperty(ns, 'x', { value: 9 }); }, () => { Object.setPrototypeOf(ns, {}); }];
    for (const write of writes) {
      try { write(); result.push('ok'); } catch (e) { result.push(e.name); }
    }
    result.push(Reflect.set(ns, 'x', 5), Reflect.deleteProperty(ns, 'x'), Reflect.deleteProperty(ns, 'nope'), Reflect.defineProperty(ns, 'x', { value: ns.x }),
      Reflect.defineProperty(ns, 'x', { value: 6 }), Reflect.defineProperty(ns, 'x', { value: ns.x, writable: false }), Reflect.defineProperty(ns, 'added', { value: 1 }),
      Reflect.setPrototypeOf(ns, null), Reflect.setPrototypeOf(ns, {}), Reflect.preventExtensions(ns), ns.x, require('./fixtures/cjs.js').x);
    return result;
  }),
  // Each URL has one namespace; a query makes another URL for the same module.
  () => Promise.all([import('./fixtures/cjs.js'), import('./fixtures/cjs.js'), import('./fixtures/cjs.js?query'), import(path.join(__dirname, 'fixtures', 'cjs.js')),
    import(pathToFileURL(path.join(__dirname, 'fixtures', 'cjs.js')).href), import('./fixtures/../fixtures/cjs.js')])
    .then(([a, b, c, d, e, f]) => [a === b, a === c, a.default === c.default, a === d, a === e, a === f]),
  // A module evaluates once, whatever its URL.
  () => import('./fixtures/count.js').then((a) => import('./fixtures/count.js?again').then((b) => [a.count, b.count, globalThis.__importCount])),
  // An ES module's exports are live bindings.
  () => import('./fixtures/live.mjs').then((ns) => {
    const before = ns.counter;
    ns.bump();
    return [keys(ns), before, ns.counter, Object.getOwnPropertyDescriptor(ns, 'counter'), Object.getPrototypeOf(ns), Object.prototype.toString.call(ns)];
  }),
  () => import('./fixtures/typed.ts').then((ns) => [keys(ns), ns.typed]),
  // Top-level await: import() waits for the evaluation, and require refuses the module.
  () => import('./fixtures/tla.mjs').then((ns) => [keys(ns), ns.v, ns.default]),
  () => { try { require('./fixtures/tla.mjs'); return 'loaded'; } catch (e) { return requireFailure(e, 2); } },
  // require's errors.
  () => { try { require('./fixtures/nope'); return 'loaded'; } catch (e) { return requireFailure(e, 3); } },
  () => { try { require('node:nope'); return 'loaded'; } catch (e) { return requireFailure(e, 1); } },
  () => { try { return require.resolve('./fixtures/nope'); } catch (e) { return requireFailure(e, 1); } },
  // JSON modules need the type attribute, and share require's module unless the URL has a query.
  () => attempt(() => import('./fixtures/data.json')),
  () => import('./fixtures/data.json', { with: { type: 'json' } }).then((ns) => [keys(ns), ns.default, ns.default === require('./fixtures/data.json')]),
  () => import('./fixtures/data.json?fresh', { with: { type: 'json' } }).then((ns) => [ns.default, ns.default === require('./fixtures/data.json')]),
  () => import('./fixtures/bom.json', { with: { type: 'json' } }).then((ns) => ns.default),
  () => import('./fixtures/bad.json', { with: { type: 'json' } }).then(() => 'loaded', (e) => [e.name, mask(e.message).startsWith('<dir>/fixtures/bad.json: ')]),
  // Import attributes, which a module that is already loaded does not check.
  () => attempt(() => import('./fixtures/cjs.js', { with: { type: 'json' } })),
  () => attempt(() => import('./fixtures/unloaded.js', { with: { type: 'css' } })),
  () => attempt(() => import('./fixtures/unloaded.js', { with: { lang: 'en' } })).then((result) => [result, Object.keys(require.cache).some((file) => file.endsWith('unloaded.js'))]),
  () => attempt(() => import('./fixtures/cjs.js', { with: { lang: 'en' } })),
  () => attempt(() => import('./fixtures/cjs.js', { assert: { type: 'json' } })),
  () => attempt(() => import('./fixtures/cjs.js', undefined)),
  () => attempt(() => import('./fixtures/cjs.js', { with: undefined })),
  // The arguments are checked as V8 checks them, and the Promise rejects.
  () => attempt(() => import('./fixtures/cjs.js', 5)),
  () => attempt(() => import('./fixtures/cjs.js', null)),
  () => attempt(() => import('./fixtures/cjs.js', { with: 5 })),
  () => attempt(() => import('./fixtures/cjs.js', { with: { type: 5 } })),
  () => attempt(() => import('./fixtures/cjs.js', { get with() { throw new Error('with getter'); } })),
  () => attempt(() => import(Symbol('specifier'))),
  () => attempt(() => import({ toString() { return './fixtures/cjs.js'; } })),
  () => { const p = import(Symbol('specifier')); p.catch(() => {}); return [p instanceof Promise, Object.getPrototypeOf(p) === Promise.prototype]; },
  // Resolution errors.
  () => attempt(() => import('./fixtures/nope.js')),
  () => attempt(() => import('./fixtures/nope.js?query#hash')),
  () => attempt(() => import('nope-package')),
  () => attempt(() => import('nope-package/sub/path.js')),
  () => attempt(() => import('@scope/nope/sub')),
  () => attempt(() => import('@scope')),
  () => attempt(() => import('.hidden')),
  () => attempt(() => import('bad%name')),
  () => attempt(() => import('node:nope')),
  () => attempt(() => import('https://example.com/module.js')),
  () => attempt(() => import('file:///nonexistent/module.js')),
  () => attempt(() => import('./fixtures/a%2Fb.js')),
  () => attempt(() => import('./fixtures/empty_dir')),
  // Node takes only the file a URL names; Ramune also tries extensions and indexes.
  () => attempt(() => import('./fixtures/dir')),
  () => attempt(() => import('./fixtures/sibling')),
  () => attempt(() => import('data:text/javascript,export default 1')),
  // Builtin modules.
  () => Promise.all([import('string_decoder'), import('node:string_decoder')])
    .then(([a, b]) => [a === b, keys(a), a.default === require('string_decoder'), a.StringDecoder === require('string_decoder').StringDecoder]),
  () => import('node:path').then((ns) => [ns.default === require('path'), ns.join === require('path').join, 'default' in ns, util.types.isModuleNamespaceObject(ns)]),
  // A module's import() resolves from the module.
  () => require('./fixtures/lib/helper.js').load().then((ns) => ns.sibling),
  () => import('./fixtures/importer.mjs').then((ns) => ns.load()).then((ns) => ns.sibling),
  // An evaluation that throws rejects each import() of the URL with the same error.
  () => attempt(() => import('./fixtures/throws.js')).then((first) => attempt(() => import('./fixtures/throws.js')).then((second) => [first, second, globalThis.__throwsCount])),
  // The Promise fulfills in a later job.
  () => new Promise((resolve) => {
    const order = [];
    import('./fixtures/cjs.js').then(() => order.push('import'));
    Promise.resolve().then(() => order.push('microtask'));
    setTimeout(() => { order.push('timer'); resolve(order); }, 0);
    order.push('sync');
  }),
  // util.inspect.
  () => import('./fixtures/sibling.js').then((ns) => util.inspect(ns)),
  () => import('./fixtures/live.mjs').then((ns) => util.inspect(ns)),
  // The exports of a CommonJS module are the names Node's lexer finds in its source.
  () => import('./fixtures/lexer.js').then((ns) => [keys(ns), ns.hidden, ns.present, ns.absent, 'absent' in ns]),
  () => import('./fixtures/array.js').then((ns) => [keys(ns), ns.default]),
  () => import('./fixtures/instance.js').then((ns) => keys(ns)),
  () => import('./fixtures/reexport.js').then((ns) => [keys(ns), ns.x]),
  () => import('./fixtures/esmodule.js').then((ns) => [keys(ns), ns.named, ns.default === require('./fixtures/esmodule.js'), ns.__esModule]),
  () => import('./fixtures/primitive.js').then((ns) => [keys(ns), ns.default]),
  () => import('./fixtures/getter.js').then((ns) => [keys(ns), ns.ok, ns.bad]),
  () => import(__filename).then((ns) => [keys(ns), Array.isArray(ns.default)]),
  // The lexer reads the source of the imported module without its byte order mark, and
  // that of a module it re-exports as require reads files.
  () => import('./fixtures/lexer_bom.js').then((ns) => [keys(ns), ns.bom]),
  () => import('./fixtures/lexer_bom_reexport.js').then((ns) => [keys(ns), 'target' in ns]),
  // A module a CommonJS module re-exports is in require.cache, not loaded, until something
  // requires it, and has no parent.
  () => import('./fixtures/lexer_hint.js').then((ns) => {
    const entry = require.cache[require.resolve('./fixtures/lexer_hint_target.js')];
    return [keys(ns), ns.ht, entry !== undefined, entry && entry.loaded, entry && entry.parent === undefined];
  }),
  () => [require('./fixtures/lexer_hint_target.js').ht, require.cache[require.resolve('./fixtures/lexer_hint_target.js')].loaded],
  () => import('./fixtures/lexer_parent.js').then((ns) => [keys(ns), ns.hasParent, require.cache[require.resolve('./fixtures/lexer_parent.js')].children.map((m) => path.basename(m.id))]),
  // A module in a cycle of re-exports keeps the names found when the cycle came back to it.
  () => import('./fixtures/lexer_cycle_a.js').then((ns) => keys(ns)),
  () => import('./fixtures/lexer_cycle_b.js').then((ns) => keys(ns)),
  // Exports that are null fail when the module has export names.
  () => import('./fixtures/lexer_null.js').then(() => 'fulfilled', (e) => e.name),
  // Builtin modules, JSON and specifiers that do not resolve add no names.
  () => import('./fixtures/lexer_builtin.js').then((ns) => [keys(ns), ns.default === require('fs')]),
  () => import('./fixtures/lexer_json.js').then((ns) => keys(ns)),
  () => import('./fixtures/lexer_unresolved.js').then((ns) => keys(ns)),
  // A CommonJS TypeScript module is lexed without its types.
  () => import('./fixtures/lexer_typed.ts').then((ns) => [keys(ns), ns.t]),
  // import.meta of an ES module: an object without a prototype, made once, whose keys
  // are dirname, filename, main, resolve and url.
  () => import('./fixtures/meta.mjs').then((ns) => {
    const meta = ns.meta;
    const descriptors = Reflect.ownKeys(meta).map((key) => {
      const d = Object.getOwnPropertyDescriptor(meta, key);
      return [String(key), typeof d.value, d.writable, d.enumerable, d.configurable];
    });
    return [descriptors, Object.getPrototypeOf(meta), Object.isExtensible(meta), ns.again() === meta, mask(meta.url), mask(meta.filename), mask(meta.dirname),
      meta.main, meta.resolve.name, meta.resolve.length, meta.resolve === meta.resolve];
  }),
  // import.meta.resolve resolves as the module's import would, without loading anything,
  // and gives the URL of a module it does not find; its second argument changes nothing.
  () => import('./fixtures/meta.mjs').then(({ meta }) => {
    const specifiers = ['./cjs.js', './missing.js', '../fixtures/', './dir', 'fs', 'node:path', 'node:nope', 'https://example.com/a.js',
      'data:text/javascript,1', './cjs.js?q#h', 'file:///abs/x.mjs'];
    return specifiers.map((specifier) => mask(meta.resolve(specifier))).concat(mask(meta.resolve('./cjs.js', 'file:///elsewhere/')));
  }),
  // It takes its specifier as a string.
  () => import('./fixtures/meta.mjs').then(({ meta }) => {
    const calls = [() => meta.resolve('nonexistent-package-for-import-meta'), () => meta.resolve(), () => meta.resolve(Symbol('s')),
      () => meta.resolve({ toString() { return './cjs.js'; } })];
    return calls.map((call) => {
      try {
        return mask(call());
      } catch (e) {
        return failure(e);
      }
    });
  }),
  // Each module has its own import.meta, and a module import() loads is not the main one.
  () => import('./fixtures/meta_static.mjs').then((ns) => [mask(ns.meta.url), mask(ns.imported.url), ns.meta === ns.imported, ns.meta.main, ns.imported.main]),
  // A TypeScript ES module's.
  () => import('./fixtures/meta_typed.mts').then((ns) => [mask(ns.url), mask(ns.filename), mask(ns.dirname), ns.main]),
  // import.meta is module syntax: a file whose format nothing else decides is an ES module.
  () => import('./fixtures/meta_detect.js').then((ns) => [keys(ns), mask(globalThis.__metaDetectURL)]),
  // require of an ES module.
  () => mask(require('./fixtures/meta.mjs').meta.url),
  // A CommonJS module has none.
  () => import('./fixtures/meta_commonjs.cjs').then(() => 'fulfilled', (e) => e.name),
  // A module that does not parse fails with a SyntaxError (whose message is the parser's).
  () => import('./fixtures/syntax_error.mjs').then(() => 'fulfilled', (e) => [typeof e, e.name, e instanceof SyntaxError, Object.getPrototypeOf(e) === SyntaxError.prototype]),
  () => {
    try {
      require('./fixtures/syntax_error.mjs');
      return 'loaded';
    } catch (e) {
      return [typeof e, e.name, e instanceof SyntaxError];
    }
  },
  () => import('./fixtures/syntax_error.mts').then(() => 'fulfilled', (e) => [typeof e, e.name, e instanceof SyntaxError]),
  // The module of a data: URL: an ES module, whose source is the URL's body (percent-decoded,
  // or base64), of the JavaScript MIME types in any case and with a UTF-8 charset parameter.
  () => Promise.all(['data:text/javascript,export default 1', 'data:text/javascript;base64,ZXhwb3J0IGRlZmF1bHQgMg==',
    'data:text/javascript;charset=utf-8,export default 3', 'data:TEXT/JAVASCRIPT,export default 4', 'data:application/javascript,export default 5',
    'data:text/javascript;charset=latin1,export default 6', 'data:text/javascript ; charset=UTF8,export default 7', 'data:text/javascript,%65xport default 8',
    'data:text/javascript,export default "%E3%81%82"', 'data:text/javascript,export default 1#fragment'].map((url) => import(url).then((ns) => [keys(ns), ns.default], failure))),
  // Each URL has one module, and a module evaluates once.
  () => Promise.all([import('data:text/javascript,globalThis.__dataCount = (globalThis.__dataCount || 0) + 1; export default globalThis.__dataCount'),
    import('data:text/javascript,globalThis.__dataCount = (globalThis.__dataCount || 0) + 1; export default globalThis.__dataCount'),
    import('data:text/javascript,globalThis.__dataCount = (globalThis.__dataCount || 0) + 1; export default globalThis.__dataCount;')])
    .then(([a, b, c]) => [a === b, a === c, a.default, c.default, globalThis.__dataCount]),
  // A JSON module needs the type json; other types and MIME types fail as Node's loader does.
  () => Promise.all([undefined, { with: { type: 'json' } }].map((options) => import('data:application/json,{"a":[1,2]}', options).then((ns) => [keys(ns), ns.default], failure))),
  () => Promise.all([['data:application/json,{bad', { with: { type: 'json' } }], ['data:text/javascript,export default 1', { with: { type: 'json' } }],
    ['data:text/plain,hi'], ['data:,1'], ['data:text/plain,hi', { with: { type: 'json' } }], ['data:text/javascript;base64,!!!'],
    ['data:text/javascript,export default 1', { with: { type: 'css' } }], ['data:text/javascript,throw new RangeError("from data")']]
    .map(([url, options]) => import(url, options).then((ns) => ['fulfilled', keys(ns)], (e) => {
      // JSON.parse's own message is the engine's: only the URL Node puts before it is compared.
      const message = e.name === 'SyntaxError' ? e.message.slice(0, e.message.indexOf(': ') + 2) : e.message;
      return [e.name, e.code === undefined ? null : e.code, message];
    }))),
  // Its imports: builtin modules, and absolute URLs; a relative or bare specifier cannot resolve
  // from it, and import.meta.resolve likewise.
  () => Promise.all(['data:text/javascript,import fs from "fs"; export default typeof fs.readFileSync',
    'data:text/javascript,import p from "node:path"; export default p.sep === (process.platform === "win32" ? String.fromCharCode(92) : "/")',
    'data:text/javascript,export { default } from "data:text/javascript,export default 9"',
    'data:text/javascript,export default (await import("data:application/json,[3]", { with: { type: "json" } })).default',
    'data:text/javascript,import "./x.js"', 'data:text/javascript,import "/abs.js"', 'data:text/javascript,import "some-package"',
    'data:text/javascript,export default await import("./x.js")']
    .map((url) => import(url).then((ns) => ['fulfilled', ns.default], (e) => [e.name, e.code, e.message]))),
  () => import('data:text/javascript,export const u = import.meta.url, k = Reflect.ownKeys(import.meta), m = import.meta.main, f = import.meta.filename, d = import.meta.dirname, r = import.meta.resolve("fs"), p = Object.getPrototypeOf(import.meta)')
    .then((ns) => [ns.u, ns.k, ns.m, ns.f, ns.d, ns.r, ns.p]),
  () => import('data:text/javascript,export function resolve(s) { return import.meta.resolve(s); }').then((ns) => {
    try {
      return ns.resolve('./x.js');
    } catch (e) {
      return [e.name, e.code, e.message];
    }
  }),
  // An ES module's static import of one, and require of one, which require does not load.
  () => import('./fixtures/data_importer.mjs').then((ns) => [ns.value, ns.json]),
  () => {
    try {
      require('data:text/javascript,export default 1');
      return 'loaded';
    } catch (e) {
      return [e.name, e.code];
    }
  },
  // Node's formatTypeMap has no TypeScript format, so the type attribute of a TypeScript
  // module is ignored; other attributes fail, and so does a JavaScript module's type.
  () => Promise.all([['./fixtures/attributes.mts?json', { type: 'json' }], ['./fixtures/attributes.mts?css', { type: 'css' }],
    ['./fixtures/attributes.mts?javascript', { type: 'javascript' }], ['./fixtures/attributes.cts?json', { type: 'json' }],
    ['./fixtures/attributes.mts?foo', { foo: 'bar' }], ['./fixtures/attributes.mjs?javascript', { type: 'javascript' }]]
    .map(([specifier, attributes]) => import(specifier, { with: attributes }).then((ns) => ['fulfilled', ns.default], (e) => [e.name, e.code]))),
  // The cache of the loader has an entry per URL and type, where no type is the type javascript.
  async () => {
    const out = [];
    for (const attributes of [{ type: 'javascript' }, { foo: 'bar' }, {}, { type: 'json' }]) {
      out.push(await import('./fixtures/attributes.mts?cached', { with: attributes }).then((ns) => ['fulfilled', ns.default], (e) => [e.name, e.code]));
    }
    out.push(await import('./fixtures/attributes.mjs?cached', { with: { type: 'javascript' } }).then(() => 'fulfilled', (e) => e.code));
    out.push(await import('./fixtures/attributes.mjs?cached').then((ns) => ns.default, (e) => e.code));
    return out;
  },
  // An ES module has a module per URL: a query or a fragment makes a module of its own, which
  // evaluates once and whose import.meta.url keeps them; an empty query or fragment does not.
  async () => {
    const plain = await import('./fixtures/url_module.mjs');
    const query = await import('./fixtures/url_module.mjs?a=1');
    const fragment = await import('./fixtures/url_module.mjs#f');
    const again = await import('./fixtures/url_module.mjs?a=1');
    const empty = await import('./fixtures/url_module.mjs?#');
    const both = await import('./fixtures/url_module.mjs?a=1#f');
    return [plain === query, plain === fragment, query === again, plain === empty, query === both,
      [plain, query, fragment, both].map((ns) => [ns.count, ns.url, ns.filenameHasSuffix]), globalThis.__urlModuleCount];
  },
  // A static import with a query takes the module of its URL, which import() shares.
  async () => {
    const importer = await import('./fixtures/url_importer.mjs');
    const direct = await import('./fixtures/url_module.mjs?static');
    return [importer.count, importer.url, direct.count, direct.url, globalThis.__urlModuleCount];
  },
  // A CommonJS module has one module per file, whatever the query.
  async () => {
    const a = await import('./fixtures/url_module.cjs?a');
    const b = await import('./fixtures/url_module.cjs?b#c');
    const c = await import('./fixtures/url_module.cjs');
    return [a === b, a.default === b.default, a.default === c.default, a.default.count, globalThis.__urlCommonJSCount];
  },
  // A module with top-level await evaluates once per URL too.
  () => Promise.all([import('./fixtures/url_tla.mjs?x'), import('./fixtures/url_tla.mjs?y'), import('./fixtures/url_tla.mjs?x')])
    .then(([x, y, again]) => [x === again, x === y, x.count, y.count, x.url, y.url, globalThis.__urlAwaitCount]),
  // The modules an ES module requests evaluate before it, in order: one with top-level await
  // does not hold up the next, and the module waits for it (ECMA-262's InnerModuleEvaluation).
  () => graphLog(() => import('./fixtures/graph/uses_tla.mjs').then((ns) => [ns.sum, ns.other])),
  () => graphLog(() => import('./fixtures/graph/uses_tla_twice.mjs').then((ns) => ns.sum)),
  // The graph links before any of its modules evaluates: a request that does not resolve, at
  // any depth, or a module that does not parse fails the import, and nothing evaluates.
  () => graphLog(() => import('./fixtures/graph/missing_later.mjs').then(() => 'fulfilled', (e) => [e.name, e.code])),
  () => graphLog(() => import('./fixtures/graph/deep_missing.mjs').then(() => 'fulfilled', (e) => [e.name, e.code])),
  () => graphLog(() => import('./fixtures/graph/syntax_later.mjs').then(() => 'fulfilled', (e) => e.name)),
  // The import attributes of static imports are validated as the graph links.
  () => graphLog(() => import('./fixtures/graph/json_without_type.mjs').then(() => 'fulfilled', (e) => [e.name, e.code])),
  () => graphLog(() => import('./fixtures/graph/json_with_type.mjs').then((ns) => ns.data)),
  // The failure of a module with top-level await is that of the modules that wait for it.
  () => graphLog(() => import('./fixtures/graph/uses_tla_throws.mjs').then(() => 'fulfilled', (e) => [e.name, e.message])),
  // require does not take a module whose graph has top-level await, and nothing evaluates.
  () => graphLog(() => {
    try {
      require('./fixtures/graph/required.mjs');
      return 'loaded';
    } catch (e) {
      return e.code;
    }
  }),
  // A cycle: the module the cycle comes back from evaluates first.
  () => graphLog(() => import('./fixtures/graph/cycle_a.mjs').then(async (ns) => [ns.a, (await import('./fixtures/graph/cycle_b.mjs')).readA()])),
  // After import() evaluated them, require still does not take a module with top-level await,
  // or one whose graph has one (Node's GetNamespaceSync), and takes the others.
  () => import('./fixtures/graph/uses_tla.mjs').then(() => ['uses_tla.mjs', 'tla.mjs', 'sync.mjs'].map((file) => {
    try {
      return Object.keys(require('./fixtures/graph/' + file));
    } catch (e) {
      return e.code;
    }
  })),
  // An ES module has none of the bindings of a CommonJS module's wrapper: it may declare
  // exports, require, module, __filename and __dirname itself, and where it does not,
  // they are not defined.
  async () => {
    const ns = await import('./fixtures/cjs_names.mjs');
    const free = await import('./fixtures/cjs_names_free.mjs');
    const typed = await import('./fixtures/cjs_names.mts');
    return [keys(ns), mask(ns.dirname), mask(ns.filename), ns.requireType, ns.sep, ns.module, ns.exports,
      ns.shorthand, ns.inner({ exports: 1 }), free.types, free.callRequire(), typed.dirnameIsFixtures];
  },
  // The ReferenceError of such a use that a module's evaluation throws says so.
  () => Promise.all(['./fixtures/cjs_names_require.mjs', './fixtures/cjs_names_module.mjs'].map((file) => attempt(() => import(file)))),
];
// Windows's ESM loader rejects Windows absolute paths and file: URLs whose
// path is not a Windows absolute path. Node gives these failures there, so
// these POSIX-oriented cases cannot share the fixture.
if (process.platform === 'win32') {
  const reasons = {
    4: "Node on win32 rejects a Windows absolute path in import(); use a file: URL",
    43: "Node on win32 rejects file:///nonexistent/module.js because its path is not a Windows absolute path",
    64: "Node on win32 rejects import(__filename), a Windows absolute path; use a file: URL",
    78: "Node on win32 rejects file:///abs/x.mjs because its path is not a Windows absolute path",
  };
  for (const [index, reason] of Object.entries(reasons)) module.exports[index] = () => ({ corpusSkip: reason });
}
