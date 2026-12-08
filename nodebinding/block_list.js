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
// Ramune's internalBinding('block_list'): a JavaScript implementation of
// node_sockaddr.cc's SocketAddress and SocketAddressBlockList. The handle
// objects are internal to the binding, as the C++ ones are.
'use strict';

const {
  ArrayPrototypePush,
  MathFloor,
  NumberParseInt,
  SafeMap,
  StringPrototypeSplit,
} = primordials;

const AF_INET = 2;
const AF_INET6 = 10;

function parseIPv4(address) {
  const parts = StringPrototypeSplit(address, '.');
  if (parts.length !== 4) return undefined;
  let out = 0n;
  for (let i = 0; i < 4; i++) {
    if (!/^(0|[1-9][0-9]{0,2})$/.test(parts[i])) return undefined;
    const n = NumberParseInt(parts[i], 10);
    if (n > 255) return undefined;
    out = (out << 8n) | BigInt(n);
  }
  return out;
}

function parseIPv6(address) {
  if (typeof address !== 'string' || address.length === 0 || address.length > 45) return undefined;
  const zone = address.indexOf('%');
  if (zone !== -1) address = address.slice(0, zone);
  const lower = address.toLowerCase();
  const sides = lower.split('::');
  if (sides.length > 2) return undefined;
  function piece(part) {
    if (/^[0-9a-f]{1,4}$/.test(part)) return NumberParseInt(part, 16);
    return -1;
  }
  function parseSide(text) {
    if (text === '') return [];
    const parts = text.split(':');
    const out = [];
    for (let i = 0; i < parts.length; i++) {
      if (parts[i].indexOf('.') !== -1) {
        if (i !== parts.length - 1) return undefined;
        const v4 = parseIPv4(parts[i]);
        if (v4 === undefined) return undefined;
        ArrayPrototypePush(out, Number((v4 >> 16n) & 0xffffn), Number(v4 & 0xffffn));
      } else {
        const n = piece(parts[i]);
        if (n < 0) return undefined;
        ArrayPrototypePush(out, n);
      }
    }
    return out;
  }
  const left = parseSide(sides[0]);
  const right = sides.length === 2 ? parseSide(sides[1]) : [];
  if (left === undefined || right === undefined) return undefined;
  if (sides.length === 1) {
    if (left.length !== 8) return undefined;
  } else if (left.length + right.length > 8) {
    return undefined;
  }
  const words = left.slice();
  while (words.length < 8 - right.length) ArrayPrototypePush(words, 0);
  for (let i = 0; i < right.length; i++) ArrayPrototypePush(words, right[i]);
  let out = 0n;
  for (let i = 0; i < 8; i++) out = (out << 16n) | BigInt(words[i]);
  return out;
}

function parseAddress(address, family) {
  if (family === AF_INET) {
    const value = parseIPv4(address);
    return value === undefined ? undefined : { __proto__: null, family, value, bits: 32 };
  }
  const value = parseIPv6(address);
  return value === undefined ? undefined : { __proto__: null, family, value, bits: 128 };
}

function canonicalIPv6(value) {
  const parts = [];
  for (let i = 0; i < 8; i++) parts.push(((value >> BigInt((7 - i) * 16)) & 0xffffn).toString(16));
  // RFC 5952's longest run of zero words, breaking ties at the first.
  let bestStart = -1, bestLen = 0;
  for (let i = 0; i < 8;) {
    if (parts[i] !== '0') { i++; continue; }
    let j = i;
    while (j < 8 && parts[j] === '0') j++;
    if (j - i > bestLen && j - i > 1) { bestStart = i; bestLen = j - i; }
    i = j;
  }
  if (bestStart === -1) return parts.join(':');
  const left = parts.slice(0, bestStart).join(':');
  const right = parts.slice(bestStart + bestLen).join(':');
  return left + '::' + right;
}

function formatAddress(parsed) {
  if (parsed.family === AF_INET) {
    let v = parsed.value;
    const parts = [];
    for (let i = 0; i < 4; i++) {
      parts.unshift((v & 0xffn).toString(10));
      v >>= 8n;
    }
    return parts.join('.');
  }
  return canonicalIPv6(parsed.value);
}

