// What Node's package.json reader (BindingData::ParsePackageJSON in
// src/node_modules.cc, over simdjson's on-demand parser) makes of each text of
// a corpus, for parsePackageJSON (nodemodules.go):
//
//   node --expose-internals testdata/packagejson/gen.js > testdata/packagejson/node1.json
//
// The corpus is the texts below and texts made from a seeded random generator
// (PACKAGE_JSON_RANDOM_CASES of them, 500 by default), so a run prints the
// same file. Each entry has the text (or its bytes in base64, when they are
// not UTF-8) and the reader's result: "invalid" when it throws
// ERR_INVALID_PACKAGE_CONFIG, or the fields it keeps, [name, main, type,
// imports, exports, private], with null for what the text does not set.
//
// Node v26.14.0 bundles simdjson 5.1.1, which parsePackageJSON follows. A Node
// built with another simdjson (Homebrew's links the system's, 5.3.0) rejects
// more malformed texts; pinned1.json holds parsePackageJSON's result for the
// texts where the two differ, with the reason.
'use strict';
const fs = require('fs');
const os = require('os');
const path = require('path');
const { internalBinding } = require('internal/test/binding');
const { readPackageJSON } = internalBinding('modules');

const texts = [
  // Fields and the values Node keeps of them.
  '{}',
  '{"name":"a","main":"m.js","type":"module","private":true,"exports":"./e.js","imports":{"#x":"./x.js"}}',
  '{"type":"commonjs"}',
  '{"type":"other"}',
  '{"type":"modul\\u0065"}',
  '{"type":1}',
  '{"type":null}',
  '{"type":["module"]}',
  '{"name":1}',
  '{"name":null}',
  '{"name":"a","name":"b"}',
  '{"name":"a","name":2}',
  '{"main":1}',
  '{"main":{"a":1}}',
  '{"main":"a","main":2}',
  '{"main":2,"main":"b"}',
  '{"main":"\\q","name":"n"}',
  '{"main":"\\ud800","name":"n"}',
  '{"exports": { ".": "./a",\n  "./b" : [ "./b.js" ] } }',
  '{"exports":["./a.js",null]}',
  '{"exports":"./a\\u0062.js"}',
  '{"exports":"\\q"}',
  '{"exports":null}',
  '{"exports":false}',
  '{"exports":12}',
  '{"exports":hello}',
  '{"exports":{"a":1},"exports":null}',
  '{"exports":{"a":1},"exports":"./s.js"}',
  '{"exports":{"a":1}   ,"name":"n"}',
  '{"exports":[1 ]  }',
  '{"exports":{}  }',
  '{"exports":[]}',
  '{"exports":{1:2}}',
  '{"exports":{12:2},"name":"n"}',
  '{"exports":{"a" 1}}',
  '{"exports":{"a":1,2}}',
  '{"exports":{[1]}}',
  '{"exports":{1}',
  '{"exports":[1},"name":"n"}',
  '{"exports":[[1],2]}',
  '{"exports":{"a":{"b":[1,{"c":"}"}]}},"name":"n"}',
  '{"imports":["./a"]}',
  '{"imports":3}',
  '{"imports":"#a"}',
  '{"private":false}',
  '{"private":"yes"}',
  '{"private":null}',
  '{"private":truex}',
  '{"private":true"x"}',
  '{"private":true}',
  '{"private":false,"private":1}',
  '{"scripts":{"a":"b"}}',
  '{"scripts":"x"}',
  '{"scripts":1}',
  '{"scripts":hello}',
  '{"scripts":{1:2}}',
  '{"scripts":{"a" 1}}',
  // Keys compare as they are written.
  '{"n\\u0061me":1}',
  '{"name\\"":1}',
  '{"Name":1}',
  '{"\\q":1,"name":"n"}',
  '{"\\ud800":1,"name":"n"}',
  // White space, byte order marks and escapes.
  '﻿{"name":"bom"}',
  '﻿﻿{"name":"bom"}',
  ' \t\r\n{ "name" : "ws" , "type" : "module" } \n',
  '{"name":"\\u00e9\\ud83d\\ude00\\n\\t\\"\\\\\\/\\b\\f\\r"}',
  '{"name":"\\u0000"}',
  '{"name":"\\ud800"}',
  '{"name":"\\udc00"}',
  '{"name":"\\ud800\\u0041"}',
  '{"name":"\\ud800x"}',
  '{"name":"\\u12"}',
  '{"name":"\\u12g4"}',
  '{"name":"\\q"}',
  // Values Node only skips.
  '{"x":{"y":[1,{"z":"}]"}]},"name":"n"}',
  '{"x":"a\\"}","name":"n"}',
  '{"x":01,"name":"n"}',
  '{"x":tru,"name":"n"}',
  '{"x":hello,"name":"n"}',
  '{"x":1"b}","name":"n"}',
  '{"x":"a""b","name":"n"}',
  '{"x":1 2,"name":"n"}',
  '{"x":"b":1}',
  '{"x":"b":1}}',
  '{"a":}',
  '{"a":}}',
  '{"x"::1,"name":"n"}',
  '{"x":"{[","name":"n"}',
  '{"x":[1,2,"name":"n"}',
  // Texts that are not one object.
  '',
  ' ',
  '[]',
  '"x"',
  '1',
  '{',
  '{"name":"a"',
  '{"name":}',
  '{"name":"a",}',
  '{"name":"a"} x',
  '{"name":"a"} }',
  '{"name":"a"}}',
  '{"name":"a"} ]',
  '{"name":"a"}{"name":"b"}',
  '{"name":"a"},{}',
  '{"name":"a"} "x"',
  '{"name":"a"} x}',
  '// c\n{"name":"a"}',
  '{"name":"a\nb"}',
  '{"x":"a\tb","name":"n"}',
  Buffer.from('{"x":"\xff","name":"n"}', 'latin1'),
  Buffer.from('{"name":"n"}\xff', 'latin1'),
  Buffer.from('{"name":"\xed\xa0\x80"}', 'latin1'),
  '{"x":"abc',
  '{"name" "a"}',
  "{'name':'a'}",
  '{name:"a"}',
  '{,"name":"a"}',
  '{"name":"a"}\u0000',
  '{"x":1\u0000,"name":"n"}',
  '{"x":\\"a","name":"n"}',
  '\\"{"name":"n"}',
];

