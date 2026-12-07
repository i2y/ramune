// Ramune's internalBinding('credentials'): the parts of Node.js v26.14.0's
// src/node_credentials.cc the process object and os.tmpdir use.
'use strict';

const ramune = internalBinding('ramune');
const native = ramune.processMethods;
const errors = require('internal/errors');
const isWindows = process.platform === 'win32';

function safeGetenv(name) {
  const value = native('env', `${name}`);
  return value === null || value === undefined ? undefined : value;
}
function getTempDir() {
  for (const name of ['TMPDIR', 'TMP', 'TEMP']) {
    const value = safeGetenv(name);
    if (value !== undefined && value !== '') {
      return value.length > 1 && value.endsWith('/') ? value.slice(0, -1) : value;
    }
  }
  return undefined;
}
function throwPosix(value) {
  if (!Array.isArray(value) || value[0] !== 'posixerror') return;
  const errno = value[1];
  const entry = errors.uvErrmapGet(-errno);
  const code = entry === undefined ? `Unknown system error ${errno}` : entry[0];
  let message = `${code}, ${value[2]}`;
  if (value[4] !== '') message += ` '${value[4]}'`;
  const error = new Error(message);
  error.errno = errno;
  error.code = code;
  error.syscall = value[3];
  if (value[4] !== '') error.path = value[4];
  throw error;
}
function credentialIndex() {
  const values = native('credentials');
  return { uid: values[0], euid: values[1], gid: values[2], egid: values[3], groups: values[4] };
}
function numericId(value, group) {
  if (typeof value === 'number') return value >>> 0;
  const resolved = native(group ? 'gidByName' : 'uidByName', value);
  return resolved === null || resolved === undefined ? -1 : resolved;
}
function setter(name, group) {
  return function(id) {
    if (typeof id === 'number' && id >>> 0 === 0xffffffff) return 1;
    const numeric = numericId(id, group);
    if (numeric === -1) return 1;
    const result = native(name, numeric);
    throwPosix(result);
    return result;
  };
}
function setgroups(groups) {
  const values = [];
  for (let i = 0; i < groups.length; i++) {
    const numeric = numericId(groups[i], true);
    if (numeric === -1) return i + 1;
    values.push(numeric);
  }
  const result = native('setgroups', values);
  throwPosix(result);
  return result;
}
function initgroups(user, extraGroup) {
  let name = user;
  if (typeof user === 'number') {
    name = native('userName', user >>> 0);
    if (name === null || name === undefined) return 1;
  }
  const gid = numericId(extraGroup, true);
  if (gid === -1) return 2;
  const result = native('initgroups', typeof user === 'number' ? user >>> 0 : name, gid, typeof user === 'number');
  throwPosix(result);
  return result;
}

const out = {
  __proto__: null,
  safeGetenv,
  getTempDir,
};
if (!isWindows) {
  Object.defineProperty(out, 'implementsPosixCredentials', { __proto__: null, value: true, enumerable: true });
  out.getuid = () => credentialIndex().uid;
  out.geteuid = () => credentialIndex().euid;
  out.getgid = () => credentialIndex().gid;
  out.getegid = () => credentialIndex().egid;
  out.getgroups = () => credentialIndex().groups;
  if (ramune.ownsProcessState) {
    out.initgroups = initgroups;
    out.setegid = setter('setegid', true);
    out.seteuid = setter('seteuid', false);
    out.setgid = setter('setgid', true);
    out.setuid = setter('setuid', false);
    out.setgroups = setgroups;
  }
}
module.exports = out;
