// Code translated from merve 1.2.2 (https://github.com/nodejs/merve).
//
// Copyright 2026 Yagiz Nizipli
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
// FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
// IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
// CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

package cjslexer

import (
	"reflect"
	"testing"
)

// realWorldInputs are the exact decoded C++ string literals passed to
// lexer::parse_commonjs in real_world_tests.cpp. Tests with multiple parse
// calls have multiple entries.
var realWorldInputs = map[string][]string{
	"esbuild_hint_style":                        {"0 && (module.exports = {a, b, c}) && __exportStar(require('fs'));"},
	"getter_opt_outs":                           {"    Object.defineProperty(exports, 'a', {      enumerable: true,      get: function () {        return q.p;      }    });      if (false) {      Object.defineProperty(exports, 'a', {        enumerable: false,        get: function () {          return dynamic();        }      });    }    "},
	"typescript_reexports":                      {"    \"use strict\";    function __export(m) {        for (var p in m) if (!exports.hasOwnProperty(p)) exports[p] = m[p];    }    Object.defineProperty(exports, \"__esModule\", { value: true });    __export(require(\"external1\"));    tslib.__export(require(\"external2\"));    __exportStar(require(\"external3\"));    tslib1.__exportStar(require(\"external4\"));    \"use strict\";    Object.defineProperty(exports, \"__esModule\", { value: true });    var color_factory_1 = require(\"./color-factory\");    Object.defineProperty(exports, \"colorFactory\", { enumerable: true, get: function () { return color_factory_1.colorFactory; }, });  "},
	"rollup_babel_reexport_getter":              {"    Object.defineProperty(exports, 'a', {      enumerable: true,      get: function () {        return q.p;      }    });    Object.defineProperty(exports, 'b', {      enumerable: false,      get: function () {        return q.p;      }    });    Object.defineProperty(exports, \"c\", {      get: function get () {        return q['p' ];      }    });    Object.defineProperty(exports, 'd', {      get: function () {        return __ns.val;      }    });    Object.defineProperty(exports, 'e', {      get () {        return external;      }    });    Object.defineProperty(exports, \"f\", {      get: functionget () {        return q['p' ];      }    });  "},
	"rollup_babel_reexports":                    {"    \"use strict\";    exports.__esModule = true;    not.detect = require(\"ignored\");    var _external = require(\"external\");\n    // Babel <7.12.0, loose mode\n    Object.keys(_external).forEach(function (key) {      if (key === \"default\" || key === \"__esModule\") return;      exports[key] = _external[key];    });    var _external2 = require(\"external2\");\n    // Babel <7.12.0\n    Object.keys(_external2).forEach(function (key) {      if (key === \"default\" || /*comment!*/ key === \"__esModule\") return;      Object.defineProperty(exports, key, {        enumerable: true,        get: function () {          return _external2[key];        }      });    });    var _external001 = require(\"external001\");\n    // Babel >=7.12.0, loose mode\n    Object.keys(_external001).forEach(function (key) {      if (key === \"default\" || key === \"__esModule\") return;      if (key in exports && exports[key] === _external001[key]) return;      exports[key] = _external001[key];    });    var _external003 = require(\"external003\");\n    // Babel >=7.12.0, loose mode, reexports conflicts filter\n    Object.keys(_external003).forEach(function (key) {      if (key === \"default\" || key === \"__esModule\") return;      if (Object.prototype.hasOwnProperty.call(_exportNames, key)) return;      if (key in exports && exports[key] === _external003[key]) return;      exports[key] = _external003[key];    });    var _external002 = require(\"external002\");\n    // Babel >=7.12.0\n    Object.keys(_external002).forEach(function (key) {      if (key === \"default\" || key === \"__esModule\") return;      if (key in exports && exports[key] === _external002[key]) return;      Object.defineProperty(exports, key, {        enumerable: true,        get: function () {          return _external002[key];        }      });    });    var _external004 = require(\"external004\");\n    // Babel >=7.12.0, reexports conflict filter\n    Object.keys(_external004).forEach(function (key) {      if (key === \"default\" || key === \"__esModule\") return;      if (Object.prototype.hasOwnProperty.call(_exportNames, key)) return;      if (key in exports && exports[key] === _external004[key]) return;      Object.defineProperty(exports, key, {        enumerable: true,        get: function () {          return _external004[key];        }      });    });    let external3 = require('external3');    const external4 = require('external4');    Object.keys(external3).forEach(function (k) {      if (k !== 'default') Object.defineProperty(exports, k, {        enumerable: true,        get: function () {          return external3[k];        }      });    });    Object.keys(external4).forEach(function (k) {      if (k !== 'default') exports[k] = external4[k];    });    const externalǽ = require('external😃');    Object.keys(externalǽ).forEach(function (k) {      if (k !== 'default') exports[k] = externalǽ[k];    });    let external5 = require('e5');    let external6 = require('e6');    Object.keys(external5).forEach(function (k) {      if (k !== 'default' && !Object.hasOwnProperty.call(exports, k)) exports[k] = external5[k];    });    const not = require('not');    Object.keys(not).forEach(function (k) {      if (k !== 'default' && !a().hasOwnProperty(k)) exports[k] = not[k];    });    Object.keys(external6).forEach(function (k) {      if (k !== 'default' && !exports.hasOwnProperty(k)) exports[k] = external6[k];    });    const external𤭢 = require('external𤭢');    Object.keys(external𤭢).forEach(function (k) {      if (k !== 'default') exports[k] = external𤭢[k];    });    const notexternal1 = require('notexternal1');    Object.keys(notexternal1);    const notexternal2 = require('notexternal2');    Object.keys(notexternal2).each(function(){    });    const notexternal3 = require('notexternal3');    Object.keys(notexternal2).forEach(function () {    });    const notexternal4 = require('notexternal4');    Object.keys(notexternal2).forEach(function (x) {    });    const notexternal5 = require('notexternal5');    Object.keys(notexternal5).forEach(function (x) {      if (true);    });    const notexternal6 = require('notexternal6');    Object.keys(notexternal6).forEach(function (x) {      if (x);    });    const notexternal7 = require('notexternal7');    Object.keys(notexternal7).forEach(function(x){      if (x ==='default');    });    const notexternal8 = require('notexternal8');    Object.keys(notexternal8).forEach(function(x){      if (x ==='default'||y);    });    const notexternal9 = require('notexternal9');    Object.keys(notexternal9).forEach(function(x){      if (x ==='default'||x==='__esM');    });    const notexternal10 = require('notexternal10');    Object.keys(notexternal10).forEach(function(x){      if (x !=='default') return    });    const notexternal11 = require('notexternal11');    Object.keys(notexternal11).forEach(function(x){      if (x ==='default'||x==='__esModule') return    });    const notexternal12 = require('notexternal12');    Object.keys(notexternal12).forEach(function(x){      if (x ==='default'||x==='__esModule') return      export[y] = notexternal12[y];    });    const notexternal13 = require('notexternal13');    Object.keys(notexternal13).forEach(function(x){      if (x ==='default'||x==='__esModule') return      exports[y] = notexternal13[y];    });    const notexternal14 = require('notexternal14');    Object.keys(notexternal14).forEach(function(x){      if (x ==='default'||x==='__esModule') return      Object.defineProperty(exports, k, {        enumerable: false,        get: function () {          return external14[k];        }      });    });    const notexternal15 = require('notexternal15');    Object.keys(notexternal15).forEach(function(x){      if (x ==='default'||x==='__esModule') return      Object.defineProperty(exports, k, {        enumerable: false,        get: function () {          return externalnone[k];        }      });    });    const notexternal16 = require('notexternal16');    Object.keys(notexternal16).forEach(function(x){      if (x ==='default'||x==='__esModule') return      exports[x] = notexternal16[x];      extra;    });    {      const notexternal17 = require('notexternal17');      Object.keys(notexternal17).forEach(function(x){        if (x ==='default'||x==='__esModule') return        exports[x] = notexternal17[x];      });    }    var _styles = require(\"./styles\");    Object.keys(_styles).forEach(function (key) {      if (key === \"default\" || key === \"__esModule\") return;      if (Object.prototype.hasOwnProperty.call(_exportNames, key)) return;      Object.defineProperty(exports, key, {        enumerable: true,        get: function get() {          return _styles[key];        }      });    });    var _styles2 = require(\"./styles2\");    Object.keys(_styles2).forEach(function (key) {      if (key === \"default\" || key === \"__esModule\") return;      if (Object.prototype.hasOwnProperty.call(_exportNames, key)) return;      Object.defineProperty(exports, key, {        enumerable: true,        get () {          return _styles2[key];        }      });    });    var _Accordion = _interopRequireWildcard(require(\"./Accordion\"));    Object.keys(_Accordion).forEach(function (key) {      if (key === \"default\" || key === \"__esModule\") return;      if (Object.prototype.hasOwnProperty.call(_exportNames, key)) return;      Object.defineProperty(exports, key, {        enumerable: true,        get: function () {          return _Accordion[key];        }      });    });  "},
	"module_exports_reexport_spread":            {"    module.exports = {      ...a,      ...b,      ...require('dep1'),      c: d,      ...require('dep2'),      name    };  "},
	"regexp_case":                               {"      class Number {      }            /(\"|')(?<value>(\\\\(\\1)|[^\\1])*)?(\\1)/.exec(`'\\\\\"\\\\'aa'`);            const x = `\"${label.replace(/\"/g, \"\\\\\\\"\")}\"`  "},
	"regexp_division":                           {"\nconst x = num / /'/.exec(l)[0].slice(1, -1)//'\""},
	"multiline_string_escapes":                  {"const str = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAB4AAAAeCAYAAAA7MK6iAAAABmJLR0QA/wAAAAAzJ3zzAAAGTElEQV\\\r\n\t\tRIx+VXe1BU1xn/zjn7ugvL4sIuQnll5U0ELAQxig7WiQYz6NRHa6O206qdSXXSxs60dTK200zNY9q0dcRpMs1jkrRNWmaijCVoaU';\r\n"},
	"dotted_number":                             {"    const x = 5. / 10;  "},
	"division_operator_case":                    {"    function log(r){      if(g>=0){u[g++]=m;g>=n.logSz&&(g=0)}else{u.push(m);u.length>=n.logSz&&(g=0)}/^(DBG|TICK): /.test(r)||t.Ticker.tick(454,o.slice(0,200));    }        (function(n){    })();  "},
	"single_parse_cases":                        {"'asdf'", "/asdf/", "`asdf`", "/**/", "//"},
	"shebang":                                   {"#!", "#! (  {\n      exports.asdf = 'asdf';\n    "},
	"module_exports":                            {"    module.exports.asdf = 'asdf';  "},
	"non_identifiers":                           {"    module.exports = { 'ab cd': foo };    exports['not identifier'] = 'asdf';    exports['\\u{D83C}\\u{DF10}'] = 1;    exports['\\u{D83C}'] = 1;    exports['\\''] = 1;    exports['@notidentifier'] = 'asdf';    Object.defineProperty(exports, \"%notidentifier\", { value: x });    Object.defineProperty(exports, 'hm🤔', { value: x });    exports['⨉'] = 45;    exports['α'] = 54;    exports.package = 'STRICT RESERVED!';    exports.var = 'RESERVED';  "},
	"literal_exports":                           {"    module.exports = { a, b: c, d, 'e': f };  "},
	"literal_exports_unsupported":               {"    module.exports = { a = 5, b };  "},
	"literal_exports_example":                   {"\n    module.exports = {\n      // These WILL be detected as exports\n      a: a,\n      b: b,\n      \n      // This WILL be detected as an export\n      e: require('d'),\n    \n      // These WONT be detected as exports\n      // because the object parser stops on the non-identifier\n      // expression \"require('d')\"\n      f: 'f'\n    }\n  "},
	"literal_exports_complex":                   {"\n    function defineProp(name, value) {\n      delete module.exports[name];\n      module.exports[name] = value;\n      return value;\n    }\n\n    module.exports = {\n      Parser: Parser,\n      Tokenizer: require(\"./Tokenizer.js\"),\n      ElementType: require(\"domelementtype\"),\n      DomHandler: DomHandler,\n      get FeedHandler() {\n          return defineProp(\"FeedHandler\", require(\"./FeedHandler.js\"));\n      },\n      get Stream() {\n          return defineProp(\"Stream\", require(\"./Stream.js\"));\n      },\n      get WritableStream() {\n          return defineProp(\"WritableStream\", require(\"./WritableStream.js\"));\n      },\n      get ProxyHandler() {\n          return defineProp(\"ProxyHandler\", require(\"./ProxyHandler.js\"));\n      },\n      get DomUtils() {\n          return defineProp(\"DomUtils\", require(\"domutils\"));\n      },\n      get CollectingHandler() {\n          return defineProp(\n              \"CollectingHandler\",\n              require(\"./CollectingHandler.js\")\n          );\n      },\n      // For legacy support\n      DefaultHandler: DomHandler,\n      get RssHandler() {\n          return defineProp(\"RssHandler\", this.FeedHandler);\n      },\n      //helper methods\n      parseDOM: function(data, options) {\n          var handler = new DomHandler(options);\n          new Parser(handler, options).end(data);\n          return handler.dom;\n      },\n      parseFeed: function(feed, options) {\n          var handler = new module.exports.FeedHandler(options);\n          new Parser(handler, options).end(feed);\n          return handler.dom;\n      },\n      createDomStream: function(cb, options, elementCb) {\n          var handler = new DomHandler(cb, options, elementCb);\n          return new Parser(handler, options);\n      },\n      // List of all events that the parser emits\n      EVENTS: {\n          /* Format: eventname: number of arguments */\n          attribute: 2,\n          cdatastart: 0,\n          cdataend: 0,\n          text: 1,\n          processinginstruction: 2,\n          comment: 1,\n          commentend: 0,\n          closetag: 1,\n          opentag: 2,\n          opentagname: 1,\n          error: 1,\n          end: 0\n      }\n    };\n  "},
	"define_property_value":                     {"    Object.defineProperty(exports, 'namedExport', { enumerable: false, value: true });    Object.defineProperty(exports, 'namedExport', { configurable: false, value: true });    Object.defineProperty(exports, 'a', {      enumerable: false,      get () {        return p;      }    });    Object.defineProperty(exports, 'b', {      configurable: true,      get () {        return p;      }    });    Object.defineProperty(exports, 'c', {      get: () => p    });    Object.defineProperty(exports, 'd', {      enumerable: true,      get: function () {        return dynamic();      }    });    Object.defineProperty(exports, 'e', {      enumerable: true,      get () {        return 'str';      }    });    Object.defineProperty(module.exports, 'thing', { value: true });    Object.defineProperty(exports, \"other\", { enumerable: true, value: true });    Object.defineProperty(exports, \"__esModule\", { value: true });  "},
	"module_assign":                             {"    module.exports.asdf = 'asdf';    exports = 'asdf';    module.exports = require('./asdf');    if (maybe)      module.exports = require(\"./another\");  "},
	"simple_export_with_unicode_conversions":    {"export var p𓀀s,q"},
	"simple_import":                             {"    import test from \"test\";    console.log(test);  "},
	"exported_function":                         {"    export function a𓀀 () {    }    export class Q{    }  "},
	"export_destructuring":                      {"    export const { a, b } = foo;    export { ok };  "},
	"minified_import_syntax":                    {"import{TemplateResult as t}from\"lit-html\";import{a as e}from\"./chunk-4be41b30.js\";export{j as SVGTemplateResult,i as TemplateResult,g as html,h as svg}from\"./chunk-4be41b30.js\";window.JSCompiler_renameProperty='asdf';"},
	"plus_plus_division":                        {"    tick++/fetti;f=(1)+\")\";  "},
	"return_bracket_division":                   {"function variance(){return s/(a-1)}"},
	"import_meta":                               {"    export var hello = 'world';    console.log(import.meta.url);  "},
	"import_meta_edge_cases":                    {"    // Import meta\n    import.\n      meta\n    // Not import meta\n    a.\n    import.\n      meta\n"},
	"dynamic_import_method":                     {"    class A {      import() {      }    }  "},
	"comments":                                  {"/*    VERSION  */import util from 'util';//function x() {}      /**/      // '      /* / */      /*         * export { b }      \\*/export { a }      function () {        /***/      }    "},
	"bracket_matching":                          {"    instance.extend('parseExprAtom', function (nextMethod) {      return function () {        function parseExprAtom(refDestructuringErrors) {          if (this.type === tt._import) {            return parseDynamicImport.call(this);          }          return c(refDestructuringErrors);        }      }();    });  "},
	"division_regex_ambiguity":                  {"    /as)df/; x();    a / 2; '  /  '    while (true)      /test'/    x-/a'/g    try {}    finally{}/a'/g    (x);{f()}/d'export { b }/g    ;{}/e'/g;    {}/f'/g    a / 'b' / c;    /a'/ - /b'/;    +{} /g -'/g'    ('a')/h -'/g'    if //x    ('a')/i'/g;    /asdf/ / /as'df/; // '    p = `${/test/ + 5}`;    /regex/ / x;    function m() {      return /*asdf8*// 5/;    }  "},
	"template_string_expression_ambiguity":      {"    `$`    import('a');    ``    exports.a = 'a';    `a$b`    exports['b'] = 'b';    `{$}`    exports['b'].b;  "},
	"export_star_failure":                       {"__exportStar((0));"},
	"esm_syntax_error_import":                   {"\n        import 'x';\n      "},
	"esm_syntax_error_export":                   {"\n        export { x };\n      "},
	"esm_syntax_error_export_function":          {"\n        syntax?error;\n\n        export function x () {\n\n        }\n      "},
	"esm_syntax_error_import_meta":              {"\n        import.meta.url\n      "},
	"eof_unterminated_brace_error":              {"(function test() {"},
	"eof_unterminated_paren_error":              {"(a + b"},
	"error_location_state_resets_after_success": {"\n  import 'x';", "exports.ok = 1;"},
	"error_location_crlf_line_counting":         {"\r\n  import 'x';"},
	"error_location_import_meta_and_eof":        {"\n  import.meta.url", "(a + b"},
	"unicode_escape_sequences":                  {"    exports['\\u58b8'] = 1;    exports['\\n'] = 1;    exports['\\xFF'] = 1;    exports['\\011'] = 1;    exports['\\3z'] = 1;  "},
	"empty_source":                              {""},
	"whitespace_only":                           {"   \n\t\r\n   "},
	"nested_require":                            {"    const a = require('a');    const b = require('b').default;    const { c } = require('c');  "},
	"conditional_exports":                       {"    if (condition) {      exports.a = 1;    } else {      exports.b = 2;    }  "},
	"exports_in_function":                       {"    function setup() {      exports.internal = 1;    }    exports.external = 2;  "},
	"multiple_module_exports_assign":            {"    module.exports = { a: 1 };    module.exports = { b: 2 };  "},
	"string_with_keywords":                      {"    const str1 = 'import x from y';    const str2 = \"export default foo\";    const str3 = `import.meta.url`;    exports.a = 1;  "},
	"comment_with_keywords":                     {"    // import x from y\n    /* export default foo */    exports.a = 1;  "},
	"complex_object_literal":                    {"    module.exports = {      foo: 'bar',      baz: function() {},      qux: () => {},      nested: { a: 1 }    };  "},
	"prototype_exports":                         {"    function MyClass() {}    MyClass.prototype.method = function() {};    module.exports = MyClass;  "},
	"exports_shorthand_syntax":                  {"    const a = 1, b = 2, c = 3;    module.exports = { a, b, c };  "},
	"exports_shorthand_syntax_get":              {"    const get = 1, set = 2;    module.exports = { get, set };  "},
	"line_numbers_lf":                           {"// line 1\nexports.a = 1;\n\nexports.b = 2;\n"},
	"line_numbers_crlf":                         {"// line 1\r\nexports.x = 1;\r\n\r\nexports.y = 2;\r\n"},
	"line_numbers_lfcr":                         {"// line 1\n\rexports.z = 1;\n"},
	"line_numbers_cr":                           {"// line 1\rexports.w = 1;\n"},
	"line_numbers_reexports":                    {"// line 1\nmodule.exports = require('dep1');\n"},
	"require_at_start_of_input":                 {"require('./foo')", "require('./sourcemap-register.js');(()=>{var __webpack_modules__={0:(module,exports,__webpack_require__)=>{\"use strict\";var _a=__webpack_require__(1);exports.default=_a;}};var __webpack_module_cache__={};function __webpack_require__(id){var c=__webpack_module_cache__[id];if(c!==undefined)return c.exports;var m=__webpack_module_cache__[id]={exports:{}};__webpack_modules__[id](m,m.exports,__webpack_require__);return m.exports;}var __webpack_exports__=__webpack_require__(0);module.exports=__webpack_exports__;})();"},
	"line_numbers_after_block_comment":          {"/*\n * multi-line\n * comment\n */\nexports.after_comment = 1;\n"},
}