class SocketAddress {
  constructor(address, port, family, flowlabel) {
    const parsed = parseAddress(address, family);
    if (parsed === undefined) throw new Error('Invalid IP address');
    this._address = formatAddress(parsed);
    this._value = parsed.value;
    this._port = port | 0;
    this._family = family | 0;
    this._flowlabel = flowlabel | 0;
  }
  detail(out) {
    out.address = this._address;
    out.port = this._port;
    out.family = this._family;
    out.flowlabel = this._flowlabel;
    return out;
  }
  flowlabel() { return this._flowlabel; }
}

function keyOfAddress(address) {
  return `${address._family}:${address._value}`;
}

class BlockList {
  constructor() {
    this._addresses = new SafeMap();
    this._ranges = [];
    this._subnets = [];
    this._size = 0;
  }
  addAddress(address) {
    const key = keyOfAddress(address);
    if (!this._addresses.has(key)) {
      this._addresses.set(key, address);
      this._size++;
    }
  }
  addAddresses(addresses) {
    for (let i = 0; i < addresses.length; i++) this.addAddress(addresses[i]);
  }
  removeAddress(address) {
    if (this._addresses.delete(keyOfAddress(address))) this._size--;
  }
  addRange(start, end) {
    if (start._family !== end._family || start._value > end._value) return false;
    ArrayPrototypePush(this._ranges, { __proto__: null, start: start._value, end: end._value, family: start._family, key: keyOfAddress(start) + ':' + keyOfAddress(end) });
    this._size++;
    return true;
  }
  removeRange(start, end) {
    const key = keyOfAddress(start) + ':' + keyOfAddress(end);
    for (let i = 0; i < this._ranges.length; i++) {
      if (this._ranges[i].key === key) {
        this._ranges.splice(i, 1);
        this._size--;
        return;
      }
    }
  }
  addSubnet(network, prefix) {
    ArrayPrototypePush(this._subnets, { __proto__: null, network: network._value, prefix: prefix | 0, family: network._family, key: keyOfAddress(network) + ':' + (prefix | 0) });
    this._size++;
  }
  removeSubnet(network, prefix) {
    const key = keyOfAddress(network) + ':' + (prefix | 0);
    for (let i = 0; i < this._subnets.length; i++) {
      if (this._subnets[i].key === key) {
        this._subnets.splice(i, 1);
        this._size--;
        return;
      }
    }
  }
  clear() {
    this._addresses.clear();
    this._ranges = [];
    this._subnets = [];
    this._size = 0;
  }
  _checkParsed(family, value) {
    if (this._addresses.has(`${family}:${value}`)) return true;
    for (let i = 0; i < this._ranges.length; i++) {
      const r = this._ranges[i];
      if (r.family === family && value >= r.start && value <= r.end) return true;
    }
    const bits = family === AF_INET ? 32n : 128n;
    for (let i = 0; i < this._subnets.length; i++) {
      const s = this._subnets[i];
      if (s.family !== family) continue;
      const prefix = BigInt(s.prefix);
      const shift = bits - prefix;
      if ((value >> shift) === (s.network >> shift)) return true;
    }
    return false;
  }
  check(address) {
    return this._checkParsed(address._family, address._value);
  }
  checkString(address, family) {
    const parsed = parseAddress(address, family);
    return parsed !== undefined && this._checkParsed(family, parsed.value);
  }
  getRules() {
    const out = [];
    for (const address of this._addresses.values()) {
      ArrayPrototypePush(out, `Address: ${address._family === AF_INET ? 'IPv4' : 'IPv6'} ${address._address}`);
    }
    // node_sockaddr.cc serializes exact addresses, then subnets, then ranges.
    for (let i = 0; i < this._subnets.length; i++) {
      const r = this._subnets[i];
      const family = r.family === AF_INET ? 'IPv4' : 'IPv6';
      const network = formatAddress({ __proto__: null, family: r.family, value: r.network });
      ArrayPrototypePush(out, `Subnet: ${family} ${network}/${r.prefix}`);
    }
    for (let i = 0; i < this._ranges.length; i++) {
      const r = this._ranges[i];
      const family = r.family === AF_INET ? 'IPv4' : 'IPv6';
      const start = formatAddress({ __proto__: null, family: r.family, value: r.start });
      const end = formatAddress({ __proto__: null, family: r.family, value: r.end });
      ArrayPrototypePush(out, `Range: ${family} ${start}-${end}`);
    }
    return out;
  }
  getSize() { return this._size; }
}

module.exports = {
  __proto__: null,
  BlockList,
  SocketAddress,
  AF_INET,
  AF_INET6,
};
