// Differential cases for Node.js's punycode module, run by testdata/buffer/run.js.
// The module is required inside the first case so that the DEP0040 warning can
// be observed; later cases use the cached module.
'use strict';

const cases = [];
function add(fn) { cases.push(fn); }

let punycode;

function tick() {
  return new Promise((resolve) => process.nextTick(resolve));
}

function errorInfo(error) {
  return {
    name: error && error.name,
    code: error && error.code !== undefined ? error.code : null,
    message: String(error && error.message),
  };
}

function attempt(fn) {
  try {
    return { value: fn() };
  } catch (error) {
    return { error: errorInfo(error) };
  }
}

// DEP0040 is emitted once per process, for require and import of either name.
add(async () => {
  const warnings = [];
  const listener = (warning) => warnings.push({
    name: warning.name,
    code: warning.code === undefined ? null : warning.code,
    message: String(warning.message),
  });
  process.on('warning', listener);
  try {
    punycode = require('punycode');
    await tick();
    const initial = warnings.slice();
    const sameBare = require('punycode') === punycode;
    const sameNode = require('node:punycode') === punycode;
    const bareNamespace = await import('punycode');
    const nodeNamespace = await import('node:punycode');
    await tick();
    return {
      initial,
      afterRepeated: warnings,
      count: warnings.length,
      sameBare,
      sameNode,
      keys: Object.keys(punycode),
      namespaceKeys: Reflect.ownKeys(bareNamespace).map(String),
      sameNamespace: bareNamespace === nodeNamespace,
      namespaceDefault: bareNamespace.default === punycode,
      namespaceEncode: bareNamespace.encode === punycode.encode,
      version: punycode.version,
    };
  } finally {
    process.removeListener('warning', listener);
  }
});

// Encoding, including basic input, non-ASCII BMP input, surrogate pairs and
// unpaired surrogates.
add(() => [
  '',
  'a',
  '-',
  'abc',
  'mañana',
  'bücher',
  '例え',
  'ドメイン',
  '💩',
  'abc-é中',
  String.fromCodePoint(0x10FFFF),
  '\uD800',
  '\uDC00',
  '\uD800\uDC00',
].map((input) => [input, punycode.encode(input)]));

// Decoding valid punycode forms.
add(() => [
  '',
  'a',
  'abc-',
  'maana-pta',
  'bcher-kva',
  '2n7c',
  'xn---',
  'r8jz45g',
  'abc-a',
].map((input) => [input, punycode.decode(input)]));

// Round trips over labels with different Unicode coverage.
add(() => [
  'example',
  'mañana',
  'bücher',
  '例えドメイン',
  '💩la',
  'a-é-中-💩',
].map((input) => {
  const encoded = punycode.encode(input);
  return [input, encoded, punycode.decode(encoded), punycode.decode(encoded) === input];
}));

// RFC 3490 domain mapping, email addresses and alternate separators.
add(() => ({
  ascii: [
    'example.com',
    'mañana.com',
    'bücher.example',
    '例え.テスト',
    'user@mañana.com',
    'user@bücher.example',
    'mañana。com',
    'mañana．com',
    'mañana｡com',
    'xn--maana-pta.com',
  ].map((input) => [input, punycode.toASCII(input)]),
  unicode: [
    'example.com',
    'xn--maana-pta.com',
    'xn--bcher-kva.example',
    'user@xn--maana-pta.com',
    'xn--maana-pta。xn--nxasmq6b',
    'XN--MAANA-PTA.COM',
  ].map((input) => [input, punycode.toUnicode(input)]),
}));

// UCS-2 conversion, including surrogate pairs and unpaired surrogates.
add(() => {
  const strings = ['', 'abc', 'é', '💩', 'a💩b', '\uD800', '\uDC00', '\uD800\uDC00', '\uD800x\uDC00'];
  const decoded = strings.map((input) => [input, punycode.ucs2.decode(input)]);
  const encoded = [
    [],
    [97, 98, 99],
    [0xE9],
    [0x1F4A9],
    [0xD800],
    [0xDC00],
    [0x10FFFF],
  ].map((input) => [input, punycode.ucs2.encode(input)]);
  return { decoded, encoded };
});

// Invalid input errors are RangeErrors with punycode.js's messages.
add(() => [
  () => punycode.decode('-'),
  () => punycode.decode('é'),
  () => punycode.decode('\u0080-a'),
  () => punycode.decode('0'.repeat(10)),
  () => punycode.decode('9'.repeat(20)),
  () => punycode.ucs2.encode([0x110000]),
].map((fn) => attempt(fn)));

// Functions coerce string-like input as JavaScript's string operations do.
add(() => [
  attempt(() => punycode.encode(true)),
  attempt(() => punycode.decode(true)),
  attempt(() => punycode.toASCII(null)),
  attempt(() => punycode.toUnicode(undefined)),
  attempt(() => punycode.ucs2.encode([])),
]);

module.exports = cases;