// cAPIInputs are the exact decoded C++ string literals passed to
// merve_parse_commonjs in c_api_tests.cpp.
var cAPIInputs = map[string][]string{
	"basic_exports":          {"exports.foo = 1; exports.bar = 2;"},
	"module_exports_dot":     {"module.exports.asdf = 'asdf';"},
	"module_exports_literal": {"module.exports = { a, b, c };"},
	"reexport":               {"module.exports = require('./dep');"},
	"multiple_reexports":     {"__exportStar(require('a')); __exportStar(require('b'));"},
	"esbuild_hint_style":     {"0 && (module.exports = {a, b, c}) && __exportStar(require('fs'));"},
	"esm_import_error":       {"import 'x';"},
	"parse_commonjs_success_clears_error_location":   {"exports.foo = 1;"},
	"parse_commonjs_error_location":                  {"\n  import 'x';"},
	"parse_commonjs_error_location_crlf":             {"\r\n  import 'x';"},
	"parse_commonjs_export_error_location":           {"\n  export { x };"},
	"parse_commonjs_import_meta_error_location":      {"\n  import.meta.url"},
	"parse_commonjs_eof_unterminated_paren_location": {"(a + b"},
	"parse_commonjs_accepts_null_out_err":            {"import 'x';"},
	"esm_export_error":                               {"export { x };"},
	"import_meta_error":                              {"import.meta.url"},
	"no_error_after_success":                         {"exports.x = 1;"},
	"empty_input":                                    {""},
	"out_of_bounds_access":                           {"exports.x = 1;"},
	"invalid_result_accessors":                       {"import 'x';"},
	"line_numbers":                                   {"// line 1\nexports.a = 1;\n\nexports.b = 2;\n"},
	"reexport_line_numbers":                          {"// line 1\nmodule.exports = require('dep1');\n"},
	"bracket_notation_exports":                       {"exports['not identifier'] = 1;"},
	"define_property_exports":                        {"Object.defineProperty(module.exports, 'thing', { value: true });\nObject.defineProperty(exports, 'other', { enumerable: true, value: true });"},
	"whitespace_only":                                {"   \n\t\r\n   "},
	"typescript_reexports":                           {"\"use strict\";\n__export(require(\"external1\"));\n__exportStar(require(\"external2\"));\n"},
	"shebang":                                        {"#! (  {\n      exports.asdf = 'asdf';\n    "},
	"conditional_exports":                            {"if (condition) {\n  exports.a = 1;\n} else {\n  exports.b = 2;\n}\n"},
	"multiple_independent_parses":                    {"exports.x = 1;", "exports.y = 1; exports.z = 2;"},
	"non_identifiers":                                {"module.exports = { 'ab cd': foo };\nexports['@notidentifier'] = 'asdf';\n"},
	"spread_reexports":                               {"module.exports = {\n  ...require('dep1'),\n  name,\n  ...require('dep2'),\n};\n"},
}

