// Stack positions in code Ramune transforms before it runs it: ES modules
// (which tsgo compiles to CommonJS), TypeScript (whose types tsgo strips by
// printing the code again), and the import(), import.meta and top-level
// await rewrites (internal/importcall, tsgotranspile). Node runs a file's
// source as it is, TypeScript with its types replaced by spaces, so its
// frames' lines and columns are the file's. Each case writes its modules to
// a temporary directory and returns the frames in them, the directory
// masked.
'use strict';
const fs = require('fs');
const os = require('os');
const path = require('path');
const { pathToFileURL } = require('url');

function fixture(files) {
  const dir = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'stackpos-')));
  for (const [name, text] of Object.entries(files)) fs.writeFileSync(path.join(dir, name), text);
  return dir;
}
function frames(stack, dir) {
  return String(stack).split('\n').filter((line) => line.includes(dir))
    .map((line) => line.trim().split(pathToFileURL(dir).href).join('<url>').split(dir).join('<dir>'));
}
async function load(dir, name) {
  try {
    return await import(pathToFileURL(path.join(dir, name)).href);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}
function loadCommonJS(dir, name) {
  try {
    return require(path.join(dir, name));
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}

module.exports = [
  // 0: frames across an import, with the module's own top-level frame.
  // (No call is in a tail position: Ekuma runs strict mode's tail calls in
  // place of their callers' frames, as ECMA-262 says, and V8 does not.)
  async () => {
    const dir = fixture({
      'lib.mjs': 'export function helper() {\n  return new Error("here").stack;\n}\n',
      'entry.mjs': 'import { helper } from "./lib.mjs";\n\nfunction main() {\n  const stack = helper();\n  return stack;\n}\nexport const stack = main();\n',
    });
    return frames((await load(dir, 'entry.mjs')).stack, dir);
  },
  // 1: calls of a default import, of a namespace's function, of a renamed
  // import, and of a parenthesized callee.
  async () => {
    const dir = fixture({
      'lib.mjs': 'export default function d() { return new Error("d").stack; }\nexport function f() { return new Error("f").stack; }\n',
      'entry.mjs': 'import d, * as ns from "./lib.mjs";\nimport { f as g } from "./lib.mjs";\nexport const stacks = [d(), ns.f(), g(),\n  (0, ns.f)()];\n',
    });
    return (await load(dir, 'entry.mjs')).stacks.map((stack) => frames(stack, dir));
  },
  // 2: an error after import.meta on the same line.
  async () => {
    const dir = fixture({
      'entry.mjs': 'const where = import.meta.url; export const stack = new Error(where.slice(0, 4)).stack;\n',
    });
    return frames((await load(dir, 'entry.mjs')).stack, dir);
  },
  // 3: an error after a use of an ES module's own require on the same line.
  async () => {
    const dir = fixture({
      'entry.mjs': 'const require = (x) => x; export const stack = [require("a"), new Error("r").stack][1];\n',
    });
    return frames((await load(dir, 'entry.mjs')).stack, dir);
  },
  // 4: errors after top-level awaits, one on the await's line.
  async () => {
    const dir = fixture({
      'entry.mjs': 'await null;\nexport const first = new Error("a").stack;\nconst v = await Promise.resolve(2); export const second = new Error(String(v)).stack;\n',
    });
    const m = await load(dir, 'entry.mjs');
    return [frames(m.first, dir), frames(m.second, dir)];
  },
  // 5: a TypeScript module with types, generics, casts and non-null
  // assertions before the error.
  async () => {
    const dir = fixture({
      'entry.mts': [
        'interface Point { x: number; y: number }',
        'type Pair<T> = [T, T];',
        'function make<T>(a: T, b: T): Pair<T> { return [a, b]; }',
        'export function where(p: Point): string {',
        '  const q = (p as Point)!; const pair = make<number>(q.x, q.y);',
        '  return new Error(String(pair[0])).stack!;',
        '}',
        'export const stack: string = where({ x: 1, y: 2 });',
        '',
      ].join('\n'),
    });
    return frames((await load(dir, 'entry.mts')).stack, dir);
  },
  // 6: a CommonJS TypeScript module.
  () => {
    const dir = fixture({
      'entry.cts': 'interface A { a: number }\nfunction f(a: A): string {\n  const n: number = a.a as number;\n  return new Error(String(n)).stack as string;\n}\nmodule.exports = { stack: f({ a: 1 }) };\n',
    });
    return frames(loadCommonJS(dir, 'entry.cts').stack, dir);
  },
  // 7: a .ts file of a package whose type is module.
  async () => {
    const dir = fixture({
      'package.json': '{"type":"module"}',
      'entry.ts': 'type Id = string;\nconst id: Id = "x";\nexport function g(): string { return new Error(id).stack as string; }\nexport const stack: string = g();\n',
    });
    return frames((await load(dir, 'entry.ts')).stack, dir);
  },
  // 8: frames of callbacks: a timer's, a promise reaction's, Array's map.
  async () => {
    const dir = fixture({
      'entry.mjs': [
        'export const timer = new Promise((resolve) => setTimeout(() => resolve(new Error("t").stack), 0));',
        'export const reaction = Promise.resolve().then(() => new Error("p").stack);',
        'export const mapped = [1].map(() => new Error("m").stack)[0];',
        '',
      ].join('\n'),
    });
    const m = await load(dir, 'entry.mjs');
    return [frames(await m.timer, dir), frames(await m.reaction, dir), frames(m.mapped, dir)];
  },
  // 9: Error.prepareStackTrace's CallSites in a TypeScript module.
  async () => {
    const dir = fixture({
      'entry.mts': [
        'type Site = { getFunctionName(): string | null; getLineNumber(): number | null; getColumnNumber(): number | null };',
        'export function sites(): string[] {',
        '  const saved = Error.prepareStackTrace;',
        '  Error.prepareStackTrace = (_error: Error, calls: unknown) => calls;',
        '  const calls = new Error().stack as unknown as Site[];',
        '  Error.prepareStackTrace = saved;',
        '  return calls.slice(0, 2).map((c: Site) => c.getFunctionName() + " " + c.getLineNumber() + ":" + c.getColumnNumber());',
        '}',
        'export const list: string[] = sites();',
        '',
      ].join('\n'),
    });
    return (await load(dir, 'entry.mts')).list;
  },
  // 10: Error.captureStackTrace on an object.
  async () => {
    const dir = fixture({
      'entry.mjs': 'export function capture() {\n  const o = {}; Error.captureStackTrace(o);\n  return o.stack;\n}\nexport const stack = capture();\n',
    });
    return frames((await load(dir, 'entry.mjs')).stack, dir);
  },
  // 11: a CommonJS module with an import() call before the error on its
  // line.
  () => {
    const dir = fixture({
      'other.mjs': 'export {};\n',
      'entry.cjs': 'const p = import("./other.mjs").catch(() => {}); module.exports = new Error("c").stack;\n',
    });
    return frames(loadCommonJS(dir, 'entry.cjs'), dir);
  },
  // 12: an ES module with a hashbang.
  async () => {
    const dir = fixture({
      'entry.mjs': '#!/usr/bin/env node\nexport const stack = new Error("h").stack;\n',
    });
    return frames((await load(dir, 'entry.mjs')).stack, dir);
  },
  // 13: characters outside the BMP before the error, in a TypeScript
  // module: columns count UTF-16 code units.
  async () => {
    const dir = fixture({
      'entry.mts': 'const s: string = "\u{1F600}\u{1F600}"; export const stack: string = new Error(s).stack!;\n',
    });
    return frames((await load(dir, 'entry.mts')).stack, dir);
  },
  // 14: the same in a CommonJS module that runs as it is.
  () => {
    const dir = fixture({
      'entry.cjs': 'const s = "\u{1F600}\u{1F600}"; module.exports = new Error(s).stack;\n',
    });
    return frames(loadCommonJS(dir, 'entry.cjs'), dir);
  },
  // 15: this at the top level of an ES module.
  async () => {
    const dir = fixture({ 'entry.mjs': 'export const kind = typeof this;\n' });
    return (await load(dir, 'entry.mjs')).kind;
  },
  // 16: util.getCallSites in an ES module.
  async () => {
    const dir = fixture({
      'entry.mjs': 'import { getCallSites } from "node:util";\nfunction f() {\n  const sites = getCallSites(2);\n  return sites;\n}\nexport const sites = f().map((s) => s.functionName + " " + s.lineNumber + ":" + (s.columnNumber ?? s.column));\n',
    });
    return (await load(dir, 'entry.mjs')).sites;
  },
  // 17: method calls and a constructor in a TypeScript module.
  async () => {
    const dir = fixture({
      'entry.mts': [
        'class K { m(): string { return new Error("m").stack!; } }',
        'const k: K = new K();',
        'const o: { k: K } = { k };',
        'class C { s: string; constructor() { this.s = new Error("c").stack!; } }',
        'export const stacks: string[] = [k.m(), o.k.m(), new C().s];',
        '',
      ].join('\n'),
    });
    return (await load(dir, 'entry.mts')).stacks.map((stack) => frames(stack, dir));
  },
];
