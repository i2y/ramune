// Ramune's internalBinding('cares_wrap'): a JavaScript port of Node.js
// v26.14.0's src/cares_wrap.cc over the Go resolver of dns_node.go.
'use strict';

const {
  ArrayIsArray,
  ArrayPrototypeMap,
  FinalizationRegistry,
  ObjectDefineProperty,
  SafeMap,
  NumberParseInt,
  StringPrototypeSlice,
  Uint8Array,
} = primordials;

const ramune = internalBinding('ramune');
const natives = ramune.dns;

const DNS_ORDER_VERBATIM = 0;
const DNS_ORDER_IPV4_FIRST = 1;
const DNS_ORDER_IPV6_FIRST = 2;
const darwin = process.platform === 'darwin';
const windows = process.platform === 'win32';
const AI_ADDRCONFIG = darwin || windows ? 0x400 : 0x20;
const AI_ALL = darwin || windows ? 0x100 : 0x10;
const AI_V4MAPPED = darwin || windows ? 0x800 : 0x8;

function GetAddrInfoReqWrap() {}
function GetNameInfoReqWrap() {}
function QueryReqWrap() {}

const requests = new SafeMap();
// A query holds its channel until it completes, as a QueryWrap holds its
// ChannelWrap in cares_wrap.cc: a Resolver that nothing else references is
// not destroyed, and its queries not cancelled, while they are in flight.
const queryChannels = new SafeMap();
const channels = new SafeMap();
const channelIds = new WeakMap();
const finalizers = new FinalizationRegistry((id) => natives('destroyChannel', id));

function finishQuery(req, payload) {
  const status = payload.status;
  if (status !== 0) {
    req.oncomplete(status);
    return;
  }
  const method = req.bindingName;
  const rows = payload.records || [];
  let result;
  if (payload.reverse || method === 'getHostByAddr') {
    result = ArrayPrototypeMap(rows, (r) => r.value);
    // ares_parse_ptr_reply puts the first PTR target in h_name; Node reads
    // h_aliases, so the first target is not part of reverse's array.
    if (result.length > 0) result.shift();
  } else if (method === 'queryA' || method === 'queryAaaa') {
    result = ArrayPrototypeMap(rows, (r) => r.address);
  } else if (method === 'queryCname' || method === 'queryNs' || method === 'queryPtr') {
    result = ArrayPrototypeMap(rows, (r) => r.value);
  } else if (method === 'queryTxt') {
    result = ArrayPrototypeMap(rows, (r) => r.entries);
  } else if (method === 'querySoa') {
    result = rows[0];
    if (result) result.type = undefined;
  } else {
    result = ArrayPrototypeMap(rows, (r) => {
      const out = {};
      let type;
      for (const k in r) {
        if (k === 'dataHex') {
          const n = r[k].length / 2;
          const u8 = new Uint8Array(n);
          for (let i = 0; i < n; i++) u8[i] = NumberParseInt(StringPrototypeSlice(r[k], i * 2, i * 2 + 2), 16);
          out.data = u8.buffer;
        } else if (k === 'property') {
          type = r[k];
        } else if (k === 'value' && type !== undefined) {
          out[type] = r[k];
        } else if (k !== 'type' && !(r.property !== undefined && k === 'value')) {
          out[k] = r[k];
        }
        if (k === 'type') type = undefined;
      }
      if (r.type !== undefined) out.type = r.type;
      else if (method === 'queryNaptr') out.type = undefined;
      if (r.property !== undefined) out[r.property] = r.value;
      return out;
    });
  }
  if ((method === 'queryA' || method === 'queryAaaa') && payload.ttls) {
    req.oncomplete(0, result, payload.ttls);
  } else {
    req.oncomplete(0, result);
  }
}

natives('onComplete', function(id, payloadText) {
  const req = requests.get(id);
  if (req === undefined) return;
  requests.delete(id);
  queryChannels.delete(id);
  const payload = JSON.parse(payloadText);
  if (payload.kind === 'query') {
    finishQuery(req, payload);
  } else if (payload.kind === 'addrinfo') {
    req.oncomplete(payload.status, payload.status === 0 ? payload.addresses : null);
  } else if (payload.kind === 'nameinfo') {
    req.oncomplete(payload.status, payload.host, payload.service);
  }
});

// start starts a request. A request that fails to start, which the native
// abandons, is forgotten here too, as cares_wrap.cc deletes its wrap.
function start(req, kind, args, channel) {
  const id = natives('request');
  requests.set(id, req);
  if (channel !== undefined) queryChannels.set(id, channel);
  let err;
  try {
    err = natives(kind, id, ...args);
  } finally {
    if (err !== 0) {
      requests.delete(id);
      queryChannels.delete(id);
    }
  }
  return err;
}

function getaddrinfo(req, hostname, family, hints, order) {
  return start(req, 'getaddrinfo', [hostname, family, hints, order]);
}
function getnameinfo(req, ip, port) {
  return start(req, 'getnameinfo', [ip, port]);
}

class ChannelWrap {
  constructor(timeout, tries, maxTimeout) {
    const id = natives('newChannel', timeout, tries, maxTimeout);
    channelIds.set(this, id);
    finalizers.register(this, id, this);
  }
  cancel() { natives('cancel', channelIds.get(this)); }
  getServers() {
    const rows = JSON.parse(natives('getServers', channelIds.get(this)));
    return ArrayPrototypeMap(rows, (r) => [r[0], r[1]]);
  }
  setServers(servers) { return natives('setServers', channelIds.get(this), servers); }
  setLocalAddress(ipv4, ipv6) { natives('setLocalAddress', channelIds.get(this), ipv4, ipv6); }
}

function queryMethod(name) {
  return function(req, hostname) {
    req.bindingName = name;
    return start(req, 'query', [channelIds.get(this), name, hostname], this);
  };
}
for (const name of ['queryAny', 'queryA', 'queryAaaa', 'queryCaa', 'queryCname', 'queryMx',
                    'queryNs', 'queryTlsa', 'queryTxt', 'querySrv', 'queryPtr', 'queryNaptr',
                    'querySoa', 'getHostByAddr']) {
  ObjectDefineProperty(ChannelWrap.prototype, name, {
    __proto__: null, value: queryMethod(name), writable: true, enumerable: false, configurable: true,
  });
}

function canonicalizeIP(ip) { return natives('canonicalizeIP', ip); }
function convertIpv6StringToBuffer(ip) { return natives('convertIpv6StringToBuffer', ip); }
function strerror(code) { return natives('strerror', code); }

module.exports = {
  getaddrinfo,
  getnameinfo,
  canonicalizeIP,
  convertIpv6StringToBuffer,
  strerror,
  AI_ADDRCONFIG,
  AI_ALL,
  AI_V4MAPPED,
  DNS_ORDER_VERBATIM,
  DNS_ORDER_IPV4_FIRST,
  DNS_ORDER_IPV6_FIRST,
  GetAddrInfoReqWrap,
  GetNameInfoReqWrap,
  QueryReqWrap,
  ChannelWrap,
};