func assertParse(t *testing.T, input string, wantOK bool, wantExports, wantReexports []string) {
	t.Helper()
	gotExports, gotReexports, gotOK := Parse(input)
	if gotOK != wantOK {
		t.Fatalf("Parse ok = %v, want %v", gotOK, wantOK)
	}
	if !reflect.DeepEqual(gotExports, wantExports) {
		t.Fatalf("exports = %#v, want %#v", gotExports, wantExports)
	}
	if !reflect.DeepEqual(gotReexports, wantReexports) {
		t.Fatalf("reexports = %#v, want %#v", gotReexports, wantReexports)
	}
}

func assertParseOK(t *testing.T, input string, wantOK bool) {
	t.Helper()
	_, _, gotOK := Parse(input)
	if gotOK != wantOK {
		t.Fatalf("Parse ok = %v, want %v", gotOK, wantOK)
	}
}
func TestRealWorld_esbuild_hint_style(t *testing.T) {
	assertParse(t, realWorldInputs["esbuild_hint_style"][0], true, []string{"a", "b", "c"}, []string{"fs"})
}

func TestRealWorld_getter_opt_outs(t *testing.T) {
	assertParse(t, realWorldInputs["getter_opt_outs"][0], true, []string{"a"}, nil)
}

func TestRealWorld_typescript_reexports(t *testing.T) {
	assertParse(t, realWorldInputs["typescript_reexports"][0], true,
		[]string{"__esModule", "colorFactory"},
		[]string{"external1", "external2", "external3", "external4"})
}

