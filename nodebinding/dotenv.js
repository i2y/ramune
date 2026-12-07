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
// Ramune's internalBinding('util').parseEnv: a port of Node.js v26.14.0's
// src/node_dotenv.cc, Dotenv::ParseContent and Dotenv::ToObject. Node
// parses the content's UTF-8 bytes; the characters it looks for are ASCII,
// so this parses the string's code units, after the conversion of lone
// surrogates to U+FFFD that Utf8Value makes. The store is a std::map, so
// the object has the variables in the order of their names' UTF-8 bytes,
// which is the order of their code points.
'use strict';

const {
  ArrayPrototypeSort,
  ObjectDefineProperty,
  ObjectKeys,
  StringPrototypeCharCodeAt,
  StringPrototypeIndexOf,
  StringPrototypeReplaceAll,
  StringPrototypeSlice,
  StringPrototypeStartsWith,
  StringPrototypeToWellFormed,
} = primordials;

// The store of the variables: an object without a prototype, so that any
// name is a property of its own.
function setVariable(store, key, value) {
  ObjectDefineProperty(store, key, {
    __proto__: null,
    value,
    writable: true,
    enumerable: true,
    configurable: true,
  });
}

// trim_spaces: s without the spaces, tabs and newlines at its ends.
function trimSpaces(s) {
  let start = 0;
  let end = s.length;
  while (start < end && isSpace(s[start])) start++;
  while (end > start && isSpace(s[end - 1])) end--;
  return StringPrototypeSlice(s, start, end);
}

function isSpace(c) {
  return c === ' ' || c === '\t' || c === '\n';
}

// The first index of '=' or '\n' in s, or -1 (find_first_of("=\n")).
function findEqualOrNewline(s) {
  for (let i = 0; i < s.length; i++) {
    if (s[i] === '=' || s[i] === '\n') return i;
  }
  return -1;
}

// Dotenv::ParseContent: the variables of input, in store.
function parseContent(input, store) {
  // Handle windows newlines "\r\n": remove "\r" and keep only "\n"
  let content = trimSpaces(StringPrototypeReplaceAll(input, '\r', ''));
  let key;
  let value;

  while (content.length !== 0) {
    // Skip empty lines and comments
    if (content[0] === '\n' || content[0] === '#') {
      const newline = StringPrototypeIndexOf(content, '\n');
      content = newline !== -1 ? StringPrototypeSlice(content, newline + 1) : '';
      continue;
    }

    // If we found nothing or found a newline before equals, the line is invalid
    const equalOrNewline = findEqualOrNewline(content);
    if (equalOrNewline === -1 || content[equalOrNewline] === '\n') {
      if (equalOrNewline !== -1) {
        content = trimSpaces(StringPrototypeSlice(content, equalOrNewline + 1));
        continue;
      }
      break;
    }

    // We found an equals sign, extract the key
    key = trimSpaces(StringPrototypeSlice(content, 0, equalOrNewline));
    content = StringPrototypeSlice(content, equalOrNewline + 1);

    // If the value is not present (e.g. KEY=) set it to an empty string
    if (content.length === 0 || content[0] === '\n') {
      setVariable(store, key, '');
      continue;
    }

    content = trimSpaces(content);

    // Skip lines with empty keys after trimming spaces.
    if (key.length === 0) continue;

    // Remove export prefix from key and ensure proper spacing.
    if (StringPrototypeStartsWith(key, 'export ')) {
      key = trimSpaces(StringPrototypeSlice(key, 7));
    }

    if (content.length === 0) {
      // In case the last line is a single key without value
      setVariable(store, key, '');
      break;
    }

    // Expand new line if \n it's inside double quotes
    if (content[0] === '"') {
      const closingQuote = StringPrototypeIndexOf(content, content[0], 1);
      if (closingQuote !== -1) {
        // Replace \n with actual newlines in double-quoted strings
        value = StringPrototypeReplaceAll(StringPrototypeSlice(content, 1, closingQuote), '\\n', '\n');
        setVariable(store, key, value);
        const newline = StringPrototypeIndexOf(content, '\n', closingQuote + 1);
        content = newline !== -1 ? StringPrototypeSlice(content, newline + 1) : '';
        continue;
      }
    }

    // Handle quoted values (single quotes, double quotes, backticks)
    if (content[0] === '\'' || content[0] === '"' || content[0] === '`') {
      const closingQuote = StringPrototypeIndexOf(content, content[0], 1);

      if (closingQuote === -1) {
        // Without a closing quote, the value is the rest of the line,
        // its quote included.
        const newline = StringPrototypeIndexOf(content, '\n');
        if (newline !== -1) {
          setVariable(store, key, StringPrototypeSlice(content, 0, newline));
          content = StringPrototypeSlice(content, newline + 1);
        } else {
          setVariable(store, key, content);
          break;
        }
      } else {
        // Found closing quote - take content between quotes
        setVariable(store, key, StringPrototypeSlice(content, 1, closingQuote));
        const newline = StringPrototypeIndexOf(content, '\n', closingQuote + 1);
        content = newline !== -1 ? StringPrototypeSlice(content, newline + 1) : '';
        continue;
      }
    } else {
      // Regular key value pair, up to a comment.
      const newline = StringPrototypeIndexOf(content, '\n');
      value = newline !== -1 ? StringPrototypeSlice(content, 0, newline) : content;
      const hash = StringPrototypeIndexOf(value, '#');
      if (hash !== -1) value = StringPrototypeSlice(value, 0, hash);
      setVariable(store, key, trimSpaces(value));
      if (newline === -1) {
        content = '';
      } else {
        content = StringPrototypeSlice(content, newline + 1);
      }
    }

    content = trimSpaces(content);
  }
}

// The order of a and b's code points, which is that of their UTF-8 bytes
// (a std::map's): code units compared with the surrogates above
// U+E000-U+FFFF.
function codePointOrder(a, b) {
  const length = a.length < b.length ? a.length : b.length;
  for (let i = 0; i < length; i++) {
    let x = StringPrototypeCharCodeAt(a, i);
    let y = StringPrototypeCharCodeAt(b, i);
    if (x === y) continue;
    if (x >= 0xd800) x += x >= 0xe000 ? -0x800 : 0x2000;
    if (y >= 0xd800) y += y >= 0xe000 ? -0x800 : 0x2000;
    return x - y;
  }
  return a.length - b.length;
}

// ParseEnv: the variables of content, an object without a prototype.
function parseEnv(content) {
  const store = { __proto__: null };
  parseContent(StringPrototypeToWellFormed(content), store);
  const keys = ArrayPrototypeSort(ObjectKeys(store), codePointOrder);
  const result = { __proto__: null };
  for (let i = 0; i < keys.length; i++) setVariable(result, keys[i], store[keys[i]]);
  return result;
}

module.exports = {
  parseEnv,
};
