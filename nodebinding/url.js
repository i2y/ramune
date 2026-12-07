// Node.js is licensed for use as follows:
//
// """
// Copyright Node.js contributors. All rights reserved.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to
// deal in the Software without restriction, including without limitation the
// rights to use, copy, modify, merge, publish, distribute, sublicense, and/or
// sell copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING
// FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS
// IN THE SOFTWARE.
// """
//
// Ramune's internalBinding('url'): the functions of Node.js v26.14.0's
// src/node_url.cc that lib/url.js and internal/url use. node_url.cc runs ada;
// these run the runtime's WHATWG URL parser (nodeURL, url_node.go).
'use strict';

const ramune = internalBinding('ramune');
const URL = ramune.webURL;
const nodeURL = ramune.nodeURL;

function domainToASCII(input) {
  return nodeURL('domainToASCII', input);
}

function domainToUnicode(input) {
  return nodeURL('domainToUnicode', input);
}

function canParse(input, base) {
  return base === undefined ? URL.canParse(input) : URL.canParse(input, base);
}

// Format: the href of a URL without the components url.format() leaves out.
function format(href, fragment, unicode, search, auth) {
  const formatted = nodeURL('format', href, fragment, unicode, search, auth);
  // Ramune: node_url.cc aborts the process where href is not a URL, which
  // lib/url.js does not expect; the href is returned as it is.
  return formatted === null ? href : formatted;
}

module.exports = {
  __proto__: null,
  canParse,
  domainToASCII,
  domainToUnicode,
  format,
};