func TestRealWorld_rollup_babel_reexport_getter(t *testing.T) {
	assertParse(t, realWorldInputs["rollup_babel_reexport_getter"][0], true,
		[]string{"a", "c", "d", "e"}, nil)
}

func TestRealWorld_rollup_babel_reexports(t *testing.T) {
	assertParse(t, realWorldInputs["rollup_babel_reexports"][0], true,
		[]string{"__esModule"},
		[]string{"external", "external2", "external001", "external003", "external002", "external004", "external3", "external4", "external😃", "e5", "e6", "external𤭢", "./styles", "./styles2", "./Accordion"})
}

func TestRealWorld_module_exports_reexport_spread(t *testing.T) {
	assertParse(t, realWorldInputs["module_exports_reexport_spread"][0], true,
		[]string{"c", "name"}, []string{"dep1", "dep2"})
}

func TestRealWorld_regexp_case(t *testing.T) {
	assertParseOK(t, realWorldInputs["regexp_case"][0], true)
}

func TestRealWorld_regexp_division(t *testing.T) {
	assertParseOK(t, realWorldInputs["regexp_division"][0], true)
}

func TestRealWorld_multiline_string_escapes(t *testing.T) {
	assertParseOK(t, realWorldInputs["multiline_string_escapes"][0], true)
}

