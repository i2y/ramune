// What Node's internalBinding('constants') and internalBinding('uv') hold on
// the system it runs on, for the tests of internal/nodeconst:
//
//   node --expose-internals internal/nodeconst/testdata/gen.js > internal/nodeconst/testdata/node_<goos>.json
//
// Lists keep Node's order: [name, value] for a constants object, [code,
// name, message] for the entries of the uv binding's error map, and the
// own property names of the uv binding.
'use strict';
const { internalBinding } = require('internal/test/binding');
const { os, fs } = internalBinding('constants');
const uv = internalBinding('uv');

const pairs = (object) => Object.keys(object).map((name) => [name, object[name]]);
const out = {
  version: process.version,
  os: Object.keys(os).map((name) => [name, typeof os[name] === 'number' ? os[name] : null]),
  dlopen: pairs(os.dlopen),
  errno: pairs(os.errno),
  signals: pairs(os.signals),
  priority: pairs(os.priority),
  fs: pairs(fs),
  uvMap: [...uv.getErrorMap()].map(([code, [name, message]]) => [code, name, message]),
  uvKeys: Object.getOwnPropertyNames(uv).map((name) => [name, typeof uv[name] === 'number' ? uv[name] : null]),
};
// One entry a line.
const names = Object.keys(out);
const lines = names.map((name, i) => {
  const value = out[name];
  const comma = i === names.length - 1 ? '' : ',';
  if (!Array.isArray(value)) return `${JSON.stringify(name)}: ${JSON.stringify(value)}${comma}`;
  return `${JSON.stringify(name)}: [\n${value.map((entry) => JSON.stringify(entry)).join(',\n')}\n]${comma}`;
});
process.stdout.write(`{\n${lines.join('\n')}\n}\n`);