// mulberry32, for texts that are the same on every run.
function random(seed) {
  return function() {
    seed = (seed + 0x6D2B79F5) | 0;
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}
const rand = random(0x5eed);
const pick = (list) => list[Math.floor(rand() * list.length)];
const keys = ['"name"', '"main"', '"exports"', '"imports"', '"type"', '"private"', '"scripts"', '"x"',
  '"n\\u0061me"', '"Name"', '"name\\""'];
const scalars = ['"a"', '"./x.js"', '"module"', '"commonjs"', '"\\u00e9"', '"\\ud800"', '"\\ud83d\\ude00"', '"\\q"',
  '"a\\"b"', '""', 'true', 'false', 'null', 'tru', 'truex', 'nul', '1', '-2.5e3', '01', 'hello'];
const spaces = ['', '', '', ' ', '\n', '\t', '\r\n'];
const junk = ['{', '}', '[', ']', ':', ',', '"', '\\', 'x', ' ', '\u0000', '\u0001', '\n', '"a"', 'true', '{}', '[]', '}}'];
function value(depth) {
  const r = rand();
  if (depth > 2 || r < 0.55) return pick(scalars);
  if (r < 0.8) return object(depth + 1);
  const items = [];
  for (let n = Math.floor(rand() * 4); n > 0; n--) items.push(pick(spaces) + value(depth + 1) + pick(spaces));
  return '[' + items.join(',') + ']';
}
function object(depth) {
  const fields = [];
  for (let n = Math.floor(rand() * (depth === 0 ? 6 : 4)); n > 0; n--) {
    fields.push(pick(spaces) + pick(keys) + pick(spaces) + ':' + pick(spaces) + value(depth) + pick(spaces));
  }
  return '{' + fields.join(',') + '}';
}
function mutate(text) {
  const at = Math.floor(rand() * (text.length + 1));
  switch (Math.floor(rand() * 4)) {
    case 0: return text.slice(0, at) + pick(junk) + text.slice(at);
    case 1: return text.slice(0, at) + text.slice(at + 1);
    case 2: return text.slice(0, at);
    default: return text + pick(spaces) + pick(junk);
  }
}
const count = process.env.PACKAGE_JSON_RANDOM_CASES === undefined ? 500 : Number(process.env.PACKAGE_JSON_RANDOM_CASES);
for (let i = 0; i < count; i++) {
  let text = object(0);
  for (let m = Math.floor(rand() * 3); m > 0; m--) text = mutate(text);
  texts.push(text);
}

const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ramune-packagejson-'));
const out = [];
try {
  for (const text of texts) {
    // Node keeps each package.json it reads, by path.
    const file = path.join(dir, out.length + '.json');
    const bytes = Buffer.isBuffer(text) ? text : Buffer.from(text);
    fs.writeFileSync(file, bytes);
    let result;
    try {
      const config = readPackageJSON(file, false, undefined, undefined);
      result = [config[0], config[1], config[2], config[3], config[4], config[6]].map((v) => v === undefined ? null : v);
    } catch (e) {
      if (e.code !== 'ERR_INVALID_PACKAGE_CONFIG') throw e;
      result = 'invalid';
    }
    const utf8 = bytes.toString('utf8');
    out.push(Buffer.from(utf8).equals(bytes) ? { text: utf8, result } : { base64: bytes.toString('base64'), result });
  }
} finally {
  fs.rmSync(dir, { recursive: true, force: true });
}
process.stdout.write('[\n' + out.map((entry) => JSON.stringify(entry)).join(',\n') + '\n]\n');