func TestRealWorld_dotted_number(t *testing.T) {
	assertParseOK(t, realWorldInputs["dotted_number"][0], true)
}

func TestRealWorld_division_operator_case(t *testing.T) {
	assertParseOK(t, realWorldInputs["division_operator_case"][0], true)
}

func TestRealWorld_single_parse_cases(t *testing.T) {
	for _, input := range realWorldInputs["single_parse_cases"] {
		assertParseOK(t, input, true)
	}
}

func TestRealWorld_shebang(t *testing.T) {
	assertParse(t, realWorldInputs["shebang"][0], true, nil, nil)
	assertParse(t, realWorldInputs["shebang"][1], true, []string{"asdf"}, nil)
}

func TestRealWorld_module_exports(t *testing.T) {
	assertParse(t, realWorldInputs["module_exports"][0], true, []string{"asdf"}, nil)
}

func TestRealWorld_non_identifiers(t *testing.T) {
	assertParse(t, realWorldInputs["non_identifiers"][0], true,
		[]string{"ab cd", "not identifier", "🌐", "'", "@notidentifier", "%notidentifier", "hm🤔", "⨉", "α", "package", "var"}, nil)
}

func TestRealWorld_literal_exports(t *testing.T) {
	assertParse(t, realWorldInputs["literal_exports"][0], true, []string{"a", "b", "d", "e"}, nil)
}

