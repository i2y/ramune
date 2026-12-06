// node --expose-internals --no-warnings oracle.js <corpus dir>
// Prints, for each .js/.cjs file under the corpus directory, one JSON line
// with what Node's own merve lexer (internalBinding('cjs_lexer')) finds in it:
// exports as Node's Set has them (first occurrence order, no duplicates) and
// reexports as Node's array has them.
'use strict';
const fs = require('fs');
const path = require('path');
const { internalBinding } = require('internal/test/binding');
const { parse } = internalBinding('cjs_lexer');
const root = path.resolve(process.argv[2]);
function walk(dir, out) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true }).sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) walk(full, out);
    else if (entry.isFile() && /\.c?js$/.test(entry.name)) out.push(full);
  }
  return out;
}
const lines = [];
for (const file of walk(root, [])) {
  const source = fs.readFileSync(file, 'utf8');
  const [exports, reexports] = parse(source);
  lines.push(JSON.stringify({ file: path.relative(root, file), exports: [...exports], reexports }));
}
process.stdout.write(lines.join('\n') + '\n');
