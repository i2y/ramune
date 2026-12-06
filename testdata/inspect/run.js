// Usage: <node | ramune run> run.js <absolute path of a cases file>
// Prints a JSON array with one result string per case.
const util = require('util');
const cases = require(process.argv[2]);
const out = [];
for (const c of cases) {
  let r;
  try {
    if (c.format) r = util.format(...c.format);
    else if (c.formatWithOptions) r = util.formatWithOptions(...c.formatWithOptions);
    else {
      let v, evaluated = false;
      try { v = (0, eval)('(' + (c.expr || c.types) + ')'); evaluated = true; } catch (e) { r = 'EVAL-THREW: ' + e.name; }
      if (evaluated) {
        if (c.types) r = Object.keys(util.types).sort().filter((k) => { try { return util.types[k](v) === true; } catch (e) { return false; } }).join(',');
        else if (Array.isArray(c.opts)) r = util.inspect(v, ...c.opts);
        else r = c.opts ? util.inspect(v, c.opts) : util.inspect(v);
      }
    }
  } catch (e) { r = 'THREW: ' + e.name; }
  out.push(r);
}
process.stdout.write(JSON.stringify(out));