func TestRealWorld_literal_exports_unsupported(t *testing.T) {
	assertParse(t, realWorldInputs["literal_exports_unsupported"][0], true, []string{"a"}, nil)
}

func TestRealWorld_literal_exports_example(t *testing.T) {
	assertParse(t, realWorldInputs["literal_exports_example"][0], true, []string{"a", "b", "e"}, []string{"d"})
}

func TestRealWorld_literal_exports_complex(t *testing.T) {
	assertParse(t, realWorldInputs["literal_exports_complex"][0], true, []string{"Parser", "Tokenizer"}, []string{"./Tokenizer.js"})
}

func TestRealWorld_define_property_value(t *testing.T) {
	assertParse(t, realWorldInputs["define_property_value"][0], true,
		[]string{"thing", "other", "__esModule"}, nil)
}

func TestRealWorld_module_assign(t *testing.T) {
	assertParse(t, realWorldInputs["module_assign"][0], true, []string{"asdf"}, []string{"./another"})
}

func TestRealWorld_simple_export_with_unicode_conversions(t *testing.T) {
	assertParseOK(t, realWorldInputs["simple_export_with_unicode_conversions"][0], false)
}

func TestRealWorld_simple_import(t *testing.T) {
	assertParseOK(t, realWorldInputs["simple_import"][0], false)
}

func TestRealWorld_exported_function(t *testing.T) {
	assertParseOK(t, realWorldInputs["exported_function"][0], false)
}

func TestRealWorld_export_destructuring(t *testing.T) {
	assertParseOK(t, realWorldInputs["export_destructuring"][0], false)
}

func TestRealWorld_minified_import_syntax(t *testing.T) {
	assertParseOK(t, realWorldInputs["minified_import_syntax"][0], false)
}

func TestRealWorld_plus_plus_division(t *testing.T) {
	assertParseOK(t, realWorldInputs["plus_plus_division"][0], true)
}

func TestRealWorld_return_bracket_division(t *testing.T) {
	assertParseOK(t, realWorldInputs["return_bracket_division"][0], true)
}

func TestRealWorld_import_meta(t *testing.T) {
	assertParseOK(t, realWorldInputs["import_meta"][0], false)
}

func TestRealWorld_import_meta_edge_cases(t *testing.T) {
	assertParseOK(t, realWorldInputs["import_meta_edge_cases"][0], false)
}

func TestRealWorld_dynamic_import_method(t *testing.T) {
	assertParseOK(t, realWorldInputs["dynamic_import_method"][0], true)
}

func TestRealWorld_comments(t *testing.T) {
	assertParseOK(t, realWorldInputs["comments"][0], false)
}

func TestRealWorld_bracket_matching(t *testing.T) {
	assertParseOK(t, realWorldInputs["bracket_matching"][0], true)
}

func TestRealWorld_division_regex_ambiguity(t *testing.T) {
	assertParseOK(t, realWorldInputs["division_regex_ambiguity"][0], true)
}

func TestRealWorld_template_string_expression_ambiguity(t *testing.T) {
	assertParse(t, realWorldInputs["template_string_expression_ambiguity"][0], true, []string{"a", "b"}, nil)
}

func TestRealWorld_export_star_failure(t *testing.T) {
	assertParseOK(t, realWorldInputs["export_star_failure"][0], true)
}

func TestRealWorld_esm_syntax_error_import(t *testing.T) {
	assertParseOK(t, realWorldInputs["esm_syntax_error_import"][0], false)
}

func TestRealWorld_esm_syntax_error_export(t *testing.T) {
	assertParseOK(t, realWorldInputs["esm_syntax_error_export"][0], false)
}

