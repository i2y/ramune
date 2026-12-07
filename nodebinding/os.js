// Ramune's internalBinding('os'): a port of Node.js v26.14.0's
// src/node_os.cc over the libuv translations of internal/nodeos.
'use strict';

const { ObjectFreeze } = primordials;
const ramune = internalBinding('ramune');
const native = ramune.os;
const errors = require('internal/errors');
const homePermissionPrefix = '\x00ramune-permission:';

function fillContext(ctx, failure, fallbackSyscall) {
  if (!Array.isArray(failure) || failure[0] !== 'error') return false;
  const errno = failure[1];
  const entry = errors.uvErrmapGet(errno);
  ctx.errno = errno;
  ctx.code = entry === undefined ? 'UNKNOWN' : entry[0];
  ctx.message = entry === undefined ? 'unknown error' : entry[1];
  ctx.syscall = failure[2] || fallbackSyscall;
  return true;
}
function result(value, ctx, syscall) {
  if (Array.isArray(value) && value[0] === 'error') {
    fillContext(ctx, value, syscall);
    return undefined;
  }
  return value;
}
function checked0(fn, syscall) {
  return function(ctx) {
    return result(fn(), ctx, syscall);
  };
}
function getUserInfo(options, ctx) {
  const data = native('passwd');
  if (Array.isArray(data) && data[0] === 'error') {
    fillContext(ctx, data, 'uv_os_get_passwd');
    return undefined;
  }
  let username = data[2];
  let homedir = data[3];
  let shell = data[5] ? data[4] : null;
  if ((typeof options === 'object' && options !== null) || typeof options === 'function') {
    const sb = require('binding:string_bytes');
    const encoding = sb.parseEncoding(options.encoding, sb.UTF8);
    if (encoding !== sb.UTF8) {
      const encodeString = (value) => {
        if (encoding === sb.BUFFER) return require('buffer').Buffer.from(value, 'utf8');
        const bytes = require('buffer').Buffer.from(value, 'utf8');
        return sb.encode(bytes, 0, bytes.length, encoding);
      };
      username = encodeString(username);
      homedir = encodeString(homedir);
      if (shell !== null) shell = encodeString(shell);
    }
  }
  return { __proto__: null, uid: data[0], gid: data[1], username, homedir, shell };
}
function getLoadAvg(array) {
  const values = native('loadavg');
  array[0] = values[0];
  array[1] = values[1];
  array[2] = values[2];
}
function setPriority(pid, priority, ctx) {
  const value = native('setPriority', pid, priority);
  if (Array.isArray(value) && value[0] === 'error') {
    fillContext(ctx, value, 'uv_os_setpriority');
    return -1;
  }
  return 0;
}
function getPriority(pid, ctx) {
  return result(native('priority', pid), ctx, 'uv_os_getpriority');
}

module.exports = ObjectFreeze({
  __proto__: null,
  getHostname: checked0(() => native('hostname'), 'uv_os_gethostname'),
  getOSInformation: function getOSInformation() {
    const value = native('osInfo');
    return Array.isArray(value) && value[0] === 'error' ? undefined : value;
  },
  getUptime: checked0(() => native('uptime'), 'uv_uptime'),
  getTotalMem: () => native('totalmem'),
  getFreeMem: () => native('freemem'),
  getCPUs: () => native('cpus'),
  getInterfaceAddresses: checked0(() => native('interfaces'), 'uv_interface_addresses'),
  getHomeDirectory: function getHomeDirectory(ctx) {
    const value = result(native('home'), ctx, 'uv_os_homedir');
    if (typeof value === 'string' && value.indexOf(homePermissionPrefix) === 0) {
      throw new Error(value.slice(homePermissionPrefix.length));
    }
    return value;
  },
  getUserInfo,
  getLoadAvg,
  setPriority,
  getPriority,
  getAvailableParallelism: () => native('parallelism'),
  isBigEndian: native('isBigEndian'),
});