func TestRealWorld_esm_syntax_error_export_function(t *testing.T) {
	assertParseOK(t, realWorldInputs["esm_syntax_error_export_function"][0], false)
}

func TestRealWorld_esm_syntax_error_import_meta(t *testing.T) {
	assertParseOK(t, realWorldInputs["esm_syntax_error_import_meta"][0], false)
}

func TestRealWorld_eof_unterminated_brace_error(t *testing.T) {
	assertParseOK(t, realWorldInputs["eof_unterminated_brace_error"][0], false)
}

func TestRealWorld_eof_unterminated_paren_error(t *testing.T) {
	assertParseOK(t, realWorldInputs["eof_unterminated_paren_error"][0], false)
}

func TestRealWorld_error_location_state_resets_after_success(t *testing.T) {
	inputs := realWorldInputs["error_location_state_resets_after_success"]
	assertParseOK(t, inputs[0], false)
	assertParse(t, inputs[1], true, []string{"ok"}, nil)
}

func TestRealWorld_error_location_crlf_line_counting(t *testing.T) {
	assertParseOK(t, realWorldInputs["error_location_crlf_line_counting"][0], false)
}

func TestRealWorld_error_location_import_meta_and_eof(t *testing.T) {
	inputs := realWorldInputs["error_location_import_meta_and_eof"]
	assertParseOK(t, inputs[0], false)
	assertParseOK(t, inputs[1], false)
}

func TestRealWorld_unicode_escape_sequences(t *testing.T) {
	exports, reexports, ok := Parse(realWorldInputs["unicode_escape_sequences"][0])
	if !ok {
		t.Fatal("Parse failed")
	}
	if len(exports) != 5 {
		t.Fatalf("len(exports) = %d, want 5 (%#v)", len(exports), exports)
	}
	if len(reexports) != 0 {
		t.Fatalf("len(reexports) = %d, want 0 (%#v)", len(reexports), reexports)
	}
}

func TestRealWorld_empty_source(t *testing.T) {
	assertParse(t, realWorldInputs["empty_source"][0], true, nil, nil)
}

func TestRealWorld_whitespace_only(t *testing.T) {
	assertParse(t, realWorldInputs["whitespace_only"][0], true, nil, nil)
}

func TestRealWorld_nested_require(t *testing.T) {
	assertParse(t, realWorldInputs["nested_require"][0], true, nil, nil)
}

func TestRealWorld_conditional_exports(t *testing.T) {
	assertParse(t, realWorldInputs["conditional_exports"][0], true, []string{"a", "b"}, nil)
}

func TestRealWorld_exports_in_function(t *testing.T) {
	assertParse(t, realWorldInputs["exports_in_function"][0], true, []string{"internal", "external"}, nil)
}

func TestRealWorld_multiple_module_exports_assign(t *testing.T) {
	assertParse(t, realWorldInputs["multiple_module_exports_assign"][0], true, nil, nil)
}

func TestRealWorld_string_with_keywords(t *testing.T) {
	assertParse(t, realWorldInputs["string_with_keywords"][0], true, []string{"a"}, nil)
}

func TestRealWorld_comment_with_keywords(t *testing.T) {
	assertParse(t, realWorldInputs["comment_with_keywords"][0], true, []string{"a"}, nil)
}

func TestRealWorld_complex_object_literal(t *testing.T) {
	assertParse(t, realWorldInputs["complex_object_literal"][0], true, nil, nil)
}

func TestRealWorld_prototype_exports(t *testing.T) {
	assertParseOK(t, realWorldInputs["prototype_exports"][0], true)
}

func TestRealWorld_exports_shorthand_syntax(t *testing.T) {
	assertParse(t, realWorldInputs["exports_shorthand_syntax"][0], true, []string{"a", "b", "c"}, nil)
}

func TestRealWorld_exports_shorthand_syntax_get(t *testing.T) {
	assertParse(t, realWorldInputs["exports_shorthand_syntax_get"][0], true, []string{"get", "set"}, nil)
}

func TestRealWorld_line_numbers_lf(t *testing.T) {
	assertParse(t, realWorldInputs["line_numbers_lf"][0], true, []string{"a", "b"}, nil)
}

func TestRealWorld_line_numbers_crlf(t *testing.T) {
	assertParse(t, realWorldInputs["line_numbers_crlf"][0], true, []string{"x", "y"}, nil)
}

func TestRealWorld_line_numbers_lfcr(t *testing.T) {
	assertParse(t, realWorldInputs["line_numbers_lfcr"][0], true, []string{"z"}, nil)
}

func TestRealWorld_line_numbers_cr(t *testing.T) {
	assertParse(t, realWorldInputs["line_numbers_cr"][0], true, []string{"w"}, nil)
}

func TestRealWorld_line_numbers_reexports(t *testing.T) {
	assertParse(t, realWorldInputs["line_numbers_reexports"][0], true, nil, []string{"dep1"})
}

func TestRealWorld_require_at_start_of_input(t *testing.T) {
	for _, input := range realWorldInputs["require_at_start_of_input"] {
		assertParseOK(t, input, true)
	}
}

func TestRealWorld_line_numbers_after_block_comment(t *testing.T) {
	assertParse(t, realWorldInputs["line_numbers_after_block_comment"][0], true, []string{"after_comment"}, nil)
}

func TestCAPI_basic_exports(t *testing.T) {
	assertParse(t, cAPIInputs["basic_exports"][0], true, []string{"foo", "bar"}, nil)
}

func TestCAPI_module_exports_dot(t *testing.T) {
	assertParse(t, cAPIInputs["module_exports_dot"][0], true, []string{"asdf"}, nil)
}

func TestCAPI_module_exports_literal(t *testing.T) {
	assertParse(t, cAPIInputs["module_exports_literal"][0], true, []string{"a", "b", "c"}, nil)
}

func TestCAPI_reexport(t *testing.T) {
	assertParse(t, cAPIInputs["reexport"][0], true, nil, []string{"./dep"})
}

func TestCAPI_multiple_reexports(t *testing.T) {
	assertParse(t, cAPIInputs["multiple_reexports"][0], true, nil, []string{"a", "b"})
}

func TestCAPI_esbuild_hint_style(t *testing.T) {
	assertParse(t, cAPIInputs["esbuild_hint_style"][0], true, []string{"a", "b", "c"}, []string{"fs"})
}

func TestCAPI_esm_import_error(t *testing.T) {
	assertParseOK(t, cAPIInputs["esm_import_error"][0], false)
}

func TestCAPI_parse_commonjs_success_clears_error_location(t *testing.T) {
	assertParse(t, cAPIInputs["parse_commonjs_success_clears_error_location"][0], true, []string{"foo"}, nil)
}

func TestCAPI_parse_commonjs_error_location(t *testing.T) {
	assertParseOK(t, cAPIInputs["parse_commonjs_error_location"][0], false)
}

func TestCAPI_parse_commonjs_error_location_crlf(t *testing.T) {
	assertParseOK(t, cAPIInputs["parse_commonjs_error_location_crlf"][0], false)
}

func TestCAPI_parse_commonjs_export_error_location(t *testing.T) {
	assertParseOK(t, cAPIInputs["parse_commonjs_export_error_location"][0], false)
}

func TestCAPI_parse_commonjs_import_meta_error_location(t *testing.T) {
	assertParseOK(t, cAPIInputs["parse_commonjs_import_meta_error_location"][0], false)
}

func TestCAPI_parse_commonjs_eof_unterminated_paren_location(t *testing.T) {
	assertParseOK(t, cAPIInputs["parse_commonjs_eof_unterminated_paren_location"][0], false)
}

func TestCAPI_parse_commonjs_accepts_null_out_err(t *testing.T) {
	assertParseOK(t, cAPIInputs["parse_commonjs_accepts_null_out_err"][0], false)
}

func TestCAPI_esm_export_error(t *testing.T) {
	assertParseOK(t, cAPIInputs["esm_export_error"][0], false)
}

func TestCAPI_import_meta_error(t *testing.T) {
	assertParseOK(t, cAPIInputs["import_meta_error"][0], false)
}

func TestCAPI_no_error_after_success(t *testing.T) {
	assertParse(t, cAPIInputs["no_error_after_success"][0], true, []string{"x"}, nil)
}

func TestCAPI_empty_input(t *testing.T) {
	assertParse(t, cAPIInputs["empty_input"][0], true, nil, nil)
}

func TestCAPI_invalid_result_accessors(t *testing.T) {
	assertParseOK(t, cAPIInputs["invalid_result_accessors"][0], false)
}

func TestCAPI_line_numbers(t *testing.T) {
	assertParse(t, cAPIInputs["line_numbers"][0], true, []string{"a", "b"}, nil)
}

func TestCAPI_reexport_line_numbers(t *testing.T) {
	assertParse(t, cAPIInputs["reexport_line_numbers"][0], true, nil, []string{"dep1"})
}

func TestCAPI_bracket_notation_exports(t *testing.T) {
	assertParse(t, cAPIInputs["bracket_notation_exports"][0], true, []string{"not identifier"}, nil)
}

func TestCAPI_define_property_exports(t *testing.T) {
	assertParse(t, cAPIInputs["define_property_exports"][0], true, []string{"thing", "other"}, nil)
}

func TestCAPI_whitespace_only(t *testing.T) {
	assertParse(t, cAPIInputs["whitespace_only"][0], true, nil, nil)
}

func TestCAPI_typescript_reexports(t *testing.T) {
	assertParse(t, cAPIInputs["typescript_reexports"][0], true, nil, []string{"external1", "external2"})
}

func TestCAPI_shebang(t *testing.T) {
	assertParse(t, cAPIInputs["shebang"][0], true, []string{"asdf"}, nil)
}

func TestCAPI_conditional_exports(t *testing.T) {
	assertParse(t, cAPIInputs["conditional_exports"][0], true, []string{"a", "b"}, nil)
}

func TestCAPI_multiple_independent_parses(t *testing.T) {
	inputs := cAPIInputs["multiple_independent_parses"]
	assertParse(t, inputs[0], true, []string{"x"}, nil)
	assertParse(t, inputs[1], true, []string{"y", "z"}, nil)
}

func TestCAPI_non_identifiers(t *testing.T) {
	assertParse(t, cAPIInputs["non_identifiers"][0], true, []string{"ab cd", "@notidentifier"}, nil)
}

func TestCAPI_spread_reexports(t *testing.T) {
	assertParse(t, cAPIInputs["spread_reexports"][0], true, []string{"name"}, []string{"dep1", "dep2"})
}
