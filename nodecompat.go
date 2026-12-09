package ramune

import (
	"fmt"
	"os"
	goruntime "runtime"
	"strconv"
	"strings"

	"github.com/i2y/ramune/internal/importcall"
	"github.com/i2y/ramune/internal/nodefs"
)

// NodeCompat installs a minimal Node.js compatibility layer into the JSC
// context. This enables npm packages that depend on Node.js built-ins to
// run in JSC with Go providing the native functionality.
//
// Supported polyfills:
//   - require() — returns polyfilled modules
//   - process.env, process.cwd(), process.platform, process.arch
//   - child_process.spawnSync / execSync (synchronous only)
//   - fs.readFileSync, fs.existsSync, fs.writeFileSync, fs.mkdirSync
//   - path.join, path.resolve, path.dirname, path.basename, path.sep
//   - Buffer.from (basic)
//   - console.log, console.error, console.warn
//   - setTimeout (immediate execution, no real delay)
func NodeCompat() Option {
	return func(c *config) {
		c.nodeCompat = true
	}
}

// installNodeCompat sets up the Node.js compatibility layer.
// Must be called with rt.mu held.
func (r *Runtime) installNodeCompat() error {
	// Binary event payloads cross outside JSON: the event carries the id of
	// its bytes in r.bytePayloads, which JavaScript takes once. The script
	// below captures both functions for the Node.js layers and deletes them.
	if err := r.registerFuncLocked("__go_byte_payload_take", func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("byte payload: id required")
		}
		id, _ := args[0].(float64)
		return r.bytePayloads.take(int(id)), nil
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_byte_payload_put", func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("byte payload: bytes required")
		}
		b, _ := args[0].([]byte)
		return float64(r.bytePayloads.add(b)), nil
	}); err != nil {
		return err
	}

	// require('fs') is Node's lib/fs.js over internal/nodefs (fs_node.go)
	// where nodefs ports libuv's file system, and elsewhere the polyfill.
	if !nodefs.Supported {
		if err := r.installFsPolyfillLocked(); err != nil {
			return err
		}
	}

	// Register Go-backed functions.
	if err := r.installEnvLocked(); err != nil {
		return err
	}
	if err := r.installProcessDirLocked(); err != nil {
		return err
	}
	for name, fn := range pathNatives {
		if err := r.registerFuncLocked(name, fn); err != nil {
			return err
		}
	}
	if err := r.registerFuncLocked("__go_spawn_process_sync", func(args []any) (any, error) {
		if len(args) >= 1 {
			if cmd, ok := args[0].(string); ok {
				if err := r.perms.CheckRun(cmd); err != nil {
					return nil, err
				}
			}
		}
		return goSpawnProcessSync(r.bytePayloads, args)
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_stat", func(args []any) (any, error) {
		if len(args) >= 1 {
			if p, ok := args[0].(string); ok {
				if err := r.perms.CheckRead(p); err != nil {
					return nodeFSDenied(err, "FileSystemRead", p), nil
				}
			}
		}
		return goStat(args)
	}); err != nil {
		return err
	}
	if err := r.installZlibLocked(); err != nil {
		return err
	}
	if err := r.installCryptoNodeLocked(); err != nil {
		return err
	}
	if err := r.installFsLocked(); err != nil {
		return err
	}
	if err := r.installReadHandlesLocked(); err != nil {
		return err
	}
	if err := r.installSignalsLocked(); err != nil {
		return err
	}
	if err := r.installOSProcessLocked(); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_process_exit", func(args []any) (any, error) {
		code := 0
		if len(args) > 0 {
			if c, ok := args[0].(float64); ok {
				code = int(c)
			}
		}
		// Node resets the terminal's mode and standard input's blocking
		// mode as the process exits (ResetStdio).
		resetStdio()
		os.Exit(code)
		return nil, nil
	}); err != nil {
		return err
	}
	// __go_program_end(code, message, stack) ends the program running in r
	// after an exception nothing handled (program.go).
	if err := r.registerFuncLocked("__go_program_end", func(args []any) (any, error) {
		message, _ := goFuncArg(args, 1).(string)
		stack, _ := goFuncArg(args, 2).(string)
		r.endProgram(goFuncIntArg(args, 0), message, stack)
		return nil, nil
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_os_num_cpus", func(args []any) (any, error) {
		return float64(goruntime.NumCPU()), nil
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_pid", func(args []any) (any, error) {
		return float64(os.Getpid()), nil
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_exec_path", goExecPathFunc); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_os_hostname", goOsHostname); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_os_userinfo", goOsUserInfo); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_node_url", goNodeURL); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_hrtime", goHrtime); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_tty_isatty", goTTYIsatty); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_tty_getsize", goTTYGetSize); err != nil {
		return err
	}
	r.packageConfigs = &packageConfigCache{configs: map[string]*packageConfig{}}
	if err := r.registerFuncLocked("__go_read_package_json", r.goReadPackageJSONFunc()); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_nearest_parent_package_json", r.goNearestParentPackageJSONFunc()); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_module_stat", goModuleStatFunc); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_module_realpath", goModuleRealpathFunc); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_module_extensionless_format", r.goModuleExtensionlessFormatFunc()); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_module_read", r.goModuleReadFunc()); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_module_compile", r.goModuleCompileFunc()); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_cjs_parse", r.goCJSParseFunc()); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_compile_function", r.goCompileFunctionFunc()); err != nil {
		return err
	}
	// The source positions of the frames of the scripts the runtime
	// compiled (sourcemap_runtime.go): the trace with them, and the text a
	// script's frames are positions in.
	if err := r.registerFuncLocked("__go_source_positions", func(args []any) (any, error) {
		trace, _ := goFuncArg(args, 0).(string)
		return r.sourceMaps.mapTrace(trace), nil
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_source_text", func(args []any) (any, error) {
		name, _ := goFuncArg(args, 0).(string)
		return r.sourceMaps.sourceText(name), nil
	}); err != nil {
		return err
	}

	if err := r.execLocked(nodeCompatJSSource()); err != nil {
		return err
	}

	// The natives of nodebinding/cares_wrap.js, captured for the lazy graph.
	if err := r.installDNSNodeLocked(); err != nil {
		return err
	}
	if err := r.installNodeNetLocked(); err != nil {
		return err
	}
	if err := r.installNodeHTTPParserLocked(); err != nil {
		return err
	}

	return nil
}

// Go callback implementations are in:
//   nodecompat_fs.go     — filesystem operations
//   nodecompat_path.go   — path, cwd, hrtime
//   env.go               — process.env
//   nodecompat_crypto.go — crypto
//   nodecompat_misc.go   — os, url, spawn, exec

func nodeCompatJSSource() string {
	src := `
(function() {
	// Strict, as Node's lib is: its functions have no own arguments and caller
	// properties, and a detached method gets undefined as this.
	'use strict';
	var reflectApply = Reflect.apply;
	var functionBind = Function.prototype.bind;
	var uncurryThis = reflectApply(functionBind, functionBind, [Function.prototype.call]);
	var objectDefineProperty = Object.defineProperty;
	var objectSetPrototypeOf = Object.setPrototypeOf;
	var objectHasOwn = Object.hasOwn;
	var objectCreate = Object.create;
	var symbolFor = Symbol.for;
	var reflectGet = Reflect.get;
	var reflectConstruct = Reflect.construct;
	var reflectSet = Reflect.set;
	var reflectHas = Reflect.has;
	var reflectGetOwnPropertyDescriptor = Reflect.getOwnPropertyDescriptor;
	var objectFreeze = Object.freeze;
	var objectAssign = Object.assign;
	var numberIsSafeInteger = Number.isSafeInteger;
	var stringIndexOf = uncurryThis(String.prototype.indexOf);
	var stringSlice = uncurryThis(String.prototype.slice);
	var stringReplace = uncurryThis(String.prototype.replace);
	var stringToLowerCase = uncurryThis(String.prototype.toLowerCase);
	var ramuneUtilBridge = globalThis.__ramuneUtil;
	// The navigator.userAgent of Node's navigator (nodelib/internal/navigator.js):
	// the runtime's single product token (globalscope.go).
	objectDefineProperty(ramuneUtilBridge, 'userAgent', {
		__proto__: null, value: '__USER_AGENT__', writable: false, enumerable: false, configurable: false
	});
	// process.platform (guessPlatform).
	var _platform = '__PLATFORM__';
	// Node's own modules, which load on first use (inspect_lazy.js).
	function nodeModule(id) { return ramuneUtilBridge.requireNode(id); }
	function nodeEventEmitter() { return nodeModule('events'); }
	function nodeStream() { return nodeModule('stream'); }
	var bytePayloadTake = globalThis.__go_byte_payload_take;
	var bytePayloadPut = globalThis.__go_byte_payload_put;
	delete globalThis.__go_byte_payload_take;
	delete globalThis.__go_byte_payload_put;
	objectDefineProperty(ramuneUtilBridge, 'bytePayloadTake', {
		__proto__: null, value: bytePayloadTake, writable: false, enumerable: false, configurable: false
	});
	objectDefineProperty(ramuneUtilBridge, 'bytePayloadPut', {
		__proto__: null, value: bytePayloadPut, writable: false, enumerable: false, configurable: false
	});

	// --- path ---
	// The path functions of the runtime's own code (the module loaders
	// below): Node's path.posix, or path.win32 on Windows, as Node's loaders
	// have them, in Go (internal/nodepath). require('path') is Node's
	// lib/path.js. The functions validate their arguments as Node's do, so
	// that only strings reach Go, and resolve reads the working directory
	// where Node's does. They use no builtin a script can replace.
	var pathResolveNative = globalThis.__go_path_resolve;
	var pathResolveInNative = globalThis.__go_path_resolve_in;
	var pathJoinNative = globalThis.__go_path_join;
	var pathNormalizeNative = globalThis.__go_path_normalize;
	var pathDirnameNative = globalThis.__go_path_dirname;
	var pathBasenameNative = globalThis.__go_path_basename;
	var pathExtnameNative = globalThis.__go_path_extname;
	var pathIsAbsoluteNative = globalThis.__go_path_is_absolute;
	delete globalThis.__go_path_resolve;
	delete globalThis.__go_path_resolve_in;
	delete globalThis.__go_path_join;
	delete globalThis.__go_path_normalize;
	delete globalThis.__go_path_dirname;
	delete globalThis.__go_path_basename;
	delete globalThis.__go_path_extname;
	delete globalThis.__go_path_is_absolute;
	var pathArraySlice = uncurryThis(Array.prototype.slice);
	// validatePathString is Node's validateString, as the path functions
	// call it.
	function validatePathString(value, name) {
		if (typeof value !== 'string') throw new (nodeModule('internal/errors').codes.ERR_INVALID_ARG_TYPE)(name, 'string', value);
	}
	// resolveDirectory is the working directory Node's path.resolve reads
	// for device (__go_path_resolve): process.cwd(), or on Windows, for a
	// drive that a path names without a root, the drive's directory in the
	// environment, or the drive's root when that one is on another drive.
	// A directory that is not a string (process.cwd replaced) becomes one.
	function resolveDirectory(device) {
		var dir;
		if (device === '') {
			dir = p.cwd();
		} else {
			dir = p.env['=' + device] || p.cwd();
			if (dir === undefined || (stringToLowerCase(stringSlice(dir, 0, 2)) !== stringToLowerCase(device) && stringCharCodeAt(dir, 2) === 92)) dir = device + '\\';
		}
		return typeof dir === 'string' ? dir : reflectApply(stringConcatFunction, '', [dir]);
	}
	var path = {
		// Node's resolve validates the arguments from the last one back to
		// the one that makes the path absolute, where its loop stops. Go
		// resolves the strings after the last argument that is not one; when
		// the path needs more, that argument is Node's error.
		resolve: function() {
			var k = arguments.length - 1;
			while (k >= 0 && typeof arguments[k] === 'string') k--;
			var resolved = reflectApply(pathResolveNative, null, k < 0 ? arguments : pathArraySlice(arguments, k + 1));
			if (typeof resolved === 'string') return resolved;
			if (k >= 0) validatePathString(arguments[k], 'paths[' + k + ']');
			var args = [resolveDirectory(resolved[0])];
			for (var i = 0; i < arguments.length; i++) args[i + 1] = arguments[i];
			return reflectApply(pathResolveInNative, null, args);
		},
		join: function() {
			for (var i = 0; i < arguments.length; i++) validatePathString(arguments[i], 'path');
			return reflectApply(pathJoinNative, null, arguments);
		},
		normalize: function(p) {
			validatePathString(p, 'path');
			return pathNormalizeNative(p);
		},
		dirname: function(p) {
			validatePathString(p, 'path');
			return pathDirnameNative(p);
		},
		basename: function(p) {
			validatePathString(p, 'path');
			return pathBasenameNative(p);
		},
		extname: function(p) {
			validatePathString(p, 'path');
			return pathExtnameNative(p);
		},
		isAbsolute: function(p) {
			validatePathString(p, 'path');
			return pathIsAbsoluteNative(p);
		},
		sep: _platform === 'win32' ? '\\' : '/',
		delimiter: _platform === 'win32' ? ';' : ':'
	};

	function nodeBufferClass() {
		return ramuneUtilBridge.requireNode('buffer').Buffer;
	}
	function bufferFromUint8(u8) {
		var B = nodeBufferClass();
		return B.from(u8.buffer, u8.byteOffset, u8.byteLength);
	}
	function newStringDecoder(encoding) {
		return new (ramuneUtilBridge.requireNode('string_decoder').StringDecoder)(encoding);
	}
	// A child's stdout or stderr emits Buffers, or strings after
	// setEncoding, a character split between chunks waiting for the rest.
	function childOutput() {
		var out = new (nodeEventEmitter())();
		out._decoder = null;
		out.setEncoding = function(encoding) { out._decoder = newStringDecoder(encoding); return out; };
		return out;
	}
	function emitChildOutput(out, u8) {
		if (u8.length === 0) return;
		if (out._decoder === null) { out.emit('data', bufferFromUint8(u8)); return; }
		var text = out._decoder.write(bufferFromUint8(u8));
		if (text.length !== 0) out.emit('data', text);
	}
	function endChildOutput(out) {
		if (out._decoder !== null) {
			var rest = out._decoder.end();
			if (rest.length !== 0) out.emit('data', rest);
		}
		out.emit('end');
	}
	function bytesForWrite(data, encoding) {
		if (typeof data === 'string') return nodeBufferClass().from(data, encoding || 'utf8');
		return data;
	}

	// --- fs ---
	// require('fs') is Node's lib/fs.js (fs_node.go) where internal/nodefs
	// ports libuv's file system; elsewhere it is fsPolyfill's object over
	// Go's os package.
	var nodeFsPorted = __NODE_FS__;
	// require('net') is Node's lib/net.js where net_node_unix.go ports
	// libuv's Unix streams; elsewhere it is the runtime's implementation.
	var nodeNetPorted = __NODE_NET__;
	// fsNativeResult turns a legacy fs native's permission record into
	// Node's ERR_ACCESS_DENIED; accessDenied is the helper below, hoisted here.
	function fsNativeResult(value) {
		if (Array.isArray(value) && value[0] === '\x00ramune-fs-denied') throw accessDenied(value[1], value[2], value[3]);
		return value;
	}
	function fsPolyfill() {
		function fsNative(fn) {
			return function() { return fsNativeResult(fn.apply(null, arguments)); };
		}
		var fsNativeReadFile = fsNative(__go_read_file);
		var fsNativeWriteFile = fsNative(__go_write_file);
		var fsNativeAppendFile = fsNative(__go_append_file);
		var fsNativeFileExists = fsNative(__go_file_exists);
		var fsNativeMkdir = fsNative(__go_mkdir);
		var fsNativeMkdtemp = fsNative(__go_mkdtemp);
		var fsNativeReaddir = fsNative(__go_readdir);
		var fsNativeStat = fsNative(__go_stat);
		var fsNativeRealpath = fsNative(__go_realpath);
		var fsNativeAccess = fsNative(__go_access);
		var fsNativeCopyFile = fsNative(__go_copy_file);
		var fsNativeRm = fsNative(__go_rm);
		var fsNativeChmod = fsNative(__go_chmod);
		var fsNativeSymlink = fsNative(__go_symlink);
		var fsNativeReadlink = fsNative(__go_readlink);
		var fsNativeRename = fsNative(__go_rename);
		var fsNativeCpSync = fsNative(__go_cp_sync);
		// fsEncodingOption returns the encoding of the options of an fs
		// function, a string or an object with encoding, as Node's getOptions
		// and assertEncoding check them.
		function fsEncodingOption(options) {
			if (options === undefined || options === null || typeof options === 'function') return undefined;
			var encoding;
			if (typeof options === 'string') {
				encoding = options;
			} else if (typeof options === 'object') {
				encoding = options.encoding;
			} else {
				throw new (nodeModule('internal/errors').codes.ERR_INVALID_ARG_TYPE)('options', ['string', 'Object'], options);
			}
			if (encoding !== 'buffer' && encoding && !Buffer.isEncoding(encoding)) {
				throw new (nodeModule('internal/errors').codes.ERR_INVALID_ARG_VALUE)('encoding', encoding, 'is invalid encoding');
			}
			return encoding;
		}
		// mkdtempPrefix returns the prefix of fs.mkdtemp, a path, the bytes of
		// one or a file URL, as a path, after the checks of Node's
		// getValidatedPath. Node warns, once, of a prefix that ends with X:
		// mkdtemp(3) of macOS and the BSDs takes its X's for part of the
		// template.
		var mkdtempWarned = false;
		function mkdtempPrefix(prefix) {
			var codes = nodeModule('internal/errors').codes;
			var prefixPath = isURL(prefix) ? fileURLToFilePath(prefix) : prefix;
			var isString = typeof prefixPath === 'string';
			if (!isString && !(prefixPath instanceof Uint8Array)) {
				throw new codes.ERR_INVALID_ARG_TYPE('prefix', ['string', 'Buffer', 'URL'], prefixPath);
			}
			var hasNull = isString && stringIndexOf(prefixPath, '\u0000') !== -1;
			for (var i = 0; !isString && !hasNull && i < prefixPath.length; i++) hasNull = prefixPath[i] === 0;
			if (hasNull) {
				throw new codes.ERR_INVALID_ARG_VALUE('prefix', prefixPath, 'must be a string, Uint8Array, or URL without null bytes');
			}
			var endsWithX = isString ? prefixPath[prefixPath.length - 1] === 'X' : prefixPath[prefixPath.length - 1] === 0x58;
			if (endsWithX && !mkdtempWarned) {
				mkdtempWarned = true;
				p.emitWarning('mkdtemp() and mkstemp() templates ending with X are not portable. For details see: https://nodejs.org/api/fs.html');
			}
			return isString ? prefixPath : bufferFromUint8(prefixPath).toString();
		}
		var fs = {
			readFileSync: function(p, opts) {
				var bytes = fsNativeReadFile(String(p));
				var buf = bufferFromUint8(bytes);
				var encoding = typeof opts === 'string' ? opts : (opts && opts.encoding);
				if (encoding) return buf.toString(encoding);
				return buf;
			},
			writeFileSync: function(p, data, opts) {
				var encoding = typeof opts === 'string' ? opts : (opts && opts.encoding);
				fsNativeWriteFile(String(p), bytesForWrite(data, encoding));
			},
			appendFileSync: function(p, data, opts) {
				var encoding = typeof opts === 'string' ? opts : (opts && opts.encoding);
				fsNativeAppendFile(String(p), bytesForWrite(data, encoding));
			},
			existsSync: function(p) {
				return fsNativeFileExists(String(p));
			},
			mkdirSync: function(p, opts) {
				fsNativeMkdir(String(p));
			},
			// mkdtempSync(prefix, options) creates a directory whose name is
			// prefix and six random characters, and returns its path.
			mkdtempSync: function(prefix, opts) {
				var encoding = fsEncodingOption(opts);
				var created = fsNativeMkdtemp(mkdtempPrefix(prefix));
				if (encoding === 'buffer') return Buffer.from(created);
				return encoding ? Buffer.from(created).toString(encoding) : created;
			},
			readdirSync: function(p, opts) {
				var withFileTypes = opts && opts.withFileTypes;
				var raw = fsNativeReaddir(String(p), withFileTypes ? 'true' : 'false');
				var entries = JSON.parse(raw);
				if (withFileTypes) {
					return entries.map(function(e) {
						return {
							name: e.name,
							parentPath: String(p),
							path: String(p),
							isFile: function() { return e.isFile; },
							isDirectory: function() { return e.isDirectory; },
							isSymbolicLink: function() { return !!e.isSymbolicLink; },
							isBlockDevice: function() { return false; },
							isCharacterDevice: function() { return false; },
							isFIFO: function() { return false; },
							isSocket: function() { return false; }
						};
					});
				}
				return entries;
			},
			statSync: function(p) {
				try {
					var raw = fsNativeStat(String(p));
					var s = JSON.parse(raw);
					return {
						isFile: function() { return s.isFile; },
						isDirectory: function() { return s.isDirectory; },
						isSymbolicLink: function() { return !!s.isSymbolicLink; },
						isBlockDevice: function() { return false; },
						isCharacterDevice: function() { return false; },
						isFIFO: function() { return false; },
						isSocket: function() { return false; },
						size: s.size,
						mtimeMs: s.mtimeMs,
						mtime: new Date(s.mtimeMs),
						atimeMs: s.mtimeMs,
						atime: new Date(s.mtimeMs),
						ctimeMs: s.mtimeMs,
						ctime: new Date(s.mtimeMs),
						birthtimeMs: s.mtimeMs,
						birthtime: new Date(s.mtimeMs),
						mode: s.mode || 0o644,
						nlink: 1, uid: 0, gid: 0, rdev: 0, blksize: 4096, blocks: 0, dev: 0, ino: 0
					};
				} catch(e) {
					var err = new Error('ENOENT: no such file or directory: ' + p);
					err.code = 'ENOENT';
					throw err;
				}
			},
			lstatSync: function(p) { return this.statSync(p); },
			unlinkSync: function(p) { fsNativeRm(String(p), 'false'); },
			realpathSync: (function() {
				var f = function(p) { return fsNativeRealpath(String(p)); };
				f.native = f;
				return f;
			})(),
			accessSync: function(p) { fsNativeAccess(String(p)); },
			copyFileSync: function(src, dest) { fsNativeCopyFile(String(src), String(dest)); },
			rmSync: function(p, opts) {
				var recursive = (opts && opts.recursive) ? 'true' : 'false';
				fsNativeRm(String(p), recursive);
			},
			rmdirSync: function(p, opts) {
				var recursive = (opts && opts.recursive) ? 'true' : 'false';
				fsNativeRm(String(p), recursive);
			},
			chmodSync: function(p, mode) { fsNativeChmod(String(p), mode); },
			symlinkSync: function(target, p) { fsNativeSymlink(String(target), String(p)); },
			readlinkSync: function(p) { return fsNativeReadlink(String(p)); },
			// The bytes start to end (inclusive) of the file, in chunks of
			// highWaterMark bytes (64 KiB, as Node's ReadStream), as strings when
			// an encoding is given.
			createReadStream: function(p, opts) {
				if (typeof opts === 'string') opts = { encoding: opts };
				var rs = new (nodeStream().Readable)({ read: function() {}, encoding: opts && opts.encoding });
				var content;
				try {
					content = bufferFromUint8(fsNativeReadFile(String(p)));
				} catch (e) {
					// Node opens the file asynchronously and reports a failure then.
					queueMicrotask(function() { rs.destroy(e); });
					return rs;
				}
				var start = opts && opts.start !== undefined ? opts.start : 0;
				var end = opts && opts.end !== undefined ? Math.min(opts.end + 1, content.length) : content.length;
				var chunkSize = (opts && opts.highWaterMark) || 65536;
				for (var i = start; i < end; i += chunkSize) rs.push(content.subarray(i, Math.min(i + chunkSize, end)));
				rs.push(null);
				return rs;
			},
			// Each chunk is appended to the file as it is written. The file is
			// created, or truncated unless the flags append, at once.
			createWriteStream: function(p, opts) {
				var path = String(p);
				var flags = (opts && typeof opts === 'object' && opts.flags) || 'w';
				var openError = null;
				try {
					if (flags[0] === 'a') fsNativeAppendFile(path, new Uint8Array(0));
					else fsNativeWriteFile(path, new Uint8Array(0));
				} catch (e) {
					openError = e;
				}
				var ws = new (nodeStream().Writable)({
					write: function(chunk, encoding, cb) {
						try {
							fsNativeAppendFile(path, bytesForWrite(chunk, encoding));
						} catch (e) {
							cb(e);
							return;
						}
						cb();
					}
				});
				ws.path = p;
				// Node opens the file asynchronously and reports a failure then.
				// The stream closes after it finishes, as Writable does.
				if (openError !== null) queueMicrotask(function() { ws.destroy(openError); });
				return ws;
			},
			renameSync: function(oldPath, newPath) {
				fsNativeRename(String(oldPath), String(newPath));
			},
			cpSync: function(src, dest) {
				fsNativeCpSync(String(src), String(dest));
			}
		};
		// fs.constants is Node's internalBinding('constants').fs, a read-only
		// property (lib/fs.js).
		objectDefineProperty(fs, 'constants', {
			__proto__: null, configurable: false, enumerable: true, writable: false, value: ramuneUtilBridge.nodeFsConstants()
		});
		// Async callback versions — wrap sync operations in setTimeout(cb, 0).
		fs.readFile = function(path, opts, cb) {
			if (typeof opts === 'function') { cb = opts; opts = undefined; }
			try { var data = fs.readFileSync(path, opts); if (cb) setTimeout(function() { cb(null, data); }, 0); }
			catch(e) { if (cb) setTimeout(function() { cb(e); }, 0); }
		};
		fs.writeFile = function(path, data, opts, cb) {
			if (typeof opts === 'function') { cb = opts; opts = {}; }
			try { fs.writeFileSync(path, data, opts); if (cb) setTimeout(function() { cb(null); }, 0); }
			catch(e) { if (cb) setTimeout(function() { cb(e); }, 0); }
		};
		fs.stat = function(path, cb) {
			try { var s = fs.statSync(path); if (cb) setTimeout(function() { cb(null, s); }, 0); }
			catch(e) { if (cb) setTimeout(function() { cb(e); }, 0); }
		};
		fs.readdir = function(path, opts, cb) {
			if (typeof opts === 'function') { cb = opts; opts = {}; }
			try { var entries = fs.readdirSync(path, opts); if (cb) setTimeout(function() { cb(null, entries); }, 0); }
			catch(e) { if (cb) setTimeout(function() { cb(e); }, 0); }
		};
		fs.unlink = function(path, cb) {
			try { fs.rmSync(path); if (cb) setTimeout(function() { cb(null); }, 0); }
			catch(e) { if (cb) setTimeout(function() { cb(e); }, 0); }
		};
		fs.mkdtemp = function(prefix, opts, cb) {
			if (typeof opts === 'function') { cb = opts; opts = undefined; }
			try { var created = fs.mkdtempSync(prefix, opts); if (cb) setTimeout(function() { cb(null, created); }, 0); }
			catch(e) { if (cb) setTimeout(function() { cb(e); }, 0); }
		};
		// fs.promises — Promise wrappers around sync implementations.
		fs.promises = {
			constants: fs.constants,
			readFile: function(p, opts) { try { return Promise.resolve(fs.readFileSync(p, opts)); } catch(e) { return Promise.reject(e); } },
			writeFile: function(p, data) { try { fs.writeFileSync(p, data); return Promise.resolve(); } catch(e) { return Promise.reject(e); } },
			access: function(p) { try { fs.accessSync(p); return Promise.resolve(); } catch(e) { return Promise.reject(e); } },
			stat: function(p) { try { return Promise.resolve(fs.statSync(p)); } catch(e) { return Promise.reject(e); } },
			readdir: function(p, opts) { try { return Promise.resolve(fs.readdirSync(p, opts)); } catch(e) { return Promise.reject(e); } },
			mkdir: function(p, opts) { try { fs.mkdirSync(p, opts); return Promise.resolve(); } catch(e) { return Promise.reject(e); } },
			mkdtemp: function(prefix, opts) { try { return Promise.resolve(fs.mkdtempSync(prefix, opts)); } catch(e) { return Promise.reject(e); } },
			rm: function(p, opts) { try { fs.rmSync(p, opts); return Promise.resolve(); } catch(e) { return Promise.reject(e); } },
			copyFile: function(src, dest) { try { fs.copyFileSync(src, dest); return Promise.resolve(); } catch(e) { return Promise.reject(e); } },
			rename: function(o, n) { try { fs.renameSync(o, n); return Promise.resolve(); } catch(e) { return Promise.reject(e); } },
			appendFile: function(p, data) { try { fs.appendFileSync(p, data); return Promise.resolve(); } catch(e) { return Promise.reject(e); } },
			unlink: function(p) { try { fs.unlinkSync(p); return Promise.resolve(); } catch(e) { return Promise.reject(e); } }
		};
		return fs;
	}

	// --- child_process exec/execFile ---
	// These are Node v26.14.0's lib/child_process.js normalizeExecArgs,
	// exec, customPromiseExecFunction, normalizeExecFileArgs, execFile,
	// validateTimeout, validateMaxBuffer and sanitizeKillSignal. Ramune:
	// they are functions of this compatibility script rather than a module,
	// primordials are the intrinsics captured above, Promise.withResolvers
	// is the equivalent constructor callback, and the process itself is the
	// asynchronous spawn that asyncspawn.go installs over child_process.spawn.
	function cpValidators() { return nodeModule('internal/validators'); }
	function cpValidateTimeout(timeout) {
		if (timeout != null) {
			cpValidators().validateInteger(timeout, 'timeout', 0);
		}
	}
	function cpValidateMaxBuffer(maxBuffer) {
		if (maxBuffer != null) {
			cpValidators().validateNumber(maxBuffer, 'options.maxBuffer', 0);
		}
	}
	function cpSanitizeKillSignal(killSignal) {
		if (typeof killSignal === 'string' || typeof killSignal === 'number') {
			return nodeModule('internal/util').convertToValidSignal(killSignal);
		} else if (killSignal != null) {
			throw new (nodeErrors().codes.ERR_INVALID_ARG_TYPE)('options.killSignal', ['string', 'number'], killSignal);
		}
	}
	function cpNormalizeExecArgs(command, options, callback) {
		cpValidators().validateString(command, 'command');
		spawnNullCheck(command, 'command');

		if (typeof options === 'function') {
			callback = options;
			options = undefined;
		}

		// Make a shallow copy so we don't clobber the user's options object.
		options = { __proto__: null, ...options };
		options.shell = typeof options.shell === 'string' ? options.shell : true;

		return {
			file: command,
			options: options,
			callback: callback,
		};
	}
	function cpExec(command, options, callback) {
		var opts = cpNormalizeExecArgs(command, options, callback);
		return child_process.execFile(opts.file, opts.options, opts.callback);
	}
	function cpPromiseWithResolvers() {
		var resolve, reject;
		var promise = new Promise(function(res, rej) { resolve = res; reject = rej; });
		return { promise: promise, resolve: resolve, reject: reject };
	}
	// Ramune: internal/util's assignFunctionName, kept local so defining the
	// custom promisified functions does not load Node's module graph.
	function cpAssignFunctionName(name, fn) {
		return objectDefineProperty(fn, 'name', {
			__proto__: null,
			writable: false,
			enumerable: false,
			configurable: true,
			value: name,
		});
	}
	function cpCustomPromiseExecFunction(orig) {
		return cpAssignFunctionName(orig.name, function() {
			var resolvers = cpPromiseWithResolvers();
			var args = new Array(arguments.length + 1);
			for (var i = 0; i < arguments.length; i++) args[i] = arguments[i];
			args[arguments.length] = function(err, stdout, stderr) {
				if (err !== null) {
					err.stdout = stdout;
					err.stderr = stderr;
					resolvers.reject(err);
				} else {
					resolvers.resolve({ stdout: stdout, stderr: stderr });
				}
			};
			resolvers.promise.child = reflectApply(orig, undefined, args);
			return resolvers.promise;
		});
	}
	function cpNormalizeExecFileArgs(file, args, options, callback) {
		if (Array.isArray(args)) {
			args = args.slice();
		} else if (args != null && typeof args === 'object') {
			callback = options;
			options = args;
			args = null;
		} else if (typeof args === 'function') {
			callback = args;
			options = null;
			args = null;
		}

		if (args == null) args = [];

		if (typeof options === 'function') {
			callback = options;
		} else if (options != null) {
			cpValidators().validateObject(options, 'options');
		}

		if (options == null) options = {};

		if (callback != null) {
			cpValidators().validateFunction(callback, 'callback');
		}

		// Validate argv0, if present.
		if (options.argv0 != null) {
			cpValidators().validateString(options.argv0, 'options.argv0');
			spawnNullCheck(options.argv0, 'options.argv0');
		}

		return { file: file, args: args, options: options, callback: callback };
	}
	function cpExecFile(file, args, options, callback) {
		var normalized = cpNormalizeExecFileArgs(file, args, options, callback);
		file = normalized.file;
		args = normalized.args;
		options = normalized.options;
		callback = normalized.callback;

		options = {
			__proto__: null,
			encoding: 'utf8',
			timeout: 0,
			maxBuffer: 1024 * 1024,
			killSignal: 'SIGTERM',
			cwd: null,
			env: null,
			shell: false,
			...options,
		};

		// Validate the timeout, if present.
		cpValidateTimeout(options.timeout);

		// Validate maxBuffer, if present.
		cpValidateMaxBuffer(options.maxBuffer);

		options.killSignal = cpSanitizeKillSignal(options.killSignal);

		var child = child_process.spawn(file, args, {
			cwd: options.cwd,
			env: options.env,
			gid: options.gid,
			shell: options.shell,
			signal: options.signal,
			uid: options.uid,
			windowsHide: !!options.windowsHide,
			windowsVerbatimArguments: !!options.windowsVerbatimArguments,
		});
		var Buffer = nodeBufferClass();

		var encoding;
		var _stdout = [];
		var _stderr = [];
		if (options.encoding !== 'buffer' && Buffer.isEncoding(options.encoding)) {
			encoding = options.encoding;
		} else {
			encoding = null;
		}
		var stdoutLen = 0;
		var stderrLen = 0;
		var killed = false;
		var exited = false;
		var timeoutId;

		var ex = null;

		var cmd = file;

		function exithandler(code, signal) {
			if (exited) return;
			exited = true;

			if (timeoutId) {
				clearTimeout(timeoutId);
				timeoutId = null;
			}

			if (!callback) return;

			// merge chunks
			var stdout;
			var stderr;
			if (encoding || (child.stdout && child.stdout.readableEncoding)) {
				stdout = _stdout.join('');
			} else {
				stdout = Buffer.concat(_stdout);
			}
			if (encoding || (child.stderr && child.stderr.readableEncoding)) {
				stderr = _stderr.join('');
			} else {
				stderr = Buffer.concat(_stderr);
			}

			if (!ex && code === 0 && signal === null) {
				callback(null, stdout, stderr);
				return;
			}

			if (args && args.length)
				cmd += ' ' + args.join(' ');

			if (!ex) {
				ex = nodeErrors().genericNodeError('Command failed: ' + cmd + '\n' + stderr, {
					code: code < 0 ? nodeModule('internal/util').getSystemErrorName(code) : code,
					killed: child.killed || killed,
					signal: signal,
				});
			}

			ex.cmd = cmd;
			ex.timedOut = child.timedOut;
			callback(ex, stdout, stderr);
		}

		function errorhandler(e) {
			ex = e;

			if (child.stdout)
				child.stdout.destroy();

			if (child.stderr)
				child.stderr.destroy();

			exithandler();
		}

		function kill() {
			if (child.stdout)
				child.stdout.destroy();

			if (child.stderr)
				child.stderr.destroy();

			killed = true;
			try {
				return child.kill(options.killSignal);
			} catch (e) {
				ex = e;
				exithandler();
			}
			return false;
		}

		if (options.timeout > 0) {
			timeoutId = setTimeout(function delayedKill() {
				// The child may have exited already, with a descendant keeping its
				// stdio open: kill() reports whether the signal was actually sent.
				child.timedOut = kill();
				timeoutId = null;
			}, options.timeout);
		}

		if (child.stdout) {
			if (encoding)
				child.stdout.setEncoding(encoding);

			child.stdout.on('data', function onChildStdout(chunk) {
				// Do not need to count the length
				if (options.maxBuffer === Infinity) {
					_stdout.push(chunk);
					return;
				}
				var streamEncoding = child.stdout.readableEncoding;
				var length = streamEncoding ?
					Buffer.byteLength(chunk, streamEncoding) :
					chunk.length;
				var slice = streamEncoding ?
					function(buf, start, end) { return stringSlice(buf, start, end); } :
					function(buf, start, end) { return buf.slice(start, end); };
				stdoutLen += length;

				if (stdoutLen > options.maxBuffer) {
					var truncatedLen = options.maxBuffer - (stdoutLen - length);
					_stdout.push(slice(chunk, 0, truncatedLen));

					ex = new (nodeErrors().codes.ERR_CHILD_PROCESS_STDIO_MAXBUFFER)('stdout');
					kill();
				} else {
					_stdout.push(chunk);
				}
			});
		}

		if (child.stderr) {
			if (encoding)
				child.stderr.setEncoding(encoding);

			child.stderr.on('data', function onChildStderr(chunk) {
				// Do not need to count the length
				if (options.maxBuffer === Infinity) {
					_stderr.push(chunk);
					return;
				}
				var streamEncoding = child.stderr.readableEncoding;
				var length = streamEncoding ?
					Buffer.byteLength(chunk, streamEncoding) :
					chunk.length;
				stderrLen += length;

				if (stderrLen > options.maxBuffer) {
					var truncatedLen = options.maxBuffer - (stderrLen - length);
					_stderr.push(chunk.slice(0, truncatedLen));

					ex = new (nodeErrors().codes.ERR_CHILD_PROCESS_STDIO_MAXBUFFER)('stderr');
					kill();
				} else {
					_stderr.push(chunk);
				}
			});
		}

		child.addListener('close', exithandler);
		child.addListener('error', errorhandler);

		return child;
	}
	cpAssignFunctionName('exec', cpExec);
	cpAssignFunctionName('execFile', cpExecFile);
	objectDefineProperty(cpExec, symbolFor('nodejs.util.promisify.custom'), {
		__proto__: null,
		enumerable: false,
		value: cpCustomPromiseExecFunction(cpExec),
	});
	objectDefineProperty(cpExecFile, symbolFor('nodejs.util.promisify.custom'), {
		__proto__: null,
		enumerable: false,
		value: cpCustomPromiseExecFunction(cpExecFile),
	});

	// --- child_process ---
	var child_process = {
		exec: cpExec,
		execFile: cpExecFile,
		spawn: function(cmd, args, opts) {
			// Deferred-execution spawn: collects input, runs synchronously when
			// event listeners are set up. Simulates async spawn for SDKs.
			var inputChunks = [];
			var dataCallbacks = [];
			var closeCallbacks = [];
			var errorCallbacks = [];
			var exitCallbacks = [];
			var stderrDataCallbacks = [];
			var executed = false;
			var result = null;

			function doExec() {
				if (executed) return;
				executed = true;
				var input = inputChunks.length ? nodeBufferClass().concat(inputChunks) : undefined;
				var spawnOpts = { ...(opts || {}), input: input, encoding: 'buffer' };
				result = child_process.spawnSync(cmd, args, spawnOpts);
			}

			// Split output into line-based chunks for event firing.
			function fireChunked(data, callbacks) {
				if (!data || callbacks.length === 0) return;
				var lines = data.split('\n');
				for (var i = 0; i < lines.length; i++) {
					var chunk = lines[i];
					if (i < lines.length - 1) chunk += '\n';
					else if (chunk === '') continue;
					for (var j = 0; j < callbacks.length; j++) {
						callbacks[j](chunk);
					}
				}
			}

			// The command runs later: no process has started yet, and a
			// ChildProcess without a process has no pid.
			var child = new (nodeEventEmitter())();
			child.pid = undefined;
			child.killed = false;
			child.exitCode = null;
			child.connected = true;

			child.stdout = childOutput();
			child.stdout.pipe = function(dest) { return dest; };
			child.stderr = childOutput();

			var stdinEnded = false;
			var execScheduled = false;

			function scheduleExec() {
				if (execScheduled) return;
				execScheduled = true;
				setImmediate(function() {
					if (executed) return;
					doExec();
					child.exitCode = result.status;
					if (result.error) child.emit('error', result.error);
					if (result.stdout) emitChildOutput(child.stdout, result.stdout);
					endChildOutput(child.stdout);
					if (result.stderr) emitChildOutput(child.stderr, result.stderr);
					endChildOutput(child.stderr);
					child.emit('close', result.status);
					child.emit('exit', result.status);
				});
			}

			child.stdin = new (nodeEventEmitter())();
			child.stdin.writable = true;
			child.stdin.write = function(data) {
				inputChunks.push(bytesForWrite(data));
				// Schedule execution after all writes in this tick.
				scheduleExec();
				return true;
			};
			child.stdin.end = function(data) {
				if (data) inputChunks.push(bytesForWrite(data));
				stdinEnded = true;
				scheduleExec();
			};

			// The child must run even when nobody writes to stdin or listens.
			scheduleExec();
			child.kill = function(signal) { child.killed = true; child.emit('exit', null, signal || 'SIGTERM'); };
			child.ref = function() { return child; };
			child.unref = function() { return child; };
			return child;
		},
		fork: function() {
			throw new Error('child_process.fork is not supported in ramune');
		}
	};

	// Node.js compat: global === globalThis
	if (typeof globalThis.global === 'undefined') {
		globalThis.global = globalThis;
	}

	// --- process ---
	// Node's process is an instance of a function named process, and
	// EventEmitter.prototype is its prototype's prototype
	// (lib/internal/bootstrap/node.js). Node's events module loads with the
	// rest of Node's modules on first use; until then process's prototype's
	// prototype holds the methods of startupEmitterMethods below.
	var processConstructor = function process() {};
	var processPrototype = processConstructor.prototype;
	var p = globalThis.process !== null && typeof globalThis.process === 'object' ? globalThis.process : new processConstructor();
	objectSetPrototypeOf(p, processPrototype);
	globalThis.process = p;
	objectDefineProperty(p, Symbol.toStringTag, {
		__proto__: null, value: 'process', writable: true, enumerable: false, configurable: false
	});
	// process.env is Node's (src/node_env_var.cc): an object whose string
	// keys are the variables of the Runtime's environment (env.go), which
	// it reads, sets and deletes, with the attributes of a writable,
	// enumerable and configurable data property. A missing variable falls
	// through to the object's prototype, whose prototype is
	// Object.prototype; a Symbol key reads undefined and cannot be set.
	// Node's interceptors are a Proxy's traps here: inspect formats the
	// object through them, as Ramune cannot tell a Proxy.
	var envNative = __go_env;
	delete globalThis.__go_env;
	var stringConcatFunction = String.prototype.concat;
	// envString is ToString of key or value (a Symbol throws TypeError).
	function envString(value) { return reflectApply(stringConcatFunction, '', [value]); }
	function envDefineError(message) {
		var error = new TypeError(message);
		error.code = 'ERR_INVALID_OBJECT_DEFINE_PROPERTY';
		return error;
	}
	var envDataDescriptorMessage = "'process.env' only accepts a configurable, writable, and enumerable data descriptor";
	var envConstructor = (0, function () {});
	var envObject = new Proxy(objectCreate(envConstructor.prototype), {
		get: function(target, key, receiver) {
			if (typeof key === 'symbol') return undefined;
			var value = envNative('get', key);
			return value !== null ? value : reflectGet(target, key, receiver);
		},
		set: function(target, key, value, receiver) {
			// A set on an object that inherits from process.env makes a
			// property of its own, as V8 does past an interceptor of a
			// prototype.
			if (receiver !== envObject) return reflectSet(target, key, value, receiver);
			envNative('set', envString(key), envString(value));
			return true;
		},
		has: function(target, key) {
			return typeof key === 'string' && envNative('has', key) || reflectHas(target, key);
		},
		// process.env has no property a delete could keep.
		deleteProperty: function(target, key) {
			if (typeof key === 'string') envNative('delete', key);
			return true;
		},
		ownKeys: function() {
			return envNative('keys');
		},
		getOwnPropertyDescriptor: function(target, key) {
			if (typeof key === 'string') {
				var value = envNative('get', key);
				if (value !== null) return { __proto__: null, value: value, writable: true, enumerable: true, configurable: true };
			}
			return reflectGetOwnPropertyDescriptor(target, key);
		},
		defineProperty: function(target, key, descriptor) {
			if (objectHasOwn(descriptor, 'value')) {
				if (!objectHasOwn(descriptor, 'writable') || !objectHasOwn(descriptor, 'enumerable') ||
					!objectHasOwn(descriptor, 'configurable') || !descriptor.configurable ||
					!descriptor.enumerable || !descriptor.writable) {
					throw envDefineError(envDataDescriptorMessage);
				}
				envNative('set', envString(key), envString(descriptor.value));
				return true;
			}
			if (objectHasOwn(descriptor, 'get') || objectHasOwn(descriptor, 'set')) {
				throw envDefineError("'process.env' does not accept an accessor(getter/setter) descriptor");
			}
			throw envDefineError(envDataDescriptorMessage);
		},
		// V8 cannot make an object with interceptors non-extensible.
		preventExtensions: function() {
			return false;
		}
	});
	p.env = envObject;
	// getEnvPairs is process_wrap's: the environment of a child process
	// that gets process.env's, as "name=value" strings, or undefined once
	// process.env is another object.
	function getEnvPairs(env) {
		return env === envObject ? envNative('pairs') : undefined;
	}
	// safeGetenv is credentials' (node_credentials.cc): a variable of the
	// environment process.env reads, even once process.env is another
	// object, or undefined.
	function safeGetenv(name) {
		var value = envNative('get', name);
		return value === null ? undefined : value;
	}
	var envArraySort = Array.prototype.sort;
	var envStringToUpperCase = String.prototype.toUpperCase;
	function envUpperCase(text) { return reflectApply(envStringToUpperCase, text, []); }
	// dedupeWindowsEnvPairs is Node's: Windows' variable names have no
	// case, so of the pairs whose names differ only in case, the first in
	// the lexicographic order of the names.
	function dedupeWindowsEnvPairs(envPairs) {
		var keyed = [];
		for (var i = 0; i < envPairs.length; i++) {
			var eq = stringIndexOf(envPairs[i], '=');
			keyed[keyed.length] = { key: eq === -1 ? envPairs[i] : stringSlice(envPairs[i], 0, eq), pair: envPairs[i] };
		}
		reflectApply(envArraySort, keyed, [function(a, b) { return a.key < b.key ? -1 : a.key > b.key ? 1 : 0; }]);
		var seen = new Set();
		var result = [];
		for (var j = 0; j < keyed.length; j++) {
			var upper = envUpperCase(keyed[j].key);
			if (seen.has(upper)) continue;
			seen.add(upper);
			result[result.length] = keyed[j].pair;
		}
		return result;
	}
	// spawnEnvPairs is the environment of a child process, as "name=value"
	// strings, as Node's normalizeSpawnArguments makes it: process.env's,
	// or, given options.env (or once process.env is another object, a copy
	// of it), the variables of that object, inherited ones too, whose
	// values are not undefined, the values as strings. A name or a string
	// value with a null byte is ERR_INVALID_ARG_VALUE. On Windows, of the
	// names that differ only in case, the first in lexicographic order.
	function spawnEnvPairs(options) {
		var windows = p.platform === 'win32';
		var envPairs;
		if (!options || !options.env) envPairs = getEnvPairs(p.env);
		if (envPairs !== undefined) return windows ? dedupeWindowsEnvPairs(envPairs) : envPairs;
		var env = options && options.env || { ...p.env };
		var envKeys = [];
		for (var key in env) envKeys[envKeys.length] = key;
		if (windows) {
			var seen = new Set();
			var sorted = reflectApply(envArraySort, envKeys, []);
			envKeys = [];
			for (var i = 0; i < sorted.length; i++) {
				var upper = envUpperCase(sorted[i]);
				if (seen.has(upper)) continue;
				seen.add(upper);
				envKeys[envKeys.length] = sorted[i];
			}
		}
		envPairs = [];
		for (var j = 0; j < envKeys.length; j++) {
			var value = env[envKeys[j]];
			if (value === undefined) continue;
			spawnNullCheck(envKeys[j], "options.env['" + envKeys[j] + "']");
			spawnNullCheck(value, "options.env['" + envKeys[j] + "']");
			envPairs[envPairs.length] = envKeys[j] + '=' + envString(value);
		}
		return envPairs;
	}
	// spawnNullCheck is Node's validateArgumentNullCheck.
	function spawnNullCheck(arg, propName) {
		if (typeof arg === 'string' && stringIndexOf(arg, '\u0000') !== -1) {
			throw new (nodeModule('internal/errors').codes.ERR_INVALID_ARG_VALUE)(propName, arg, 'must be a string without null bytes');
		}
	}
	objectDefineProperty(ramuneUtilBridge, 'spawnEnvPairs', {
		__proto__: null, value: spawnEnvPairs, writable: false, enumerable: false, configurable: false
	});
	// process.cwd, process.chdir and process.umask are Node's
	// (lib/internal/bootstrap/switches/does_own_process_state.js; in a
	// worker, does_not_own_process_state.js and the cwd of
	// lib/internal/main/worker_thread.js) over the process's directory and
	// mask (processdir.go), which keeps the directory a Runtime read until a
	// chdir.
	function rawCwd() {
		var dir = __go_cwd();
		if (typeof dir !== 'string') throw uvException(dir, 'uv_cwd');
		return dir;
	}
	// UVException (src/api/exceptions.cc).
	function uvException(errno, syscall, path, dest) {
		var entry = nodeErrors().uvErrmapGet(errno);
		var code = entry !== undefined ? entry[0] : 'Unknown system error ' + errno;
		var message = code + ': ' + (entry !== undefined ? entry[1] : 'Unknown system error ' + errno) + ', ' + syscall;
		if (path !== undefined) message += " '" + path + "'";
		if (dest !== undefined) message += " -> '" + dest + "'";
		var e = new Error(message);
		e.errno = errno;
		e.code = code;
		e.syscall = syscall;
		if (path !== undefined) e.path = path;
		if (dest !== undefined) e.dest = dest;
		return e;
	}
	// The error of the runtime's permission checks, ERR_ACCESS_DENIED, as
	// nodebinding/fs_req.js builds it.
	function accessDenied(message, permission, resource) {
		var e = new Error(message);
		e.code = 'ERR_ACCESS_DENIED';
		e.permission = permission;
		e.resource = resource;
		return e;
	}
	if (__go_owns_process_state()) {
		p.chdir = function wrappedChdir(directory) {
			nodeModule('internal/validators').validateString(directory, 'directory');
			var failure = __go_chdir(directory);
			if (failure != null) {
				if (failure[0] === 'denied') throw accessDenied(failure[1], 'FileSystemRead', failure[2]);
				throw uvException(failure[1], 'chdir', failure[2], failure[3]);
			}
		};
		p.umask = function wrappedUmask(mask) {
			if (mask !== undefined) mask = nodeModule('internal/validators').parseFileMode(mask, 'mask');
			return __go_umask(mask);
		};
		p.cwd = function wrappedCwd() {
			return rawCwd();
		};
	} else {
		p.chdir = function unavailableInWorker() {
			throw new (nodeErrors().codes.ERR_WORKER_UNSUPPORTED_OPERATION)('process.chdir()');
		};
		p.chdir.disabled = true;
		p.umask = function wrappedUmask(mask) {
			// process.umask() is a read-only operation in workers.
			if (mask !== undefined) throw new (nodeErrors().codes.ERR_WORKER_UNSUPPORTED_OPERATION)('Setting process.umask()');
			return __go_umask(mask);
		};
		p.cwd = function() {
			return rawCwd();
		};
	}
	// tryGetCwd (lib/internal/process/execution.js): getcwd(3) fails once the
	// working directory was removed.
	function tryGetCwd() {
		try {
			return p.cwd();
		} catch (e) {
			return path.dirname(p.execPath);
		}
	}
	p.pid = __go_pid();
	p.execPath = __go_exec_path();
	p.platform = _platform;
	p.arch = '__ARCH__';
	p.version = 'v20.0.0';
	p.versions = { node: '20.0.0' };
	p.argv = [];
	p.execArgv = [];
	// process.exit and process.reallyExit are Node's
	// (lib/internal/process/per_thread.js): exit emits 'exit' once, then
	// reallyExit ends the process, or the worker in a worker thread.
	p._exiting = false;
	p.reallyExit = function reallyExit(code) {
		__go_process_exit(code | 0);
	};
	p.exit = function exit(code) {
		if (arguments.length !== 0) p.exitCode = code;
		if (!p._exiting) {
			p._exiting = true;
			p.emit('exit', p.exitCode || 0);
		}
		p.reallyExit(p.exitCode || 0);
	};
	// process.kill is Node's (lib/internal/process/per_thread.js), over
	// process._kill (Kill in src/node_process_methods.cc), uv_kill.
	var signalNative = globalThis.__go_signal;
	p._kill = function _kill() {
		// The arguments as Int32Value takes them: missing ones are 0, and
		// Node's _kill returns uv_kill's result for them too.
		var pid = arguments[0] | 0;
		var sig = arguments[1] | 0;
		return signalNative('kill', pid, sig);
	};
	p.kill = function kill(pid, sig) {
		var err;

		// eslint-disable-next-line eqeqeq
		if (pid != (pid | 0)) {
			throw new (nodeErrors().codes.ERR_INVALID_ARG_TYPE)('pid', 'number', pid);
		}

		// Preserve null signal
		if (sig === (sig | 0)) {
			err = p._kill(pid, sig);
		} else {
			sig ||= 'SIGTERM';
			var constants = ramuneUtilBridge.nodeConstants().os.signals;
			if (constants[sig]) {
				err = p._kill(pid, constants[sig]);
			} else {
				throw new (nodeErrors().codes.ERR_UNKNOWN_SIGNAL)(sig);
			}
		}

		if (err)
			throw new (nodeErrors().ErrnoException)(err, 'kill');

		return true;
	};
	// process.nextTick(callback[, ...args]) calls callback with args and
	// an undefined this, as Node's does: in the event loop's nextTick
	// queue, which runs before the microtasks (see its queueTick).
	var eventLoop = globalThis.__eventLoop;
	var queueTick = eventLoop.queueTick;
	p.nextTick = function nextTick(callback) {
		if (typeof callback !== 'function') ramuneUtilBridge.requireNode('internal/validators').validateFunction(callback, 'callback');
		var count = arguments.length;
		if (count === 1) {
			queueTick(callback, undefined);
			return;
		}
		var args = new Array(count - 1);
		for (var i = 1; i < count; i++) args[i - 1] = arguments[i];
		queueTick(callback, args);
	};
	// The modules built here keep using it if a script replaces it, as
	// Node's internals do.
	var processNextTick = p.nextTick;
	// Node's lib/internal/process/warning.js, loaded on the first warning.
	function processWarningModule() {
		return ramuneUtilBridge.requireNode('internal/process/warning');
	}
	p.emitWarning = function emitWarning(warning, type, code, ctor) {
		return processWarningModule().emitWarning(warning, type, code, ctor);
	};
	// hrtime reads the same monotonic clock as the event loop. The optional
	// time argument is the tuple of a previous call and the result is the
	// difference. https://nodejs.org/api/process.html#processhrtimetime
	p.hrtime = function hrtime(time) {
		if (time !== undefined && (!Array.isArray(time) || time.length !== 2 || typeof time[0] !== 'number' || typeof time[1] !== 'number')) {
			throw new TypeError('The "time" argument must be an array of two numbers');
		}
		var raw = JSON.parse(__go_hrtime());
		if (time !== undefined) {
			raw[0] -= time[0];
			raw[1] -= time[1];
			if (raw[1] < 0) { raw[0]--; raw[1] += 1e9; }
		}
		return raw;
	};
	p.hrtime.bigint = function hrtimeBigint() {
		var raw = JSON.parse(__go_hrtime());
		return BigInt(raw[0]) * BigInt(1000000000) + BigInt(raw[1]);
	};
	p.memoryUsage = function() { return { rss: 0, heapTotal: 0, heapUsed: 0, external: 0, arrayBuffers: 0 }; };

	// Node's per-thread process methods load on first use: per_thread.js
	// needs util.inspect's format, and loading inspect at Runtime construction
	// would defeat the lazy module graph. Each wrapper has the public function's
	// name and delegates to Node's verbatim implementation once called.
	var processPerThread;
	var processRawMethods;
	var processWrappedMethods;
	function setupProcessMethods() {
		if (processWrappedMethods !== undefined) return processWrappedMethods;
		processPerThread = ramuneUtilBridge.requireNode('internal/process/per_thread');
		processRawMethods = ramuneUtilBridge.requireNode('internal/ramune/process_methods_binding');
		processWrappedMethods = processPerThread.wrapProcessMethods(processRawMethods);
		return processWrappedMethods;
	}
	function processDelegate(name) {
		return function() {
			setupProcessMethods();
			return reflectApply(processWrappedMethods[name], this, arguments);
		};
	}
	function rawProcessDelegate(name) {
		return function() {
			setupProcessMethods();
			return reflectApply(processRawMethods[name], this, arguments);
		};
	}
	for (var processMethodNames = ['cpuUsage', 'threadCpuUsage', 'resourceUsage', 'memoryUsage', 'execve', 'loadEnvFile', '_rawDebug'], processMethodIndex = 0; processMethodIndex < processMethodNames.length; processMethodIndex++) {
		(function(name) {
			p[name] = processDelegate(name);
			objectDefineProperty(p[name], 'name', { __proto__: null, value: name, configurable: true });
		})(processMethodNames[processMethodIndex]);
	}
	p.memoryUsage.rss = rawProcessDelegate('rss');
	p.uptime = rawProcessDelegate('uptime');
	p.availableMemory = rawProcessDelegate('availableMemory');
	p.constrainedMemory = rawProcessDelegate('constrainedMemory');
	var processHrtime = function hrtime(time) {
		setupProcessMethods();
		p.hrtime = processPerThread.hrtime;
		p.hrtime.bigint = processPerThread.hrtimeBigInt;
		return processPerThread.hrtime(time);
	};
	processHrtime.bigint = function hrtimeBigInt() {
		setupProcessMethods();
		p.hrtime = processPerThread.hrtime;
		p.hrtime.bigint = processPerThread.hrtimeBigInt;
		return processPerThread.hrtimeBigInt();
	};
	p.hrtime = processHrtime;
	p.ref = function ref(maybeRefable) {
		setupProcessMethods();
		return processPerThread.ref(maybeRefable);
	};
	p.unref = function unref(maybeRefable) {
		setupProcessMethods();
		return processPerThread.unref(maybeRefable);
	};
	// process.finalization is node's lazy accessor over
	// internal/process/finalization.js.
	var finalizationModule;
	objectDefineProperty(p, 'finalization', {
		__proto__: null,
		get: function() {
			if (finalizationModule === undefined) finalizationModule = ramuneUtilBridge.requireNode('internal/process/finalization').createFinalization();
			return finalizationModule;
		},
		set: function(value) { finalizationModule = value; },
		enumerable: true,
		configurable: true
	});
	p.openStdin = function openStdin() {
		p.stdin.resume();
		return p.stdin;
	};
	// process.abort writes the JavaScript stack as node's abort does, then dies
	// by SIGABRT with the signal's default action. A worker gets node's
	// unavailable operation error.
	if (__go_owns_process_state()) {
		p.abort = function abort() {
			try {
				if (typeof __go_stderr_raw === 'function') __go_stderr_raw(String(new Error().stack || '') + '\n');
			} catch (_) {}
			setupProcessMethods();
			processRawMethods.abort();
		};
	} else {
		p.abort = function unavailableInWorkerAbort() {
			throw new (nodeErrors().codes.ERR_WORKER_UNSUPPORTED_OPERATION)('process.abort()');
		};
		p.abort.disabled = true;
	}
	// node_binding.cc's DLOpen checks --no-addons, which Ramune always
	// behaves as, before it looks at the arguments.
	p.dlopen = function dlopen() {
		var error = new Error('Cannot load native addon because loading addons is disabled.');
		error.code = 'ERR_DLOPEN_DISABLED';
		throw error;
	};
	p._debugEnd = function _debugEnd() {};
	p._startProfilerIdleNotifier = function _startProfilerIdleNotifier() {};
	p._stopProfilerIdleNotifier = function _stopProfilerIdleNotifier() {};
	if (__go_owns_process_state()) {
		p._debugProcess = function _debugProcess(pid) {
			setupProcessMethods();
			return processRawMethods._debugProcess.apply(this, arguments);
		};
	}
	// ppid and title are process object's accessors (node_process_object.cc).
	objectDefineProperty(p, 'ppid', {
		__proto__: null,
		get: function() { setupProcessMethods(); return processRawMethods.getppid(); },
		enumerable: true,
		configurable: true
	});
	objectDefineProperty(p, 'title', {
		__proto__: null,
		get: function() { setupProcessMethods(); return processRawMethods.getTitle(); },
		set: __go_owns_process_state() ? function(value) { setupProcessMethods(); processRawMethods.setTitle(value); } : undefined,
		enumerable: true,
		configurable: true
	});
	// debugPort starts at node's inspector default. The runtime has no
	// inspector, but the setter keeps the C++ setter's range check.
	var debugPortValue = 9229;
	objectDefineProperty(p, 'debugPort', {
		__proto__: null,
		get: function() { return debugPortValue; },
		set: __go_owns_process_state() ? function(value) {
			var port = value | 0;
			if ((port !== 0 && port < 1024) || port > 65535) {
				var error = new RangeError('process.debugPort must be 0 or in range 1024 to 65535');
				error.code = 'ERR_OUT_OF_RANGE';
				throw error;
			}
			debugPortValue = port;
		} : undefined,
		enumerable: true,
		configurable: true
	});
	p.domain = null;
	p._preload_modules = [];
	p._linkedBinding = function _linkedBinding(name) {
		var error = new Error('No such binding was linked: ' + name);
		error.code = 'ERR_INVALID_MODULE';
		throw error;
	};
	objectDefineProperty(p, 'argv0', {
		__proto__: null,
		enumerable: true,
		configurable: false,
		get: function() { setupProcessMethods(); return processRawMethods.argv0(); }
	});
	// features, release and config: node's keys and shapes, with Ramune's
	// facts. tls is true because crypto/tls functionality in this runtime is
	// implemented over Go's TLS stack; there is no OpenSSL or BoringSSL.
	var processFeatures = {
		inspector: false,
		debug: false,
		uv: true,
		ipv6: true,
		tls_alpn: true,
		tls_sni: true,
		tls_ocsp: false,
		tls: true,
		openssl_is_boringssl: false
	};
	// lib/internal/bootstrap/node.js makes these five getters. typescript's
	// getter is installed by the TypeScript setup; Ramune's true value is
	// 'transform'.
	for (var featureGetters = { cached_builtins: false, require_module: true, dtls: false, quic: false, typescript: 'transform' }, featureGetterNames = Object.keys(featureGetters), featureGetterIndex = 0; featureGetterIndex < featureGetterNames.length; featureGetterIndex++) {
		(function(name) {
			objectDefineProperty(processFeatures, name, {
				__proto__: null, get: function() { return featureGetters[name]; }, enumerable: true, configurable: true
			});
		})(featureGetterNames[featureGetterIndex]);
	}
	objectDefineProperty(p, 'features', {
		__proto__: null, enumerable: true, writable: false, configurable: false, value: processFeatures
	});
	var processRelease = {
		name: 'node',
		sourceUrl: 'https://nodejs.org/download/release/v20.0.0/node-v20.0.0.tar.gz',
		headersUrl: 'https://nodejs.org/download/release/v20.0.0/node-v20.0.0-headers.tar.gz'
	};
	for (var processReleaseNames = Object.keys(processRelease), processReleaseIndex = 0; processReleaseIndex < processReleaseNames.length; processReleaseIndex++) {
		(function(name) {
			objectDefineProperty(processRelease, name, {
				__proto__: null, value: processRelease[name], writable: false, enumerable: true, configurable: true
			});
		})(processReleaseNames[processReleaseIndex]);
	}
	objectDefineProperty(p, 'release', {
		__proto__: null, enumerable: true, writable: false, configurable: true, value: processRelease
	});
	function deepFreezeProcessConfig(object) {
		if (object !== null && typeof object === 'object') {
			for (var keys = Object.keys(object), i = 0; i < keys.length; i++) deepFreezeProcessConfig(object[keys[i]]);
		}
		return objectFreeze(object);
	}
	var processArchForConfig = p.arch;
	var processConfig = deepFreezeProcessConfig({
		variables: {
			asan: 0,
			host_arch: processArchForConfig,
			target_arch: processArchForConfig,
			is_debug: 0,
			node_use_dtls: false,
			node_use_quic: false,
			v8_enable_i18n_support: typeof Intl === 'object' && Intl !== null ? 1 : 0
		},
		target_defaults: { default_configuration: 'Release' }
	});
	objectDefineProperty(p, 'config', {
		__proto__: null, enumerable: true, configurable: true, value: processConfig
	});
	p.getBuiltinModule = function getBuiltinModule(id) {
		if (typeof id !== 'string') ramuneUtilBridge.requireNode('internal/validators').validateString(id, 'id');
		var normalized = normalizeRequirableId(id);
		return normalized === undefined ? undefined : builtinModuleExports(normalized);
	};
	// POSIX credential getters. The setters and process-state operations are
	// attached after startup capture by Node's bootstrap switch for this
	// thread's kind (os_node.go).
	if (_platform !== 'win32') {
		function processCredentials() { return ramuneUtilBridge.requireNode('internal/ramune/credentials_binding'); }
		for (var credentialNames = ['getuid', 'geteuid', 'getgid', 'getegid', 'getgroups'], credentialIndex = 0; credentialIndex < credentialNames.length; credentialIndex++) {
			(function(name) {
				p[name] = function() { return processCredentials()[name](); };
				objectDefineProperty(p[name], 'name', { __proto__: null, value: name, configurable: true });
			})(credentialNames[credentialIndex]);
		}
	}

	// process's EventEmitter methods until Node's events module loads. They
	// keep the listeners in EventEmitter's own fields (_events, _eventsCount,
	// _maxListeners) as EventEmitter does, and do what its methods do where
	// that takes no more than those fields: adding the first listener of a
	// type to an emitter without 'newListener' listeners, and emitting an
	// event other than an unheard 'error' to a single listener. Everything
	// else (lists of listeners, whose bookkeeping is the module's own, and
	// the other methods) loads the events module, which makes process the
	// EventEmitter it is in Node, with the listeners added so far, and calls
	// EventEmitter's method. A listener's rejected promise is not captured
	// before then: EventEmitter.captureRejections needs the module.
	var loadedEventEmitter;
	// Signal events (lib/internal/bootstrap/switches/is_main_thread.js): on
	// the main thread, Node starts with lib/internal/process/signal.js's
	// startListeningIfSignal and stopListeningIfSignal as process's first
	// newListener and removeListener listeners, which make process watch a
	// signal while it has listeners of the signal's name. Ramune adds them
	// when the events module loads; until then, the path above adds a
	// type's first listener to a process without newListener listeners, and
	// starts the watch of a signal as startListeningIfSignal would.
	var signalListening = signalNative('mainThread') === true;
	var processSignalModule;
	function processSignals() {
		if (processSignalModule === undefined) processSignalModule = ramuneUtilBridge.requireNode('internal/process/signal');
		return processSignalModule;
	}
	function mayBeSignal(type) {
		return typeof type === 'string' && type.length > 3 && type[0] === 'S' && type[1] === 'I' && type[2] === 'G';
	}
	// The listeners of an event with listener first.
	function listenersWithFirst(listener, existing) {
		if (existing === undefined) return listener;
		if (typeof existing === 'function') return [listener, existing];
		var listeners = [listener];
		for (var i = 0; i < existing.length; i++) listeners[listeners.length] = existing[i];
		return listeners;
	}
	var signalOwnKeys = Reflect.ownKeys;
	function eventEmitterMethod(name, self, args) {
		var EventEmitter = loadedEventEmitter !== undefined ? loadedEventEmitter : nodeEventEmitter();
		return reflectApply(EventEmitter.prototype[name], self, args);
	}
	function startupListenerMethod(name) {
		return function(type, listener) {
			var events = this._events;
			if (loadedEventEmitter === undefined && typeof listener === 'function' && events !== undefined &&
				events.newListener === undefined && events[type] === undefined) {
				if (signalListening && events === p._events && mayBeSignal(type)) {
					processSignals().startListeningIfSignal(type);
				}
				events[type] = listener;
				++this._eventsCount;
				return this;
			}
			return eventEmitterMethod(name, this, arguments);
		};
	}
	function startupDelegatingMethod(name) {
		return function() { return eventEmitterMethod(name, this, arguments); };
	}
	var startupEmitterMethods = {
		setMaxListeners: startupDelegatingMethod('setMaxListeners'),
		getMaxListeners: startupDelegatingMethod('getMaxListeners'),
		emit: function emit(type) {
			var events = this._events;
			var handler = events === undefined ? undefined : events[type];
			if (loadedEventEmitter !== undefined || (handler !== undefined && typeof handler !== 'function') ||
				(type === 'error' && handler === undefined)) {
				return eventEmitterMethod('emit', this, arguments);
			}
			if (handler === undefined) return false;
			var args = new Array(arguments.length - 1);
			for (var i = 1; i < arguments.length; i++) args[i - 1] = arguments[i];
			reflectApply(handler, this, args);
			return true;
		},
		addListener: startupListenerMethod('addListener'),
		on: startupListenerMethod('on'),
		prependListener: startupListenerMethod('prependListener'),
		once: startupDelegatingMethod('once'),
		prependOnceListener: startupDelegatingMethod('prependOnceListener'),
		removeListener: startupDelegatingMethod('removeListener'),
		off: startupDelegatingMethod('off'),
		removeAllListeners: startupDelegatingMethod('removeAllListeners'),
		listeners: startupDelegatingMethod('listeners'),
		rawListeners: startupDelegatingMethod('rawListeners'),
		listenerCount: startupDelegatingMethod('listenerCount'),
		eventNames: startupDelegatingMethod('eventNames')
	};
	objectSetPrototypeOf(processPrototype, startupEmitterMethods);
	// The fields EventEmitter's constructor gives process.
	p._events = { __proto__: null };
	p._eventsCount = 0;
	p._maxListeners = undefined;
	// When the events module loads: as Node's bootstrap does, process's
	// prototype's prototype becomes EventEmitter.prototype and EventEmitter
	// initializes process, which keeps the listeners added until then.
	ramuneUtilBridge.whenNodeModuleLoads('events', function(EventEmitter) {
		loadedEventEmitter = EventEmitter;
		objectSetPrototypeOf(processPrototype, EventEmitter.prototype);
		var events = p._events;
		var eventsCount = p._eventsCount;
		p._events = undefined;
		reflectApply(EventEmitter, p, []);
		if (signalListening) {
			// The signal listeners, first in _events as in Node's.
			var signals = processSignals();
			var hooked = { __proto__: null };
			hooked.newListener = listenersWithFirst(signals.startListeningIfSignal, events.newListener);
			hooked.removeListener = listenersWithFirst(signals.stopListeningIfSignal, events.removeListener);
			if (events.newListener === undefined) eventsCount++;
			if (events.removeListener === undefined) eventsCount++;
			var keys = signalOwnKeys(events);
			for (var k = 0; k < keys.length; k++) {
				if (keys[k] !== 'newListener' && keys[k] !== 'removeListener') hooked[keys[k]] = events[keys[k]];
			}
			events = hooked;
		}
		p._events = events;
		p._eventsCount = eventsCount;
	});

	// Node's EventTarget warns when an event type gets more listeners than
	// the target's maximum, which starts as events.defaultMaxListeners (10
	// until the events module loads and can change it). The warning names
	// the target as Node's EventTarget inspects itself at depth -1.
	globalThis.__webEvents.setNodeListenerLimitHooks({
		defaultMaxListeners: function() {
			return loadedEventEmitter === undefined ? 10 : loadedEventEmitter.defaultMaxListeners;
		},
		limitExceeded: function(target, type, count, max) {
			var warning = new Error('Possible EventTarget memory leak detected. ' + count + ' ' + type + ' listeners ' +
				'added to ' + target.constructor.name + '. MaxListeners is ' + max + '. Use ' +
				'events.setMaxListeners() to increase limit');
			warning.name = 'MaxListenersExceededWarning';
			warning.target = target;
			warning.type = type;
			warning.count = count;
			p.emitWarning(warning);
		}
	});

	// process.exitCode is Node's (lib/internal/bootstrap/node.js): an
	// integer, a string of one, or undefined or null for none.
	var exitCodeValue;
	objectDefineProperty(p, 'exitCode', {
		__proto__: null,
		get: function() { return exitCodeValue; },
		set: function(code) {
			if (code !== null && code !== undefined) {
				var value = code;
				if (!(typeof code === 'string' && code !== '' && Number.isInteger((value = +code)))) {
					ramuneUtilBridge.requireNode('internal/validators').validateInteger(value, 'code');
				}
			}
			exitCodeValue = code;
		},
		enumerable: true,
		configurable: false
	});
	// currentExitCode is Environment::exit_code: process.exitCode as a
	// number, or byDefault when it is not set.
	function currentExitCode(byDefault) {
		return exitCodeValue === undefined || exitCodeValue === null ? byDefault : +exitCodeValue | 0;
	}

	// --- Exceptions nothing handled (lib/internal/process/execution.js and
	// lib/internal/process/promises.js) ---
	//
	// An exception no listener of the web's error event canceled, and a
	// rejection none of unhandledrejection canceled, reach onUncaught. As in
	// Node, process's unhandledRejection listeners get a rejection first;
	// then uncaughtExceptionMonitor and uncaughtException listeners get the
	// exception, or the rejection (an UnhandledPromiseRejection error when
	// its reason is not an error). If none handles it, a program (see
	// ramuneUtil.program) ends: 'exit' is emitted with 1 and programEnd
	// ends it. Anything else gets the web's report on the console.
	var webEvents = globalThis.__webEvents;
	var captureFunction = null;
	var programEnd = null;
	var programStopped = null;
	var programInWorker = false;
	var programEnded = false;
	var objectHasOwnProperty = Object.prototype.hasOwnProperty;
	var functionToString = Function.prototype.toString;

	// isErrorLike is Node's: an object with an own stack property, as every
	// error has in V8. An error whose stack its engine keeps elsewhere
	// (Ekuma's is an accessor of Error.prototype) is error-like too.
	var errorIsError = typeof Error.isError === 'function' ? Error.isError : null;
	function isErrorLike(value) {
		if (typeof value !== 'object' || value === null) return false;
		return reflectApply(objectHasOwnProperty, value, ['stack']) || (errorIsError !== null && errorIsError(value));
	}
	// noSideEffectsToString, roughly V8's Object::NoSideEffectsToString.
	function noSideEffectsToString(value) {
		if (typeof value === 'symbol') return reflectApply(Symbol.prototype.toString, value, []);
		if (typeof value === 'function') {
			try { return reflectApply(functionToString, value, []); } catch (_) { return 'function'; }
		}
		if (typeof value !== 'object' || value === null) return '' + value;
		var name = 'Object';
		try {
			var proto = Object.getPrototypeOf(value);
			var constructorDescriptor = proto === null ? undefined : Object.getOwnPropertyDescriptor(proto, 'constructor');
			var constructor = constructorDescriptor === undefined ? undefined : constructorDescriptor.value;
			var nameDescriptor = typeof constructor === 'function' ? Object.getOwnPropertyDescriptor(constructor, 'name') : undefined;
			if (nameDescriptor !== undefined && typeof nameDescriptor.value === 'string' && nameDescriptor.value !== '') name = nameDescriptor.value;
		} catch (_) {}
		return '#<' + name + '>';
	}
	function UnhandledPromiseRejection(reason) {
		var error = new Error('This error originated either by throwing inside of an async function without a catch block, ' +
			'or by rejecting a promise which was not handled with .catch(). The promise rejected with the reason "' +
			noSideEffectsToString(reason) + '".');
		error.code = 'ERR_UNHANDLED_REJECTION';
		error.name = 'UnhandledPromiseRejection';
		return error;
	}

	// endProgram ends the program after error, with code; nothing more is
	// reported once it ended.
	function endProgram(error, fromPromise, code) {
		programEnded = true;
		programEnd(error, fromPromise, code);
		return true;
	}
	// uncaughtEnd ends the program after error, which nothing handled:
	// unless process is exiting already, exit is emitted with 1, and the
	// exit code is process.exitCode, which a listener of exit may change.
	function uncaughtEnd(error, fromPromise) {
		try {
			if (!p._exiting) {
				p._exiting = true;
				p.exitCode = 1;
				p.emit('exit', 1);
			}
		} catch (_) {}
		return endProgram(error, fromPromise, currentExitCode(1));
	}
	// listenerThrew handles an exception thrown by a listener of
	// unhandledRejection, uncaughtExceptionMonitor or uncaughtException. A
	// program on the main thread ends with 7, without exit, as Node's
	// process does when its handler of uncaught exceptions throws; in a
	// worker, the exception is uncaught in place of the first, as in Node's
	// workerOnGlobalUncaughtException. Anything else reports it.
	function listenerThrew(thrown) {
		if (programEnd === null) {
			if (typeof console !== 'undefined' && console.error) console.error('Uncaught', thrown);
			return true;
		}
		if (programInWorker) return uncaughtEnd(thrown, false);
		return endProgram(thrown, false, 7);
	}
	function onUncaught(error, fromPromise, promise) {
		if (programEnded || (programStopped !== null && programStopped())) return true;
		var reported = error;
		if (fromPromise) {
			try {
				if (p.emit('unhandledRejection', error, promise)) return true;
			} catch (thrown) {
				return listenerThrew(thrown);
			}
			if (!isErrorLike(error)) reported = UnhandledPromiseRejection(error);
		}
		var type = fromPromise ? 'unhandledRejection' : 'uncaughtException';
		try {
			p.emit('uncaughtExceptionMonitor', reported, type);
			if (captureFunction !== null) {
				captureFunction(reported);
				return true;
			}
			if (p.emit('uncaughtException', reported, type)) return true;
		} catch (thrown) {
			return listenerThrew(thrown);
		}
		if (programEnd === null) return false;
		return uncaughtEnd(reported, fromPromise);
	}
	webEvents.setUncaughtHook(onUncaught);

	p.setUncaughtExceptionCaptureCallback = function setUncaughtExceptionCaptureCallback(fn) {
		if (fn === null) {
			captureFunction = null;
			return;
		}
		ramuneUtilBridge.requireNode('internal/validators').validateFunction(fn, 'fn');
		if (captureFunction !== null) {
			var ERR_UNCAUGHT_EXCEPTION_CAPTURE_ALREADY_SET = ramuneUtilBridge.requireNode('internal/errors').codes.ERR_UNCAUGHT_EXCEPTION_CAPTURE_ALREADY_SET;
			throw new ERR_UNCAUGHT_EXCEPTION_CAPTURE_ALREADY_SET();
		}
		captureFunction = fn;
	};
	p.hasUncaughtExceptionCaptureCallback = function hasUncaughtExceptionCaptureCallback() {
		return captureFunction !== null;
	};

	// --- navigator ---
	// Node's navigator and Navigator (nodelib/internal/navigator.js), as
	// Node's setupNavigator defines them: navigator is a replaceable lazy
	// attribute without a setter, Navigator a lazily exposed interface.
	// Ramune: the Web Locks standard exposes the LockManager and Lock
	// interfaces on the global object, which Node does not; they are Node's
	// classes (nodelib/internal/locks.js).
	function getNavigator() { return nodeModule('internal/navigator').navigator; }
	objectDefineProperty(getNavigator, 'name', { __proto__: null, value: 'get navigator' });
	objectDefineProperty(globalThis, 'navigator', {
		__proto__: null, get: getNavigator, set: undefined, enumerable: true, configurable: true
	});
	exposeLazyInterface('Navigator', 'internal/navigator');
	exposeLazyInterface('LockManager', 'internal/locks');
	exposeLazyInterface('Lock', 'internal/locks');
	// exposeLazyInterface defines name on the global object as the interface
	// object that the Node module id exports, which loads on first use.
	function exposeLazyInterface(name, id) {
		exposeLazyProperty(globalThis, name, id, false);
	}
	// exposeLazyProperty defines name on target as the export name of the
	// Node module id. Node's lazily exposed interfaces are V8 lazy data
	// properties, which JavaScript cannot make: as defineLazyProperties in
	// inspect_lazy.js, the property is an accessor that becomes the data
	// property it stands for when it is first read or written, or when its
	// module loads for another reason (navigator.locks, worker_threads.locks).
	function exposeLazyProperty(target, name, id, enumerable) {
		function dataProperty(value) {
			objectDefineProperty(target, name, { __proto__: null, value: value, writable: true, enumerable: enumerable, configurable: true });
		}
		function get() {
			var value = nodeModule(id)[name];
			dataProperty(value);
			return value;
		}
		function set(value) {
			if (this === target) {
				dataProperty(value);
			} else if ((typeof this === 'object' && this !== null) || typeof this === 'function') {
				objectDefineProperty(this, name, { __proto__: null, value: value, writable: true, enumerable: true, configurable: true });
			}
		}
		objectDefineProperty(get, 'name', { __proto__: null, value: 'get ' + name });
		objectDefineProperty(set, 'name', { __proto__: null, value: 'set ' + name });
		objectDefineProperty(target, name, { __proto__: null, get: get, set: set, enumerable: enumerable, configurable: true });
		ramuneUtilBridge.whenNodeModuleLoads(id, function(exports) {
			var descriptor = reflectGetOwnPropertyDescriptor(target, name);
			if (descriptor !== undefined && objectHasOwn(descriptor, 'get') && descriptor.get === get) dataProperty(exports[name]);
		});
	}

	// --- console ---
	// Node's console has, after the operations console_runtime.js defines
	// and in this order, the Console class of
	// lib/internal/console/constructor.js (nodelib), loaded on first use,
	// and V8's profile, profileEnd, timeStamp, context and createTask
	// (src/builtins/builtins-console.cc). console_runtime.js defines the
	// first three, as the global console of every runtime has them.
	var nodeConsole = globalThis.console;
	var consoleExtras = ['profile', 'profileEnd', 'timeStamp'];
	var consoleExtraDescriptors = [];
	for (var ci = 0; ci < consoleExtras.length; ci++) {
		consoleExtraDescriptors[ci] = reflectGetOwnPropertyDescriptor(nodeConsole, consoleExtras[ci]);
		delete nodeConsole[consoleExtras[ci]];
	}
	exposeLazyProperty(nodeConsole, 'Console', 'internal/console/constructor', true);
	for (ci = 0; ci < consoleExtras.length; ci++) {
		if (consoleExtraDescriptors[ci] !== undefined) objectDefineProperty(nodeConsole, consoleExtras[ci], consoleExtraDescriptors[ci]);
	}
	(function() {
		var stringConstructor = String;
		var parseIntFunction = parseInt;
		var parseFloatFunction = parseFloat;
		var errorConstructor = Error;
		var typeErrorConstructor = TypeError;
		var objectPrototype = Object.prototype;
		var tasks = new WeakSet();
		var weakSetAdd = uncurryThis(WeakSet.prototype.add);
		var weakSetHas = uncurryThis(WeakSet.prototype.has);
		// ToString, which V8's console methods apply to a label.
		function toLabel(args) {
			if (args.length === 0) return;
			if (typeof args[0] === 'symbol') throw new typeErrorConstructor('Cannot convert a Symbol value to a string');
			stringConstructor(args[0]);
		}
		// The conversions of V8's Formatter (builtins-console.cc) for the
		// format string args[index]: %s converts its argument with String,
		// whose result may hold more conversions, %d and %i with parseInt,
		// %f with parseFloat; %c, %o, %O and %_ take an argument as it is.
		function format(args, index) {
			if (args.length < index + 2 || typeof args[index] !== 'string') return;
			var state = { __proto__: null, text: args[index], offset: 0, outer: null };
			index++;
			while (state !== null && index < args.length) {
				state.offset = stringIndexOf(state.text, '%', state.offset);
				if (state.offset < 0 || state.offset === state.text.length - 1) {
					state = state.outer;
					continue;
				}
				var current = args[index];
				var specifier = state.text[state.offset + 1];
				var inner = null;
				if (specifier === 'd' || specifier === 'i') {
					if (typeof current !== 'symbol') parseIntFunction(current, 10);
				} else if (specifier === 'f') {
					if (typeof current !== 'symbol') parseFloatFunction(current, 10);
				} else if (specifier === 's') {
					inner = { __proto__: null, text: stringConstructor(current), offset: 0, outer: state };
				} else if (specifier === '%') {
					state.offset += 2;
					continue;
				} else if (specifier !== 'c' && specifier !== 'o' && specifier !== 'O' && specifier !== '_') {
					state.offset++;
					continue;
				}
				index++;
				state.offset += 2;
				if (inner !== null) state = inner;
			}
		}
		function run() {
			if (!weakSetHas(tasks, this)) throw new errorConstructor("'run' called with illegal receiver.");
			var f = arguments[0];
			if (typeof f !== 'function') throw new errorConstructor('First argument must be a function.');
			return reflectApply(f, undefined, []);
		}
		var methods = {
			// console.context(name): an object whose prototype is an empty
			// object, with V8's console methods. They report to the
			// inspector, which the runtime does not have, so they only convert
			// their arguments as V8's do.
			context(name) {
				toLabel(arguments);
				return {
					__proto__: objectCreate(objectPrototype),
					dir(value) {},
					dirXml(value) {},
					table(value) {},
					groupEnd(value) {},
					clear(value) {},
					count(label) { toLabel(arguments); },
					countReset(label) { toLabel(arguments); },
					profile(label) { toLabel(arguments); },
					profileEnd(label) { toLabel(arguments); },
					debug(data) { format(arguments, 0); },
					error(data) { format(arguments, 0); },
					info(data) { format(arguments, 0); },
					log(data) { format(arguments, 0); },
					warn(data) { format(arguments, 0); },
					trace(data) { format(arguments, 0); },
					group(data) { format(arguments, 0); },
					groupCollapsed(data) { format(arguments, 0); },
					assert(condition) { format(arguments, 1); },
					time(label) { toLabel(arguments); },
					timeLog(label) { toLabel(arguments); },
					timeEnd(label) { toLabel(arguments); },
					timeStamp(label) { toLabel(arguments); },
				};
			},
			// console.createTask(name): a task whose run(f) calls f. V8 tags
			// the asynchronous stack traces of what f starts with the task,
			// for the inspector.
			createTask() {
				var name = arguments[0];
				if (typeof name !== 'string' || name.length === 0) throw new errorConstructor('First argument must be a non-empty string.');
				var task = { run: run };
				weakSetAdd(tasks, task);
				return task;
			},
		};
		objectDefineProperty(nodeConsole, 'context', { __proto__: null, value: methods.context, writable: true, enumerable: true, configurable: true });
		objectDefineProperty(nodeConsole, 'createTask', { __proto__: null, value: methods.createTask, writable: true, enumerable: true, configurable: true });
	})();

	// Node prints warnings to stderr unless NODE_NO_WARNINGS is 1 (or
	// --no-warnings is given, a flag the runtime does not have).
	if (p.env.NODE_NO_WARNINGS !== '1') {
		p.on('warning', function onWarning(warning) {
			return processWarningModule().onWarning(warning);
		});
	}

	// process.stdin, process.stdout and process.stderr are made when first
	// read, as Node's are (lib/internal/bootstrap/switches/is_main_thread.js),
	// so Node's streams load only then. stdout and stderr write each chunk to
	// the runtime's output at once, as Node's do for files and terminals.
	// stdin is a Readable that produces no data: the runtime does not read
	// its input.
	// stdioStreams holds the streams once made, and stdioGetters the
	// getters of process.stdout and process.stderr (see console output
	// below).
	var stdioStreams = { __proto__: null };
	var stdioGetters = { __proto__: null };
	function defineStdio(name, make) {
		var stream;
		objectDefineProperty(p, name, {
			__proto__: null,
			configurable: true,
			enumerable: true,
			get: function() {
				if (stream === undefined) {
					stream = make();
					stdioStreams[name] = stream;
				}
				return stream;
			}
		});
		stdioGetters[name] = reflectGetOwnPropertyDescriptor(p, name).get;
	}
	// Node's stdio streams are never closed: destroy() ends the stream and
	// leaves the file descriptor open (dummyDestroy in Node's
	// is_main_thread.js).
	function stdioDestroy(err, cb) {
		cb(err);
		this._undestroy();
		if (!this._writableState.emitClose) {
			var self = this;
			p.nextTick(function() { self.emit('close'); });
		}
	}
	function makeStdioWriteStream(fd, write) {
		var stream = new (nodeStream().Writable)({
			decodeStrings: false,
			write: function(chunk, encoding, cb) {
				if (typeof chunk === 'string' && encoding !== 'utf8' && encoding !== 'utf-8') chunk = nodeBufferClass().from(chunk, encoding);
				write(chunk);
				cb();
			}
		});
		stream.fd = fd;
		stream._isStdio = true;
		stream.destroySoon = stream.destroy;
		stream._destroy = stdioDestroy;
		// A terminal only when the runtime's output goes to one: output
		// that WithStdout or WithStderr captures, or a worker's, is not.
		var ttyFd = __go_stdio_tty(fd);
		if (ttyFd >= 0) {
			var size;
			try { size = JSON.parse(__go_tty_getsize(ttyFd)); } catch (e) { size = { columns: 80, rows: 24 }; }
			stream._type = 'tty';
			stream.isTTY = true;
			stream.columns = size.columns;
			stream.rows = size.rows;
			stream.getWindowSize = function() { return [this.columns, this.rows]; };
			stream.getColorDepth = function getColorDepth() {
				var tty = ramuneUtilBridge.requireNode('internal/tty');
				return reflectApply(tty.getColorDepth, null, arguments);
			};
			stream.hasColors = function hasColors(count, env) {
				return ramuneUtilBridge.requireNode('internal/tty').hasColors(count, env);
			};
		} else {
			stream._type = 'fs';
		}
		return stream;
	}
	defineStdio('stdout', function() { return makeStdioWriteStream(1, __go_stdout_raw); });
	defineStdio('stderr', function() { return makeStdioWriteStream(2, __go_stderr_raw); });

	// --- console output ---
	// Node's global console writes to the process.stdout and process.stderr
	// it finds when it first writes, or to the streams console._stdout and
	// console._stderr are set to (kBindStreamsLazy of
	// lib/internal/console/constructor.js), and unless console._ignoreErrors
	// is false keeps the errors of a write to itself, giving the stream
	// console._stdoutErrorHandler or console._stderrErrorHandler as the
	// write's callback (kWriteToConsole). Node makes process.stdout when the
	// console first writes. Here a console bound to the runtime's own stdio
	// stream writes straight to the runtime's output until the stream is made
	// (making it takes milliseconds), which only a script that changes the
	// stream's prototypes can tell apart.
	var stdioStreamBinding = {};
	var consoleStreams = { __proto__: null, stdout: undefined, stderr: undefined };
	function consoleStream(which) {
		var stream = consoleStreams[which];
		if (!stream) {
			var descriptor = reflectGetOwnPropertyDescriptor(p, which);
			stream = descriptor !== undefined && descriptor.get === stdioGetters[which] ? stdioStreamBinding : p[which];
			consoleStreams[which] = stream;
		}
		return stream === stdioStreamBinding ? stdioStreams[which] : stream;
	}
	function consoleNoop() {}
	function consoleWriteErrorHandler(which) {
		return function(err) {
			var stream = consoleStream(which);
			if (err !== null && !stream._writableState.errorEmitted) {
				if (stream.listenerCount('error') === 0) stream.once('error', consoleNoop);
			}
		};
	}
	function consoleWrite(which, string) {
		var ignoreErrors = nodeConsole._ignoreErrors;
		var stream = consoleStream(which);
		var errorHandler = which === 'stdout' ? nodeConsole._stdoutErrorHandler : nodeConsole._stderrErrorHandler;
		if (stream === undefined && consoleStreams[which] === stdioStreamBinding) return false;
		if (ignoreErrors === false) {
			stream.write(string);
			return true;
		}
		try {
			if (stream.listenerCount('error') === 0) stream.once('error', consoleNoop);
			stream.write(string, errorHandler);
		} catch (e) {
			if (nodeErrors().isStackOverflowError(e)) throw e;
		} finally {
			stream.removeListener('error', consoleNoop);
		}
		return true;
	}
	function consoleStreamProperty(which) {
		return {
			__proto__: null,
			enumerable: false,
			configurable: true,
			get() {
				var stream = consoleStream(which);
				if (stream === undefined && consoleStreams[which] === stdioStreamBinding) stream = reflectApply(stdioGetters[which], p, []);
				return stream;
			},
			set(value) { consoleStreams[which] = value; },
		};
	}
	// console.clear clears a terminal through the console's stdout, unless
	// TERM is dumb, as Node's does (cursorTo and clearScreenDown of
	// lib/internal/readline/callbacks.js).
	function consoleClear() {
		var stream = consoleStream('stdout');
		if (stream === undefined && consoleStreams.stdout === stdioStreamBinding) {
			if (__go_stdio_tty(1) < 0) return;
			stream = reflectApply(stdioGetters.stdout, p, []);
		}
		if (stream.isTTY && p.env.TERM !== 'dumb') {
			stream.write('\u001b[1;1H');
			stream.write('\u001b[0J');
		}
	}
	function consoleDataProperty(value) {
		return { __proto__: null, value: value, writable: true, enumerable: false, configurable: true };
	}
	// In the order of Node's (kBindProperties, then kBindStreamsLazy). Its
	// _times, the timers' start times, is not here: the console's timers
	// are the Console Standard's (console_runtime.js).
	objectDefineProperty(nodeConsole, '_stdoutErrorHandler', consoleDataProperty(consoleWriteErrorHandler('stdout')));
	objectDefineProperty(nodeConsole, '_stderrErrorHandler', consoleDataProperty(consoleWriteErrorHandler('stderr')));
	objectDefineProperty(nodeConsole, '_ignoreErrors', consoleDataProperty(true));
	objectDefineProperty(nodeConsole, '_stdout', consoleStreamProperty('stdout'));
	objectDefineProperty(nodeConsole, '_stderr', consoleStreamProperty('stderr'));
	// The console publishes its calls to the diagnostics channels
	// console.log, console.info, console.debug, console.warn and
	// console.error, which have no subscribers before diagnostics_channel
	// loads.
	var consoleChannels = null;
	function consolePublish(name, args) {
		if (consoleChannels === null) return;
		var channel = consoleChannels[name];
		if (channel.hasSubscribers) channel.publish(args);
	}
	ramuneUtilBridge.whenNodeModuleLoads('diagnostics_channel', function(exports) {
		consoleChannels = {
			__proto__: null,
			log: exports.channel('console.log'),
			info: exports.channel('console.info'),
			debug: exports.channel('console.debug'),
			warn: exports.channel('console.warn'),
			error: exports.channel('console.error'),
		};
	});
	// stdioColorFacts is what Node's color decisions read of process's stream
	// which ('stdout' or 'stderr') before the stream is made: the terminal
	// facts it will have. Making it would load the stream and inspect
	// modules only to answer whether a number is yellow.
	function stdioColorFacts(which) {
		return {
			__proto__: null,
			isTTY: __go_stdio_tty(which === 'stderr' ? 2 : 1) >= 0,
			getColorDepth: function getColorDepth() {
				var tty = ramuneUtilBridge.requireNode('internal/tty');
				return reflectApply(tty.getColorDepth, null, arguments);
			}
		};
	}
	// stdioColorStream is the stream which of process that Node's color
	// decisions read (process.stderr in internal/util/colors.js's refresh):
	// the stream once made, or the value a script gave the property, and
	// until then its color facts.
	function stdioColorStream(which) {
		var descriptor = reflectGetOwnPropertyDescriptor(p, which);
		if (descriptor === undefined || descriptor.get !== stdioGetters[which]) return p[which];
		var stream = stdioStreams[which];
		return stream !== undefined ? stream : stdioColorFacts(which);
	}
	ramuneUtilBridge.provideNodeModule('internal/ramune/stdio_colors', function() {
		return {
			__proto__: null,
			stdout: function() { return stdioColorStream('stdout'); },
			stderr: function() { return stdioColorStream('stderr'); }
		};
	});
	// The global console's color decision is Node's shouldColorize of the
	// stream it writes to. Once the stdio stream exists that is the object the
	// console uses; before then its color facts are enough.
	function consoleShouldColorize(which) {
		var stream = consoleStream(which);
		if (stream === undefined && consoleStreams[which] === stdioStreamBinding) stream = stdioColorFacts(which);
		return ramuneUtilBridge.requireNode('internal/util/colors').shouldColorize(stream);
	}
	// FORCE_COLOR's warning is a side effect even when nothing in the output
	// is inspected. Check it cheaply first, so strings do not load the color
	// modules in the ordinary case; shouldColorize makes the warning itself.
	function consoleFormattingWarning() {
		var force = safeGetenv('FORCE_COLOR');
		if (force !== '' && force !== '1' && force !== 'true' && force !== '2' && force !== '3') return;
		if (!safeGetenv('NO_COLOR') && !safeGetenv('NODE_DISABLE_COLORS')) return;
		ramuneUtilBridge.requireNode('internal/util/colors').shouldColorize(undefined);
	}
	ramuneUtilBridge.setConsoleSinks(consoleWrite, consolePublish, consoleClear, consoleShouldColorize, consoleFormattingWarning);

	// --- Read handles: process.stdin and tty.ReadStream ---
	// A read handle reads a file descriptor as libuv's stream handles do
	// (stdio_read.go): readStart and readStop, ref and unref, close, and
	// for a terminal setRawMode (uv_tty_set_mode). Its stream, a Socket,
	// is a Duplex that reads as Node's net.Socket does over a pipe or a
	// TTY handle (lib/net.js, and onStreamRead in
	// lib/internal/stream_base_commons.js); Ramune has no Node net.Socket
	// for it to be one.
	// captureStartupGlobals takes __go_stdio off the global object
	// (inspect_shims.js).
	var stdioNative = __go_stdio;
	var kUVEOF = -4095;
	var readHandleStreams = new Map();
	var readHandleStreamGet = uncurryThis(Map.prototype.get);
	var readHandleStreamSet = uncurryThis(Map.prototype.set);
	var readHandleStreamDelete = uncurryThis(Map.prototype.delete);
	stdioNative('onRead', function onRead(id, nread, data) {
		var stream = readHandleStreamGet(readHandleStreams, id);
		if (stream !== undefined) onHandleRead(stream, nread, data);
	});
	function nodeErrors() {
		return ramuneUtilBridge.requireNode('internal/errors');
	}
	// The web platform's objects throw Node's own errors where Node's
	// JavaScript throws them (nodeErrorOr in weburl_bindings.go).
	objectDefineProperty(globalThis.__ramuneWebInternal, 'nodeError', {
		__proto__: null,
		value: function nodeError(code, args) {
			return reflectConstruct(nodeErrors().codes[code], args);
		},
		writable: false, enumerable: false, configurable: false
	});
	function errnoException(err, syscall) {
		return new (nodeErrors().ErrnoException)(err, syscall);
	}
	// ReadHandle is the handle object, as Node's Pipe and TTY are.
	function ReadHandle(id, fd) {
		this.id = id;
		this.fd = fd;
		this.reading = false;
	}
	ReadHandle.prototype.readStart = function() { return stdioNative('readStart', this.id); };
	ReadHandle.prototype.readStop = function() { return stdioNative('readStop', this.id); };
	ReadHandle.prototype.ref = function() { stdioNative('ref', this.id, true); };
	ReadHandle.prototype.unref = function() { stdioNative('ref', this.id, false); };
	ReadHandle.prototype.hasRef = function() { return stdioNative('hasRef', this.id); };
	ReadHandle.prototype.setRawMode = function(mode) { return stdioNative('setMode', this.id, mode); };
	ReadHandle.prototype.close = function() {
		readHandleStreamDelete(readHandleStreams, this.id);
		stdioNative('close', this.id);
	};
	// openReadHandle opens a handle that reads fd: a terminal's for tty, as
	// uv_tty_init makes one. It returns the handle, or libuv's error code.
	function openReadHandle(fd, tty) {
		var id = stdioNative('open', fd, tty === true);
		if (id < 0) return id;
		return new ReadHandle(id, fd);
	}

	// onHandleRead is onStreamRead: a chunk goes to the stream, and a chunk
	// the stream cannot take stops the handle; the end of the file ends
	// the stream, and an error destroys it.
	function onHandleRead(stream, nread, data) {
		var handle = stream._handle;
		if (nread > 0 && !stream.destroyed) {
			if (!stream.push(bufferFromUint8(data))) {
				handle.reading = false;
				if (!stream.destroyed) {
					var err = handle.readStop();
					if (err) stream.destroy(errnoException(err, 'read'));
				}
			}
			return;
		}
		if (nread === 0 || stream.destroyed) return;
		if (nread !== kUVEOF) {
			stream.destroy(errnoException(nread, 'read'));
			return;
		}
		// Push a null to signal the end of data.
		stream.push(null);
		stream.read(0);
	}

	// Socket(options) is the stream of options.handle as Node's net.Socket
	// makes it (lib/net.js): a Duplex that reads the handle once something
	// reads the stream (manualStart), and emits 'close' once the handle has
	// closed. Ramune's net.Socket is not Node's, so the stream of a handle
	// is a Socket of its own.
	var socketPrototypeReady = false;
	function setUpSocketPrototypes() {
		if (socketPrototypeReady) return;
		socketPrototypeReady = true;
		var Duplex = nodeStream().Duplex;
		objectSetPrototypeOf(Socket.prototype, Duplex.prototype);
		objectSetPrototypeOf(Socket, Duplex);
		objectSetPrototypeOf(TTYReadStream.prototype, Socket.prototype);
		objectSetPrototypeOf(TTYReadStream, Socket);
	}
	function Socket(options) {
		setUpSocketPrototypes();
		if (!(this instanceof Socket)) return new Socket(options);
		this.connecting = false;
		this._hadError = false;
		this._handle = null;
		this._parent = null;
		this._host = null;
		options = objectAssign({}, options);
		// Default to *not* allowing half open sockets.
		options.allowHalfOpen = Boolean(options.allowHalfOpen);
		// For backwards compat do not emit close on destroy.
		options.emitClose = false;
		options.autoDestroy = true;
		// Handle strings directly.
		options.decodeStrings = false;
		nodeStream().Duplex.call(this, options);
		this._handle = options.handle;
		readHandleStreamSet(readHandleStreams, options.handle.id, this);
		this.on('end', onReadableStreamEnd);
	}
	function onReadableStreamEnd() {
		if (!this.allowHalfOpen) {
			this.write = writeAfterFIN;
		}
	}
	function writeAfterFIN(chunk, encoding, cb) {
		if (typeof encoding === 'function') {
			cb = encoding;
			encoding = null;
		}
		var er = new (nodeErrors().codes.ERR_STREAM_WRITE_AFTER_END)();
		if (typeof cb === 'function') {
			p.nextTick(cb, er);
		}
		this.destroy(er);
		return false;
	}
	// tryReadStart starts the handle; _read starts it until the stream has
	// enough (lib/net.js).
	function tryReadStart(socket) {
		socket._handle.reading = true;
		var err = socket._handle.readStart();
		if (err) socket.destroy(errnoException(err, 'read'));
	}
	Socket.prototype._read = function(n) {
		if (this._handle && !this._handle.reading) tryReadStart(this);
	};
	Socket.prototype._destroy = function(exception, cb) {
		this.connecting = false;
		var handle = this._handle;
		if (handle) {
			var isException = exception ? true : false;
			var socket = this;
			handle.reading = false;
			handle.close();
			// libuv runs a handle's close callback in the event loop's
			// close phase.
			__nodeTimers.setImmediate(function() {
				socket.emit('close', isException);
			});
			this._handle = null;
			cb(exception);
		} else {
			cb(exception);
			var self = this;
			p.nextTick(function() { self.emit('close'); });
		}
	};
	Socket.prototype.ref = function() {
		if (this._handle) this._handle.ref();
		return this;
	};
	Socket.prototype.unref = function() {
		if (this._handle) this._handle.unref();
		return this;
	};

	// tty.ReadStream (lib/tty.js): the stream of a terminal's handle.
	function TTYReadStream(fd, options) {
		setUpSocketPrototypes();
		if (!(this instanceof TTYReadStream)) return new TTYReadStream(fd, options);
		if (fd >> 0 !== fd || fd < 0) throw new (nodeErrors().codes.ERR_INVALID_FD)(fd);
		var handle = openReadHandle(fd, true);
		if (typeof handle === 'number') {
			var util = ramuneUtilBridge.requireNode('internal/util');
			throw new (nodeErrors().codes.ERR_TTY_INIT_FAILED)({
				errno: handle,
				code: util.getSystemErrorName(handle),
				message: util.getSystemErrorMessage(handle),
				syscall: 'uv_tty_init'
			});
		}
		Socket.call(this, objectAssign({ readableHighWaterMark: 0, handle: handle, manualStart: true }, options));
		this.isRaw = false;
		this.rawMode = false;
		this.isTTY = true;
	}
	objectDefineProperty(TTYReadStream, 'name', { __proto__: null, value: 'ReadStream', configurable: true });
	// The modes of uv_tty_set_mode.
	var UV_TTY_MODE_NORMAL = 0;
	var UV_TTY_MODE_IO = 2;
	var UV_TTY_MODE_RAW_VT = 3;
	TTYReadStream.prototype.setRawMode = function(mode) {
		var rawMode;
		if (mode === 'io' || mode === 'raw') {
			rawMode = mode;
		} else if (typeof mode === 'string') {
			throw new (nodeErrors().codes.ERR_INVALID_ARG_VALUE)('mode', mode, "must be true, false, 'raw', or 'io'");
		} else {
			rawMode = mode ? 'raw' : false;
		}
		var ttyMode = UV_TTY_MODE_NORMAL;
		if (rawMode === 'io') {
			ttyMode = UV_TTY_MODE_IO;
		} else if (rawMode === 'raw') {
			ttyMode = UV_TTY_MODE_RAW_VT;
		}
		var err = this._handle ? this._handle.setRawMode(ttyMode) : undefined;
		if (err) {
			this.emit('error', errnoException(err, 'setRawMode'));
			return this;
		}
		this.isRaw = rawMode !== false;
		this.rawMode = rawMode;
		return this;
	};
	// tty.isatty (lib/tty.js).
	var numberIsInteger = Number.isInteger;
	function ttyIsatty(fd) {
		return numberIsInteger(fd) && fd >= 0 && fd <= 2147483647 && __go_tty_isatty(fd);
	}

	// process.stdin, as Node's getStdin makes it
	// (lib/internal/bootstrap/switches/is_main_thread.js): a terminal's
	// tty.ReadStream, an fs.ReadStream of a file, the Socket of a pipe or
	// socket, and otherwise a stream that has ended. A worker's has ended,
	// as Node's has without the Worker's stdin option.
	var handleTypes = ['TCP', 'TTY', 'UDP', 'FILE', 'PIPE', 'UNKNOWN'];
	defineStdio('stdin', function() {
		var fd = stdioNative('stdinFd');
		var stdin;
		var type = programInWorker ? 'UNKNOWN' : handleTypes[stdioNative('guess', fd)];
		if (type === 'FILE' && !nodeFsPorted) type = 'PIPE';
		switch (type) {
		case 'TTY':
			stdin = new TTYReadStream(fd);
			break;
		case 'FILE':
			stdin = new (builtinModuleExports('fs').ReadStream)(null, { fd: fd, autoClose: false });
			break;
		case 'PIPE':
		case 'TCP':
			// net.Socket({ fd }) opens the descriptor's handle, and throws
			// what the open fails with.
			var handle = openReadHandle(fd, false);
			if (typeof handle === 'number') throw errnoException(handle, 'open');
			stdin = new Socket({ handle: handle, readable: true, writable: false, manualStart: true });
			// Make sure the stdin can't be .end()-ed.
			stdin._writableState.ended = true;
			break;
		default:
			stdin = new (nodeStream().Readable)({ read: function() {} });
			stdin.push(null);
		}

		// For supporting legacy API we put the FD here.
		stdin.fd = fd;

		// If the user calls stdin.pause(), then we need to stop reading
		// once the stream implementation does so (one nextTick later),
		// so that the process can close down.
		stdin.on('pause', function() {
			p.nextTick(onpause);
		});
		function onpause() {
			if (!stdin._handle) return;
			if (stdin._handle.reading && !stdin.readableFlowing) {
				stdin._readableState.reading = false;
				stdin._handle.reading = false;
				stdin._handle.readStop();
			}
		}
		return stdin;
	});

	// --- url (Node.js module) ---

	// The url module itself is Node's lib/url.js on the lazy internal-module
	// graph. This section keeps the module loader's file URL helpers and the
	// parts of lib/internal/url.js they share. filePathToURL and
	// fileURLToFilePath are those helpers for the platform's paths.
	var fileURLConstructor = URL;
	var stringCharCodeAt = uncurryThis(String.prototype.charCodeAt);
	var stringCodePointAt = uncurryThis(String.prototype.codePointAt);
	var stringIncludes = uncurryThis(String.prototype.includes);
	var stringStartsWith = uncurryThis(String.prototype.startsWith);
	var stringReplaceAll = uncurryThis(String.prototype.replaceAll);
	var decodeURIComponentFunction = decodeURIComponent;
	// __go_node_url(op, ...) is what Node's url and encoding_binding
	// bindings ask of its C++ (url_node.go); the lazy graph's bindings get it
	// as internalBinding('ramune').nodeURL.
	var nodeURLNative = globalThis.__go_node_url;
	delete globalThis.__go_node_url;
	objectDefineProperty(ramuneUtilBridge, 'nodeURL', {
		__proto__: null, value: nodeURLNative, writable: false, enumerable: false, configurable: false
	});
	function urlErrors() { return nodeModule('internal/errors').codes; }
	function encodeFilePath(filePath, windows) {
		return nodeURLNative('encodePathChars', filePath, !!windows);
	}
	function isURL(self) {
		return Boolean(self != null && self.href && self.protocol && self.auth === undefined && self.path === undefined);
	}
	// templateString(value) is the string a template literal makes of value:
	// ToString, which throws for a Symbol, where String() does not.
	function templateString(value) {
		return typeof value === 'symbol' ? '' + value : String(value);
	}
	// domainToASCII and domainToUnicode are lib/internal/url.js's functions.
	// node_url.cc computes them by setting the hostname of a special-scheme
	// URL; the native does the same with the WHATWG URL parser of weburl.go.
	function nodeDomainToASCII(domain) {
		if (arguments.length < 1) throw new (urlErrors().ERR_MISSING_ARGS)('domain');
		return nodeURLNative('domainToASCII', templateString(domain));
	}
	function nodeDomainToUnicode(domain) {
		if (arguments.length < 1) throw new (urlErrors().ERR_MISSING_ARGS)('domain');
		return nodeURLNative('domainToUnicode', templateString(domain));
	}
	// urlToHttpOptions is lib/internal/url.js's function of the same name.
	function nodeURLToHttpOptions(url) {
		var validators = nodeModule('internal/validators');
		validators.validateObject(url, 'url', validators.kValidateObjectAllowObjects);
		var hostname = url.hostname;
		var pathname = url.pathname;
		var port = url.port;
		var username = url.username;
		var password = url.password;
		var search = url.search;
		var options = { __proto__: null };
		objectAssign(options, url);
		options.protocol = url.protocol;
		options.hostname = hostname && hostname[0] === '[' ? stringSlice(hostname, 1, -1) : hostname;
		options.hash = url.hash;
		options.search = search;
		options.pathname = pathname;
		options.path = templateString(pathname || '') + templateString(search || '');
		options.href = url.href;
		if (port !== '') options.port = Number(port);
		if (username || password) options.auth = decodeURIComponentFunction(username) + ':' + decodeURIComponentFunction(password);
		return options;
	}
	function nodePathModule(windows) {
		return nodeModule(windows ? 'path/win32' : 'path/posix');
	}
	// windowsOption(options) is options?.windows ?? isWindows, as
	// lib/internal/url.js reads the option.
	function windowsOption(options) {
		var windows = options === undefined || options === null ? undefined : options.windows;
		return windows === undefined || windows === null ? _platform === 'win32' : windows;
	}
	// invalidURLError(input, base) is node_url.cc's ThrowInvalidURL: the
	// TypeError node_errors.h's ERR_INVALID_URL makes, its message without
	// the code, with the input and the base, when there is one.
	function invalidURLError(input, base) {
		var error = new TypeError('Invalid URL');
		error.code = 'ERR_INVALID_URL';
		error.input = input;
		if (base !== undefined) error.base = base;
		return error;
	}
	// pathToFileURL is lib/internal/url.js's function. Where it passes a
	// private symbol to its own URL constructor, which calls node_url.cc's
	// PathToFileURL, encodeFilePath is that function's EncodePathChars, and
	// the native sets a UNC path's hostname as it does, with the hostname
	// setter of the file URL.
	function nodePathToFileURL(filepath, options) {
		var windows = windowsOption(options);
		var isUNC = windows && stringStartsWith(filepath, '\\\\');
		// The runtime's path is Node's of the platform's flavor, in Go: the
		// loader converts every module's path, and lib/path.js in JavaScript
		// was most of the time of a resolution on Ekuma.
		var resolved = isUNC ? filepath : (!!windows === (_platform === 'win32') ? path.resolve(filepath) : nodePathModule(windows).resolve(filepath));
		if (isUNC || (windows && stringStartsWith(resolved, '\\\\'))) {
			var isExtendedUNC = stringStartsWith(resolved, '\\\\?\\UNC\\');
			var prefixLength = isExtendedUNC ? 8 : 2;
			var hostnameEndIndex = stringIndexOf(resolved, '\\', prefixLength);
			if (hostnameEndIndex === -1) throw new (urlErrors().ERR_INVALID_ARG_VALUE)('path', resolved, 'Missing UNC resource path');
			if (hostnameEndIndex === 2) throw new (urlErrors().ERR_INVALID_ARG_VALUE)('path', resolved, 'Empty UNC servername');
			var hostname = stringSlice(resolved, prefixLength, hostnameEndIndex);
			var input = stringSlice(resolved, hostnameEndIndex);
			var href = nodeURLNative('fileHostname', encodeFilePath(input, true), hostname);
			if (href === null) throw invalidURLError(input);
			if (href === '') throw invalidURLError(input, hostname);
			return new fileURLConstructor(href);
		}
		// path.resolve strips trailing slashes, which the URL keeps. As in
		// Node, the separator compared is the platform's.
		var last = stringCharCodeAt(filepath, filepath.length - 1);
		if ((last === 47 || (windows && last === 92)) && resolved[resolved.length - 1] !== path.sep) resolved += '/';
		return new fileURLConstructor(encodeFilePath(resolved, windows));
	}
	function filePathToURL(filePath) {
		return nodePathToFileURL(filePath);
	}
	function fileURLOfPath(value) {
		if (typeof value === 'string') return new fileURLConstructor(value);
		if (!isURL(value)) throw new (urlErrors().ERR_INVALID_ARG_TYPE)('path', ['string', 'URL'], value);
		return value;
	}
	function pathFromURLWin32(fileURL) {
		var hostname = fileURL.hostname;
		var pathname = fileURL.pathname;
		for (var n = 0; n < pathname.length; n++) {
			if (pathname[n] === '%') {
				var third = stringCodePointAt(pathname, n + 2) | 0x20;
				if ((pathname[n + 1] === '2' && third === 102) || (pathname[n + 1] === '5' && third === 99)) {
					throw new (urlErrors().ERR_INVALID_FILE_URL_PATH)('must not include encoded \\ or / characters', fileURL);
				}
			}
		}
		pathname = stringReplaceAll(pathname, '/', '\\');
		if (stringIncludes(pathname, '%')) pathname = decodeURIComponentFunction(pathname);
		if (hostname !== '') return '\\\\' + nodeDomainToUnicode(hostname) + pathname;
		var letter = stringCodePointAt(pathname, 1) | 0x20;
		if (letter < 97 || letter > 122 || pathname[2] !== ':') {
			throw new (urlErrors().ERR_INVALID_FILE_URL_PATH)('must be absolute', fileURL);
		}
		return stringSlice(pathname, 1);
	}
	function pathFromURLPosix(fileURL) {
		if (fileURL.hostname !== '') throw new (urlErrors().ERR_INVALID_FILE_URL_HOST)(_platform);
		var pathname = fileURL.pathname;
		for (var n = 0; n < pathname.length; n++) {
			if (pathname[n] === '%') {
				var third = stringCodePointAt(pathname, n + 2) | 0x20;
				if (pathname[n + 1] === '2' && third === 102) {
					throw new (urlErrors().ERR_INVALID_FILE_URL_PATH)('must not include encoded / characters', fileURL);
				}
			}
		}
		return stringIncludes(pathname, '%') ? decodeURIComponentFunction(pathname) : pathname;
	}
	// fileURLToPath is lib/internal/url.js's function.
	function nodeFileURLToPath(value, options) {
		var windows = windowsOption(options);
		var fileURL = fileURLOfPath(value);
		if (fileURL.protocol !== 'file:') throw new (urlErrors().ERR_INVALID_URL_SCHEME)('file');
		return windows ? pathFromURLWin32(fileURL) : pathFromURLPosix(fileURL);
	}
	function fileURLToFilePath(value) {
		return nodeFileURLToPath(value);
	}
	var typedArrayPrototype = Object.getPrototypeOf(Uint8Array.prototype);
	var typedArrayBuffer = uncurryThis(Object.getOwnPropertyDescriptor(typedArrayPrototype, 'buffer').get);
	var typedArrayByteOffset = uncurryThis(Object.getOwnPropertyDescriptor(typedArrayPrototype, 'byteOffset').get);
	var typedArrayByteLength = uncurryThis(Object.getOwnPropertyDescriptor(typedArrayPrototype, 'byteLength').get);
	// percentDecodeBytes(bytes) is lib/internal/url.js's use of
	// internal/data_url's percentDecode: a Buffer over the bytes it decodes.
	function percentDecodeBytes(bytes) {
		var decoded = nodeModule('internal/data_url').percentDecode(bytes);
		return nodeBufferClass().from(typedArrayBuffer(decoded), typedArrayByteOffset(decoded), typedArrayByteLength(decoded));
	}
	function pathBufferFromURLPosix(fileURL) {
		if (fileURL.hostname !== '') throw new (urlErrors().ERR_INVALID_FILE_URL_HOST)(_platform);
		return percentDecodeBytes(nodeBufferClass().from(fileURL.pathname, 'utf8'));
	}
	function pathBufferFromURLWin32(fileURL) {
		var hostname = fileURL.hostname;
		var pathname = stringReplaceAll(fileURL.pathname, '/', '\\');
		var decodedPathname = percentDecodeBytes(nodeBufferClass().from(pathname, 'utf8'));
		var Buffer = nodeBufferClass();
		if (hostname !== '') {
			return Buffer.concat([
				Buffer.from('\\\\', 'ascii'),
				Buffer.from(nodeDomainToUnicode(hostname), 'utf8'),
				decodedPathname
			]);
		}
		var letter = decodedPathname[1] | 0x20;
		var sep = decodedPathname[2];
		if (letter < 97 || letter > 122 || sep !== 58) {
			throw new (urlErrors().ERR_INVALID_FILE_URL_PATH)('must be absolute', fileURL);
		}
		return decodedPathname.subarray(1);
	}
	// fileURLToPathBuffer is lib/internal/url.js's function.
	function nodeFileURLToPathBuffer(value, options) {
		var windows = windowsOption(options);
		var fileURL = fileURLOfPath(value);
		if (fileURL.protocol !== 'file:') throw new (urlErrors().ERR_INVALID_URL_SCHEME)('file');
		return windows ? pathBufferFromURLWin32(fileURL) : pathBufferFromURLPosix(fileURL);
	}

	// --- Buffer ---
	// The global Buffer is Node's buffer module's Buffer, loaded through
	// Ramune's lazy internal-module graph on the first get. Like Node's, the
	// property stays an accessor whose setter replaces the value the getter
	// returns; a set before the first get loads nothing.
	(function installLazyBuffer() {
		var bufferValue;
		var bufferLoaded = false;
		objectDefineProperty(globalThis, 'Buffer', {
			__proto__: null,
			get() {
				if (!bufferLoaded) {
					bufferValue = ramuneUtilBridge.requireNode('buffer').Buffer;
					bufferLoaded = true;
				}
				return bufferValue;
			},
			set(value) {
				bufferValue = value;
				bufferLoaded = true;
			},
			enumerable: false,
			configurable: true
		});
	})();

	// --- console extensions ---
	// The Console Standard implementation is installed by the runtime.

	// --- setTimeout/setInterval ---
	if (typeof globalThis.setTimeout === 'undefined') {
		globalThis.setTimeout = function(fn, ms) { return 0; };
	}
	if (typeof globalThis.clearTimeout === 'undefined') {
		globalThis.clearTimeout = function() {};
	}
	if (typeof globalThis.setInterval === 'undefined') {
		globalThis.setInterval = function() { return 0; };
	}
	if (typeof globalThis.clearInterval === 'undefined') {
		globalThis.clearInterval = function() {};
	}
	if (typeof globalThis.setImmediate === 'undefined') {
		globalThis.setImmediate = function(fn) { return 0; };
	}
	if (typeof globalThis.queueMicrotask === 'undefined') {
		globalThis.queueMicrotask = function(fn) { Promise.resolve().then(fn); };
	}

	// --- Symbol.dispose / Symbol.asyncDispose (ECMAScript's explicit resource management) ---
	// Where the engine has none (JavaScriptCore), well-known symbols as
	// ECMAScript defines them: properties of the Symbol constructor that are
	// not writable, enumerable or configurable.
	if (typeof Symbol.dispose !== 'symbol') objectDefineProperty(Symbol, 'dispose', { __proto__: null, value: Symbol('Symbol.dispose') });
	if (typeof Symbol.asyncDispose !== 'symbol') objectDefineProperty(Symbol, 'asyncDispose', { __proto__: null, value: Symbol('Symbol.asyncDispose') });

	// --- timers ---
	// NodeCompat replaces the HTML timer handles with Node's Timeout and
	// Immediate objects. The scheduling machinery remains the event loop's,
	// including its task ordering and the HTML timer conversions the WPT
	// surface depends on. https://nodejs.org/api/timers.html#timers
	var __nodeTimers = globalThis.__eventLoop.installNodeTimers();
	globalThis.setTimeout = __nodeTimers.setTimeout;
	globalThis.setInterval = __nodeTimers.setInterval;
	globalThis.clearTimeout = __nodeTimers.clearTimeout;
	globalThis.clearInterval = __nodeTimers.clearInterval;
	globalThis.setImmediate = __nodeTimers.setImmediate;
	globalThis.clearImmediate = __nodeTimers.clearImmediate;

	function invalidTimerArgType(message) {
		var error = new TypeError(message);
		error.code = 'ERR_INVALID_ARG_TYPE';
		return error;
	}
	function validateTimerOptions(options) {
		if (options === undefined) return {};
		if (options === null || typeof options !== 'object' || Array.isArray(options)) {
			throw invalidTimerArgType('The "options" argument must be of type object');
		}
		var signal = options.signal;
		if (signal !== undefined && (typeof AbortSignal !== 'function' || !(signal instanceof AbortSignal))) {
			throw invalidTimerArgType('The "options.signal" property must be an instance of AbortSignal');
		}
		if (options.ref !== undefined && typeof options.ref !== 'boolean') {
			throw invalidTimerArgType('The "options.ref" property must be of type boolean');
		}
		return options;
	}
	function timerPromiseDelay(delay) {
		if (delay === undefined) return 1;
		var n = Number(delay);
		return n >= 1 && n <= 2147483647 ? n : 1;
	}
	// Node's timers/promises AbortError is an Error, not a DOMException. It is
	// kept module-local so other Node modules can share it without adding a
	// global. https://nodejs.org/api/timers.html#timers-promises-api
	class NodeAbortError extends Error {
		constructor(signal) {
			super('The operation was aborted', { cause: signal && signal.reason });
			this.name = 'AbortError';
			this.code = 'ABORT_ERR';
		}
	}
	function timerAbortError(signal) {
		return new NodeAbortError(signal);
	}

	// https://nodejs.org/api/timers.html#timerspromisessettimeoutdelay-value-options
	function timersPromisesSetTimeout(delay, value, options) {
		return new Promise(function(resolve, reject) {
			var ms = timerPromiseDelay(delay);
			var opts = validateTimerOptions(options);
			var signal = opts.signal;
			if (signal && signal.aborted) {
				reject(timerAbortError(signal));
				return;
			}
			var settled = false;
			var timer = null;
			function cleanup() {
				if (signal) signal.removeEventListener('abort', onAbort);
			}
			function onAbort() {
				if (settled) return;
				settled = true;
				if (timer !== null) globalThis.clearTimeout(timer);
				cleanup();
				reject(timerAbortError(signal));
			}
			timer = globalThis.setTimeout(function() {
				if (settled) return;
				settled = true;
				cleanup();
				resolve(value);
			}, ms);
			if (opts.ref === false) timer.unref();
			if (signal) signal.addEventListener('abort', onAbort, { once: true });
		});
	}

	// https://nodejs.org/api/timers.html#timerspromisessetimmediatevalue-options
	function timersPromisesSetImmediate(value, options) {
		return new Promise(function(resolve, reject) {
			var opts = validateTimerOptions(options);
			var signal = opts.signal;
			if (signal && signal.aborted) {
				reject(timerAbortError(signal));
				return;
			}
			var settled = false;
			var immediate = null;
			function cleanup() {
				if (signal) signal.removeEventListener('abort', onAbort);
			}
			function onAbort() {
				if (settled) return;
				settled = true;
				if (immediate !== null) globalThis.clearImmediate(immediate);
				cleanup();
				reject(timerAbortError(signal));
			}
			immediate = globalThis.setImmediate(function() {
				if (settled) return;
				settled = true;
				cleanup();
				resolve(value);
			});
			if (opts.ref === false) immediate.unref();
			if (signal) signal.addEventListener('abort', onAbort, { once: true });
		});
	}

	// Node's setInterval of timers/promises is an async generator over one
	// interval, which starts with the generator's body and runs until the
	// generator finishes. Ticks count until they are yielded, so a slow
	// consumer gets those that accumulated without waiting; after an abort it
	// still gets them, then the AbortError, and the generator is done.
	// https://nodejs.org/api/timers.html#timerspromisessetintervaldelay-value-options
	async function* timersPromisesSetInterval(delay, value, options) {
		var opts = validateTimerOptions(options);
		var signal = opts.signal;
		if (signal && signal.aborted) throw timerAbortError(signal);
		var ticks = 0;
		var waiter = null;
		var interval = globalThis.setInterval(function() {
			ticks++;
			if (waiter !== null) {
				var current = waiter;
				waiter = null;
				current.resolve();
			}
		}, timerPromiseDelay(delay));
		if (opts.ref === false) interval.unref();
		function onAbort() {
			globalThis.clearInterval(interval);
			if (waiter !== null) {
				var current = waiter;
				waiter = null;
				current.reject(timerAbortError(signal));
			}
		}
		if (signal) signal.addEventListener('abort', onAbort, { once: true });
		try {
			while (!(signal && signal.aborted)) {
				if (ticks === 0) {
					await new Promise(function(resolve, reject) {
						waiter = { resolve: resolve, reject: reject };
					});
				}
				for (; ticks > 0; ticks--) yield value;
			}
			throw timerAbortError(signal);
		} finally {
			globalThis.clearInterval(interval);
			if (signal) signal.removeEventListener('abort', onAbort);
		}
	}

	function Scheduler() {}
	function invalidSchedulerThis() {
		var error = new TypeError('Expected this to be an instance of Scheduler');
		error.code = 'ERR_INVALID_THIS';
		return error;
	}
	Scheduler.prototype.wait = function wait(delay, options) {
		if (!(this instanceof Scheduler)) throw invalidSchedulerThis();
		return timersPromisesSetTimeout(delay, undefined, options);
	};
	Scheduler.prototype.yield = function yield_() {
		if (!(this instanceof Scheduler)) throw invalidSchedulerThis();
		return timersPromisesSetImmediate();
	};
	var timersPromisesScheduler = new Scheduler();
	var timersPromises = {
		setTimeout: timersPromisesSetTimeout,
		setInterval: timersPromisesSetInterval,
		setImmediate: timersPromisesSetImmediate,
		scheduler: timersPromisesScheduler
	};
	// Node's custom promisified forms of the callback timers are the
	// timers/promises functions themselves.
	globalThis.setTimeout[symbolFor('nodejs.util.promisify.custom')] = timersPromisesSetTimeout;
	globalThis.setImmediate[symbolFor('nodejs.util.promisify.custom')] = timersPromisesSetImmediate;

	// --- async_hooks: AsyncLocalStorage ---
	function AsyncLocalStorage() {
		this._store = undefined;
		this._enabled = true;
	}
	AsyncLocalStorage.prototype.getStore = function() {
		return this._enabled ? this._store : undefined;
	};
	AsyncLocalStorage.prototype.run = function(store, callback) {
		var prev = this._store;
		this._store = store;
		var args = Array.prototype.slice.call(arguments, 2);
		var result;
		try {
			result = callback.apply(null, args);
		} catch(e) {
			this._store = prev;
			throw e;
		}
		if (result && typeof result.then === 'function') {
			var self = this;
			var restore = function() { self._store = prev; };
			return result.then(function(v) { restore(); return v; }, function(e) { restore(); throw e; });
		}
		this._store = prev;
		return result;
	};
	AsyncLocalStorage.prototype.exit = function(callback) {
		var args = [undefined, callback].concat(Array.prototype.slice.call(arguments, 1));
		return this.run.apply(this, args);
	};
	AsyncLocalStorage.prototype.enterWith = function(store) {
		this._store = store;
	};
	// withScope(store) enters store until the scope it returns is disposed,
	// as Node's RunScope (lib/internal/async_local_storage/run_scope.js)
	// does over getStore and enterWith.
	class RunScope {
		#storage;
		#previousStore;
		#disposed = false;

		constructor(storage, store) {
			this.#storage = storage;
			this.#previousStore = storage.getStore();
			storage.enterWith(store);
		}

		dispose() {
			if (this.#disposed) {
				return;
			}
			this.#disposed = true;
			this.#storage.enterWith(this.#previousStore);
		}

		[Symbol.dispose]() {
			this.dispose();
		}
	}
	AsyncLocalStorage.prototype.withScope = function withScope(store) {
		return new RunScope(this, store);
	};
	AsyncLocalStorage.prototype.disable = function() {
		this._enabled = false;
		this._store = undefined;
	};
	AsyncLocalStorage.snapshot = function() {
		return function(fn) {
			return fn.apply(null, Array.prototype.slice.call(arguments, 1));
		};
	};
	AsyncLocalStorage.bind = function(fn) { return fn; };

	function AsyncResource(type) { this.type = type; }
	AsyncResource.prototype.runInAsyncScope = function(fn, thisArg) {
		return fn.apply(thisArg, Array.prototype.slice.call(arguments, 2));
	};
	AsyncResource.prototype.emitDestroy = function() { return this; };
	AsyncResource.prototype.asyncId = function() { return 0; };
	AsyncResource.prototype.triggerAsyncId = function() { return 0; };
	AsyncResource.bind = function(fn) { return fn; };

	var async_hooks = {
		AsyncLocalStorage: AsyncLocalStorage,
		AsyncResource: AsyncResource,
		executionAsyncId: function() { return 0; },
		triggerAsyncId: function() { return 0; },
		createHook: function() { return { enable: function() {}, disable: function() {} }; },
		executionAsyncResource: function() { return {}; }
	};
	// Node's events module requires async_hooks for EventEmitterAsyncResource.
	ramuneUtilBridge.provideNodeModule('async_hooks', function() { return async_hooks; });

	// --- Module registry ---
	// _modules holds the builtin modules built so far. A module that is
	// built on Node's events or streams, whose modules load with the rest of
	// Node's on first use, is built on its first require instead:
	// defineBuiltinModule registers how, and extendBuiltinModule what a later
	// install step adds to it, which runs right after it is built.
	var builtinFactories = { __proto__: null };
	function defineBuiltinModule(name, build) {
		builtinFactories[name] = { build: build, extenders: [], building: false };
		refreshBuiltinModules(name);
	}
	function extendBuiltinModule(name, extend) {
		if (objectHasOwn(_modules, name)) {
			extend(_modules[name]);
			return;
		}
		var factory = builtinFactories[name];
		if (factory === undefined) throw new Error('extendBuiltinModule: no builtin module ' + name);
		factory.extenders.push(extend);
	}
	// loadBuiltinModule returns the builtin module of that name, building it
	// first if it is not built yet, or undefined if there is none.
	function loadBuiltinModule(name) {
		if (objectHasOwn(_modules, name)) return _modules[name];
		var factory = builtinFactories[name];
		if (factory === undefined) return undefined;
		if (factory.building) throw new Error('builtin module ' + name + ' requires itself while it is built');
		factory.building = true;
		try {
			var exports = factory.build();
			// A module its extenders require is the one they extend.
			_modules[name] = exports;
			delete builtinFactories[name];
			for (var i = 0; i < factory.extenders.length; i++) factory.extenders[i](exports);
			return exports;
		} finally {
			factory.building = false;
		}
	}
	// isBuiltinModule is whether scripts may load the builtin module of that
	// name. An internal module, such as internal/legacy_net, is the runtime's
	// own, as in Node without --expose-internals.
	function isBuiltinModule(name) {
		if (typeof name === 'string' && stringStartsWith(name, 'internal/')) return false;
		return nodeLibModules[name] === true || objectHasOwn(_modules, name) || builtinFactories[name] !== undefined;
	}
	// The builtin modules that are Node's own (inspect_lazy.js).
	var nodeLibModules = {
		__proto__: null,
		'buffer': true,
		'crypto': true,
		'string_decoder': true,
		'util/types': true,
		'events': true,
		'readline': true,
		'readline/promises': true,
		'stream': true,
		'stream/promises': true,
		'stream/consumers': true,
		'stream/web': true,
		'zlib': true,
		'fs': nodeFsPorted,
		'fs/promises': nodeFsPorted,
		'path': true,
		'path/posix': true,
		'path/win32': true,
		'diagnostics_channel': true,
		'punycode': true,
		'util': true,
		'querystring': true,
		'url': true,
		'assert': true,
		'assert/strict': true,
		'os': true,
		'dns': true,
		'dns/promises': true,
		'net': nodeNetPorted,
		'http': nodeNetPorted,
		'_http_agent': nodeNetPorted,
		'_http_client': nodeNetPorted,
		'_http_common': nodeNetPorted,
		'_http_incoming': nodeNetPorted,
		'_http_outgoing': nodeNetPorted,
		'_http_server': nodeNetPorted
	};
	objectDefineProperty(ramuneUtilBridge, 'defineBuiltinModule', {
		__proto__: null, value: defineBuiltinModule, writable: false, enumerable: false, configurable: false
	});
	objectDefineProperty(ramuneUtilBridge, 'extendBuiltinModule', {
		__proto__: null, value: extendBuiltinModule, writable: false, enumerable: false, configurable: false
	});
	objectDefineProperty(ramuneUtilBridge, 'loadBuiltinModule', {
		__proto__: null, value: loadBuiltinModule, writable: false, enumerable: false, configurable: false
	});

	function TTYWriteStream(fd) {
		this.fd = fd;
		this.isTTY = __go_tty_isatty(fd);
		var size = JSON.parse(__go_tty_getsize(fd));
		this.columns = size.columns;
		this.rows = size.rows;
		this.getWindowSize = function() { return [this.columns, this.rows]; };
	}
	TTYWriteStream.prototype.getColorDepth = function getColorDepth() {
		var tty = ramuneUtilBridge.requireNode('internal/tty');
		return reflectApply(tty.getColorDepth, null, arguments);
	};
	TTYWriteStream.prototype.hasColors = function hasColors(count, env) {
		return ramuneUtilBridge.requireNode('internal/tty').hasColors(count, env);
	};

	var _modules = {
		'async_hooks': async_hooks,
		'child_process': child_process,
		'process': globalThis.process,
		'tty': {
			isatty: ttyIsatty,
			ReadStream: TTYReadStream,
			WriteStream: TTYWriteStream
		}
	};
	if (!nodeFsPorted) _modules.fs = fsPolyfill();
	// setBuiltinModule makes exports the builtin module name (the modules
	// later install steps and Ramune.plugin()'s build.module register),
	// in place of any other.
	function setBuiltinModule(name, exports) {
		delete builtinFactories[name];
		_modules[name] = exports;
		refreshBuiltinModules(name);
	}
	objectDefineProperty(ramuneUtilBridge, 'setBuiltinModule', {
		__proto__: null, value: setBuiltinModule, writable: false, enumerable: false, configurable: false
	});
	// require('console') is the global console as it was before user code
	// ran (lib/console.js), sys is util (lib/sys.js, deprecated),
	// and dns/promises is dns.promises.
	defineBuiltinModule('console', function() { return nodeConsole; });
	defineBuiltinModule('sys', function() {
		var sys = builtinModuleExports('util');
		p.emitWarning('sys is deprecated. Use \x60node:util\x60 instead.', 'DeprecationWarning', 'DEP0025');
		return sys;
	});
	defineBuiltinModule('dns/promises', function() { return builtinModuleExports('dns').promises; });
	// The constants module (lib/constants.js): os.constants' dlopen, errno,
	// priority and signals, fs.constants and crypto.constants, frozen.
	defineBuiltinModule('constants', function() {
		var constants = ramuneUtilBridge.nodeConstants();
		var exports = {};
		objectAssign(exports, constants.os.dlopen, constants.os.errno, constants.os.priority, constants.os.signals, constants.fs,
			ramuneUtilBridge.requireNode('crypto').constants);
		return objectFreeze(exports);
	});

	// internal/legacy_net is the net implementation tls used before the port
	// of Node's net.js: tls keeps it exactly while require('net') is Node's.
	defineBuiltinModule('internal/legacy_net', function() {
		return {
			Socket: function() { this._events = {}; this.connect = function() { return this; }; this.write = function() { return true; }; this.end = function() {}; this.destroy = function() {}; this.on = function(e,f) { return this; }; },
			createConnection: function() { return new (_modules['internal/legacy_net'].Socket)(); },
			createServer: function() { throw new Error('net.createServer is not supported in ramune'); }
		};
	});
	defineBuiltinModule('net', function() { return loadBuiltinModule('internal/legacy_net'); });
	// internal/legacy_http is the http module before the port of Node's
	// lib/http.js, over the Go net/http client and Ramune.serve: https keeps
	// it, and so does http where Node's net is not ported.
	defineBuiltinModule('internal/legacy_http', function() {
		var EventEmitter = nodeEventEmitter();
		var Readable = nodeStream().Readable;
		class IncomingMessage extends Readable {
			constructor(raw) {
				super();
				this.statusCode = raw.status;
				this.statusMessage = raw.statusText || '';
				this.headers = raw.headers || {};
				this._bodyPayload = raw.bodyPayload || 0;
				this.httpVersion = '1.1';
				this.method = null;
				this.url = '';
				this.complete = false;
			}
			_deliver() {
				var self = this;
				var u8 = self._bodyPayload ? bytePayloadTake(self._bodyPayload) : new Uint8Array(0);
				var buf = bufferFromUint8(u8);
				for (var i = 0; i < buf.length; i += 4096) self.push(buf.subarray(i, Math.min(i + 4096, buf.length)));
				self.push(null);
				self.complete = true;
			}
			// The body is pushed as it arrives, as Node's HTTP parser pushes
			// it, so there is nothing to read on demand.
			_read() {}
			setTimeout(ms, cb) { if (cb) this.on('timeout', cb); return this; }
		}

		// The request goes out from end(), and the Go call returns once the
		// response has arrived. The request's events come after end()
		// returns, as in Node, so listeners added then (http.get calls end())
		// see them.
		class ClientRequest extends EventEmitter {
			constructor(opts, cb) {
				super();
				this._opts = opts;
				this._chunks = [];
				if (typeof cb === 'function') this.once('response', cb);
			}
			write(data, encoding, cb) {
				if (typeof encoding === 'function') { cb = encoding; encoding = undefined; }
				this._chunks.push(bytesForWrite(data, encoding));
				if (cb) queueMicrotask(cb);
				return true;
			}
			end(data, encoding, cb) {
				if (typeof data === 'function') { cb = data; data = undefined; }
				else if (typeof encoding === 'function') { cb = encoding; encoding = undefined; }
				if (data !== undefined && data !== null) this._chunks.push(bytesForWrite(data, encoding));
				if (cb) this.once('finish', cb);
				var o = this._opts;
				// An IPv6 address, which urlToHttpOptions gives without its
				// brackets, as Node's options take it, is in brackets in a URL.
				var host = o.hostname || o.host || 'localhost';
				if (stringIndexOf(host, ':') !== -1 && host[0] !== '[') host = '[' + host + ']';
				var url = (o.protocol || 'http:') + '//' + host + (o.port ? ':' + o.port : '') + (o.path || o.pathname || '/');
				var body = this._chunks.length ? nodeBufferClass().concat(this._chunks) : undefined;
				var headers = o.headers || {};
				// Node's ClientRequest sends options.auth (which
				// urlToHttpOptions takes from a URL's credentials) as Basic
				// credentials, unless the headers have an Authorization.
				if (o.auth && !hasHeaderNamed(headers, 'authorization')) {
					headers = objectAssign({}, headers);
					headers.Authorization = 'Basic ' + nodeBufferClass().from(o.auth).toString('base64');
				}
				var optsJSON = JSON.stringify({ method: o.method || 'GET', headers: headers });
				var raw, error;
				try {
					raw = JSON.parse(__go_http_request(url, optsJSON, body));
				} catch(e) {
					// A Go function's error reaches JavaScript as its message
					// on JSC; the request emits an Error, as Node's does.
					error = e instanceof Error ? e : new Error(String(e));
				}
				processNextTick(emitRequestOutcome, this, raw, error);
				return this;
			}
			setTimeout(ms, cb) { if (cb) this.on('timeout', cb); return this; }
			abort() {}
			destroy() {}
		}
		function hasHeaderNamed(headers, lowerName) {
			var names = objectKeys(headers);
			for (var i = 0; i < names.length; i++) {
				if (stringToLowerCase(names[i]) === lowerName) return true;
			}
			return false;
		}
		// A request that failed emits 'error' only; one that got its response
		// emits 'finish' (it was sent), then 'response', then the body.
		function emitRequestOutcome(req, raw, error) {
			if (error !== undefined) {
				req.emit('error', error);
				return;
			}
			req.emit('finish');
			var res = new IncomingMessage(raw);
			req.emit('response', res);
			res._deliver();
		}

		var httpModule = {
			// request(input[, options][, cb]) takes its arguments as Node's
			// ClientRequest does: a URL string or object becomes options
			// (urlToHttpOptions), and options are assigned over them.
			request: function(input, options, cb) {
				if (typeof input === 'string') {
					input = nodeURLToHttpOptions(new fileURLConstructor(input));
				} else if (isURL(input)) {
					input = nodeURLToHttpOptions(input);
				} else {
					cb = options;
					options = input;
					input = null;
				}
				var opts;
				if (typeof options === 'function') {
					cb = options;
					opts = input || {};
				} else {
					opts = objectAssign(input || {}, options);
				}
				return new ClientRequest(opts, cb);
			},
			get: function(urlOrOpts, optsOrCb, cb) {
				var req = httpModule.request(urlOrOpts, optsOrCb, cb);
				req.end();
				return req;
			},
			createServer: function(handler) {
				var server = {
					_handler: handler, _bunServer: null,
					listen: function(port, host, cb) {
						if (typeof host === 'function') { cb = host; host = undefined; }
						var self = this;
						self._bunServer = Ramune.serve({
							port: (port !== undefined && port !== null) ? port : 3000,
							fetch: function(req) {
								return new Promise(function(resolve) {
									var url = new URL(req.url);
									var nodeReq = new IncomingMessage({status: 0});
									nodeReq.method = req.method;
									nodeReq.url = url.pathname + (url.search || '');
									nodeReq.httpVersion = '1.1';
									nodeReq.headers = {};
									nodeReq.rawHeaders = [];
									if (req.headers && typeof req.headers.forEach === 'function') {
										req.headers.forEach(function(v, k) { nodeReq.headers[k] = v; nodeReq.rawHeaders.push(k, v); });
									}
									nodeReq.socket = { remoteAddress: '127.0.0.1', remotePort: 0, localAddress: '0.0.0.0', localPort: 0 };
									nodeReq.connection = nodeReq.socket;

									var resStatus = 200, resHeaders = {}, resBodyChunks = [], streaming = false, streamCtrl = null;
									var nodeRes = new EventEmitter();
									nodeRes.statusCode = 200;
									nodeRes.statusMessage = 'OK';
									nodeRes.headersSent = false;
									nodeRes.writableEnded = false;
									nodeRes.writableFinished = false;
									nodeRes.writeHead = function(s, msg, h) {
										if (typeof msg === 'object') { h = msg; msg = undefined; }
										resStatus = s; this.statusCode = s;
										if (msg) this.statusMessage = msg;
										if (h) for (var k in h) resHeaders[k] = h[k];
										this.headersSent = true;
										return this;
									};
									nodeRes.setHeader = function(k, v) { resHeaders[k] = v; return this; };
									nodeRes.getHeader = function(k) { return resHeaders[k]; };
									nodeRes.getHeaders = function() { var o = {}; for (var k in resHeaders) o[k] = resHeaders[k]; return o; };
									nodeRes.hasHeader = function(k) { return k in resHeaders; };
									nodeRes.removeHeader = function(k) { delete resHeaders[k]; };
									nodeRes.cork = function() {};
									nodeRes.uncork = function() {};
									nodeRes.flushHeaders = function() { nodeRes.headersSent = true; };
									nodeRes.write = function(c, encoding, cb) {
										if (typeof encoding === 'function') { cb = encoding; encoding = undefined; }
										var chunk = bytesForWrite(c, encoding);
										nodeRes.headersSent = true;
										if (!streaming && typeof ReadableStream !== 'undefined') {
											streaming = true;
											var rs = new ReadableStream({
												start: function(ctrl) { streamCtrl = ctrl; ctrl.enqueue(chunk); }
											});
											resolve(new Response(rs, { status: resStatus, headers: resHeaders }));
										} else if (streamCtrl) {
											streamCtrl.enqueue(chunk);
										} else {
											resBodyChunks.push(chunk);
										}
										if (cb) queueMicrotask(cb);
										return true;
									};
									nodeRes.end = function(d, encoding, cb) {
										if (typeof d === 'function') { cb = d; d = undefined; }
										else if (typeof encoding === 'function') { cb = encoding; encoding = undefined; }
										if (cb) nodeRes.once('finish', cb);
										nodeRes.writableEnded = true;
										if (streaming) {
											if (d !== undefined && d !== null) streamCtrl.enqueue(bytesForWrite(d, encoding));
											streamCtrl.close();
										} else {
											if (d !== undefined && d !== null) resBodyChunks.push(bytesForWrite(d, encoding));
											nodeRes.headersSent = true;
											var resBody = resBodyChunks.length ? nodeBufferClass().concat(resBodyChunks) : undefined;
											resolve(new Response(resBody, { status: resStatus, headers: resHeaders }));
										}
										nodeRes.writableFinished = true;
										nodeRes.emit('prefinish');
										nodeRes.emit('finish');
									};

									self._handler(nodeReq, nodeRes);
									// The body arrives after the handler has attached its
									// listeners, as in Node.
									req.arrayBuffer().then(function(body) {
										if (body.byteLength !== 0) nodeReq.push(bufferFromUint8(new Uint8Array(body)));
										nodeReq.push(null);
									}, function(err) { nodeReq.destroy(err); });
								});
							}
						});
						self.address = function() { return { port: self._bunServer.port, address: '0.0.0.0' }; };
						if (cb) setTimeout(cb, 0);
						return self;
					},
					close: function(cb) { if (this._bunServer) this._bunServer.stop(); if (cb) setTimeout(cb, 0); },
					closeAllConnections: function() {},
					on: function(ev, fn) { if (ev === 'request' && typeof fn === 'function') this._handler = fn; return this; }
				};
				return server;
			},
			IncomingMessage: IncomingMessage,
			ClientRequest: ClientRequest,
			ServerResponse: EventEmitter,
			STATUS_CODES: {'200':'OK','201':'Created','204':'No Content','301':'Moved','302':'Found','304':'Not Modified','400':'Bad Request','401':'Unauthorized','403':'Forbidden','404':'Not Found','500':'Internal Server Error'}
		};
		return httpModule;
	});
	defineBuiltinModule('http', function() { return loadBuiltinModule('internal/legacy_http'); });
	// https uses the same Go net/http client, which handles TLS.
	defineBuiltinModule('https', function() { return loadBuiltinModule('internal/legacy_http'); });
	defineBuiltinModule('tls', function() {
		return {
			connect: function() { throw new Error('tls.connect: use installAsyncNet'); },
			createServer: function() { throw new Error('tls.createServer: use installTCPServer'); }
		};
	});
	_modules['timers'] = {
		setTimeout: globalThis.setTimeout,
		clearTimeout: globalThis.clearTimeout,
		setInterval: globalThis.setInterval,
		clearInterval: globalThis.clearInterval,
		setImmediate: globalThis.setImmediate,
		clearImmediate: globalThis.clearImmediate,
		promises: timersPromises
	};
	_modules['timers/promises'] = timersPromises;
	// The web platform layer installs High Resolution Time, the performance
	// timeline and user timing.
	_modules['perf_hooks'] = {
		performance: globalThis.performance,
		PerformanceEntry: globalThis.PerformanceEntry,
		PerformanceMark: globalThis.PerformanceMark,
		PerformanceMeasure: globalThis.PerformanceMeasure,
		PerformanceObserver: globalThis.PerformanceObserver,
		PerformanceObserverEntryList: globalThis.PerformanceObserverEntryList
	};

	// --- The CommonJS loader: Node's lib/internal/modules/cjs/loader.js,
	// translated. require('module') is its Module class. require calls the
	// require method of its module, which calls Module._load, and that calls
	// Module._resolveFilename, the module's load method, the handler of
	// Module._extensions for the file's extension and the module's _compile
	// method, each looked up when it is called, as in Node: code that replaces
	// one of them (ts-node, @babel/register, pirates, proxyquire,
	// require-in-the-middle, module-alias) changes how modules load.
	//
	// A module object has Node's own properties: id (its file name; '.' for
	// the main module), path, exports, filename, loaded, children, paths, and
	// the symbols Node's loader keeps on it. Its parents are kept out of
	// sight, as Node's private symbols keep them. The main module, which
	// require.main and process.mainModule give, is the entry of a program
	// (ramuneUtil.program) or the module Module.runMain loads; there is none
	// otherwise.
	var moduleFirstParents = new WeakMap();
	var moduleLastParents = new WeakMap();
	var kIsMainSymbol = Symbol('kIsMainSymbol');
	var kIsCachedByESMLoader = Symbol('kIsCachedByESMLoader');
	var kURL = Symbol('kURL');
	var kFormat = Symbol('kFormat');
	var kIsExecuting = Symbol('kIsExecuting');
	var requireDepth = 0;
	var isPreloading = false;
	var statCache = null;
	function Module(id = '', parent) {
		this.id = id;
		this.path = path.dirname(id);
		setOwnProperty(this, 'exports', {});
		weakMapSet(moduleFirstParents, this, parent);
		weakMapSet(moduleLastParents, this, parent);
		updateChildren(parent, this, false);
		this.filename = null;
		this.loaded = false;
		this.children = [];
	}
	// setOwnProperty is internal/util's: a data property that no setter on
	// the prototype chain intercepts.
	function setOwnProperty(object, key, value) {
		return objectDefineProperty(object, key, { __proto__: null, configurable: true, enumerable: true, value: value, writable: true });
	}
	// updateChildren adds child to the children of parent, unless scan is
	// true and they have it.
	function updateChildren(parent, child, scan) {
		var children = parent === null || parent === undefined ? undefined : parent.children;
		if (children && !(scan && arrayIncludes(children, child))) arrayPush(children, child);
	}
	// nodeModulePaths is Module._nodeModulePaths: the node_modules
	// directories that require looks in from the directory from.
	function nodeModulePaths(from) {
		from = path.resolve(from);
		var nodeModules = 'node_modules';
		var length = nodeModules.length;
		var paths = [];
		var i, code, matched, last;
		if (p.platform === 'win32') {
			// The root of a drive, as 'D:\\'.
			if (stringCharCodeAt(from, from.length - 1) === 92 && stringCharCodeAt(from, from.length - 2) === 58) return [from + 'node_modules'];
			for (i = from.length - 1, matched = 0, last = from.length; i >= 0; --i) {
				code = stringCharCodeAt(from, i);
				if (code === 92 || code === 47 || code === 58) {
					if (matched !== length) arrayPush(paths, stringSlice(from, 0, last) + '\\node_modules');
					last = i;
					matched = 0;
				} else if (matched !== -1) {
					matched = stringCharCodeAt(nodeModules, length - 1 - matched) === code ? matched + 1 : -1;
				}
			}
			return paths;
		}
		if (from === '/') return ['/node_modules'];
		for (i = from.length - 1, matched = 0, last = from.length; i >= 0; --i) {
			code = stringCharCodeAt(from, i);
			if (code === 47) {
				if (matched !== length) arrayPush(paths, stringSlice(from, 0, last) + '/node_modules');
				last = i;
				matched = 0;
			} else if (matched !== -1) {
				matched = stringCharCodeAt(nodeModules, length - 1 - matched) === code ? matched + 1 : -1;
			}
		}
		arrayPush(paths, '/node_modules');
		return paths;
	}

	// --- Modules of files, for require and import() ---
	//
	// __go_module_read reads the source of a module's file and
	// __go_module_compile compiles a source for the module wrapper
	// (nodecompat_esm.go), which __go_compile_function compiles as a script
	// named after the file, the location stack traces show, and
	// __go_cjs_parse finds the exports of a CommonJS module in its source.
	// Which file a request names is Node's module resolution (below).
	var moduleReadNative = __go_module_read;
	var moduleCompileNative = __go_module_compile;
	delete globalThis.__go_module_read;
	delete globalThis.__go_module_compile;
	var statNative = function(path) { return fsNativeResult(__go_stat(path)); };
	var compileFunctionNative = __go_compile_function;
	// On Ekuma, whose stack trace API is the runtime's (stacktrace_ekuma.js),
	// the frames of the scripts the runtime compiled show their sources'
	// positions, and error arrows show the sources' lines (scriptSource).
	var sourceTextNative;
	var stackTraceHooks = globalThis.__ramuneStackTrace;
	if (stackTraceHooks !== undefined && typeof stackTraceHooks.setPositionMapper === 'function') {
		stackTraceHooks.setPositionMapper(__go_source_positions);
		sourceTextNative = __go_source_text;
	}
	delete globalThis.__go_source_positions;
	delete globalThis.__go_source_text;
	delete globalThis.__go_compile_function;
	var cjsParseNative = __go_cjs_parse;
	delete globalThis.__go_cjs_parse;
	var jsonParse = JSON.parse;
	var regExpExec = uncurryThis(RegExp.prototype.exec);
	var functionConstructor = Function;
	var modulePromiseThen = Promise.prototype.then;
	var weakMapGet = uncurryThis(WeakMap.prototype.get);
	var weakMapSet = uncurryThis(WeakMap.prototype.set);
	var weakMapDelete = uncurryThis(WeakMap.prototype.delete);
	var proxyConstructor = Proxy;
	var objectKeys = Object.keys;
	var objectGetPrototypeOf = Object.getPrototypeOf;
	var objectPrototype = Object.prototype;
	var arraySlice = uncurryThis(Array.prototype.slice);
	var arrayPush = uncurryThis(Array.prototype.push);
	var arrayIndexOf = uncurryThis(Array.prototype.indexOf);
	var arraySplice = uncurryThis(Array.prototype.splice);
	var mapGet = uncurryThis(Map.prototype.get);
	var mapSet = uncurryThis(Map.prototype.set);
	var setConstructor = Set;
	var setAdd = uncurryThis(Set.prototype.add);
	var setForEach = uncurryThis(Set.prototype.forEach);
	// The format of each module object of a file: 'json', 'commonjs',
	// 'module' (an ES module, which Ramune compiles to CommonJS) or
	// 'module-async' (one with top-level await).
	var moduleFormats = new WeakMap();
	// The Promise of the evaluation of each module-async module, until it
	// settles.
	var moduleEvaluations = new WeakMap();
	// The Set of the export names import() found for a CommonJS module, for
	// each module object (Node's kModuleExportNames).
	var moduleExportNames = new WeakMap();
	// The module objects of the cache from import() (Node's
	// kIsCachedByESMLoader, which keeps the export names of modules a
	// CommonJS module re-exports) whose load has started (Node's
	// kModuleCircularVisited).
	var moduleCircularVisited = new WeakMap();
	// The module objects whose code or exports a plugin gave.
	var pluginModules = new WeakMap();

	// --- Module resolution, as Node's loaders do it ---
	//
	// require resolves as Node's CommonJS loader does
	// (lib/internal/modules/cjs/loader.js: Module._resolveFilename and what
	// it calls, translated below), and import() with Node's ESM resolver
	// (lib/internal/modules/esm/resolve.js, on the lazy module graph). Both
	// read package.json files with Node's package.json reader
	// (lib/internal/modules/package_json_reader.js, translated below, which
	// the graph requires as internal/modules/package_json_reader) over the
	// natives of nodemodules.go: Node's src/node_modules.cc and the module
	// functions of its src/node_file.cc. require loads no part of the graph
	// unless a package's "exports" or "imports" field takes part.
	var readPackageJSONNative = __go_read_package_json;
	var nearestParentPackageJSONNative = __go_nearest_parent_package_json;
	var moduleStatNative = __go_module_stat;
	var moduleRealpathNative = __go_module_realpath;
	var extensionlessFormatNative = __go_module_extensionless_format;
	delete globalThis.__go_read_package_json;
	delete globalThis.__go_nearest_parent_package_json;
	delete globalThis.__go_module_stat;
	delete globalThis.__go_module_realpath;
	delete globalThis.__go_module_extensionless_format;
	var arrayIsArray = Array.isArray;
	var arrayIncludes = uncurryThis(Array.prototype.includes);
	var arrayJoin = uncurryThis(Array.prototype.join);
	var arrayFilter = uncurryThis(Array.prototype.filter);
	var arrayUnshiftFunction = Array.prototype.unshift;
	var stringEndsWith = uncurryThis(String.prototype.endsWith);
	var stringSplit = uncurryThis(String.prototype.split);
	var resolutionMapConstructor = Map;
	var resolutionMapGet = uncurryThis(Map.prototype.get);
	var resolutionMapSet = uncurryThis(Map.prototype.set);
	var resolutionMapHas = uncurryThis(Map.prototype.has);
	var resolutionObjectKeys = Object.keys;
	var isWindows = p.platform === 'win32';
	function resolutionErrors() { return nodeModule('internal/errors').codes; }
	// The module of Node's ESM resolver on the lazy graph.
	function esmResolver() { return nodeModule('internal/modules/esm/resolve'); }
	// cjsConditionSet is the condition set of a CommonJS resolution: the one
	// a caller gave, or Node's (getCjsConditions).
	function cjsConditionSet(conditions) {
		return conditions !== undefined ? conditions : nodeModule('internal/modules/esm/utils').getCjsConditions();
	}

	// packageConfigError is the error of Node's src/node_modules.cc for the
	// failure, {kind, path, reason}, of a package.json native
	// (nodemodules.go): a plain Error with a code, as Node's errors from C++
	// are. context is {base, specifier} when Node's ESM resolver reads the
	// package.json for an import.
	function packageConfigError(failure, context) {
		var message;
		if (failure.kind === 'read') {
			message = 'Cannot read package config ' + failure.path + ': ' + failure.reason + '.';
		} else if (context !== undefined && context.base !== undefined) {
			message = 'Invalid package config ' + failure.path + ' while importing "' + context.specifier + '" from ' + fileURLToFilePath(context.base) + '.';
		} else {
			message = 'Invalid package config ' + failure.path + '.';
		}
		var error = new Error(message);
		error.code = 'ERR_INVALID_PACKAGE_CONFIG';
		return error;
	}
	// packageConfigOf returns the result of a package.json native as Node's
	// natives give it: the serialized configuration, with undefined for what
	// the file does not set, or undefined for no package.json. It throws
	// for a failure.
	function packageConfigOf(result, context) {
		if (result === null || result === undefined) return undefined;
		if (!arrayIsArray(result)) throw packageConfigError(result, context);
		for (var i = 0; i < result.length; i++) {
			if (result[i] === null) result[i] = undefined;
		}
		return result;
	}

	// The loader methods of Node's internal/modules/helpers
	// (nativeLoaderMethods), over the natives.
	var realpathCache = new resolutionMapConstructor();
	// realpathSync is fs.realpathSync with the loaders' cache.
	function realpathSync(requestPath) {
		var cached = resolutionMapGet(realpathCache, requestPath);
		if (cached !== undefined) return cached;
		var real = moduleRealpathNative(requestPath);
		resolutionMapSet(realpathCache, requestPath, real);
		return real;
	}
	function readPackageJSON(jsonPath, isESM, base, specifier) {
		var context = isESM === true ? { base: base, specifier: specifier } : undefined;
		return packageConfigOf(readPackageJSONNative(jsonPath, true), context);
	}
	function nativeNearestParentPackageJSON(checkPath) {
		return packageConfigOf(nearestParentPackageJSONNative(checkPath), undefined);
	}
	// nativePackageScopeConfig is GetPackageScopeConfig of Node's
	// src/node_modules.cc: the configuration of the package.json of the
	// package scope of the URL resolved, the nearest one in its directory
	// or a parent, short of a node_modules directory; or, when there is
	// none, the path of the last package.json it looked for. With onlyType
	// (Node's getPackageType), the type of the package.json, or undefined.
	function nativePackageScopeConfig(resolved, onlyType) {
		var resolvedString = '' + resolved;
		var packageJSONURL = new fileURLConstructor('./package.json', resolvedString);
		var context = { base: undefined, specifier: resolvedString };
		for (;;) {
			var pathname = packageJSONURL.pathname;
			if (stringEndsWith(pathname, '/node_modules/package.json')) break;
			var config = packageConfigOf(readPackageJSONNative(fileURLToFilePath(packageJSONURL), false), context);
			if (config !== undefined) return onlyType ? config[2] : config;
			packageJSONURL = new fileURLConstructor('../package.json', packageJSONURL);
			if (packageJSONURL.pathname === pathname) break;
		}
		if (onlyType) return undefined;
		return fileURLToFilePath(packageJSONURL);
	}
	// legacyMainResolve is LegacyMainResolve of Node's src/node_file.cc: the
	// index, in Node's legacyMainResolveExtensions, of the first file there
	// is for the main field main of the package at packagePath: main itself,
	// main with an extension or main's index, and then the package's index.
	var legacyMainExtensions = ['', '.js', '.json', '.node', '/index.js', '/index.json', '/index.node', '.js', '.json', '.node'];
	function legacyMainResolve(packagePath, main, base) {
		var initialFile = '';
		if (typeof main === 'string') {
			var mainPath = path.resolve(packagePath, main);
			initialFile = mainPath;
			for (var i = 0; i < 7; i++) {
				if (moduleStatNative(mainPath + legacyMainExtensions[i]) === 0) return i;
			}
		}
		var indexPath = path.resolve(packagePath, './index');
		for (var j = 7; j < 10; j++) {
			if (moduleStatNative(indexPath + legacyMainExtensions[j]) === 0) return j;
		}
		if (initialFile === '') initialFile = indexPath + '.js';
		if (typeof base !== 'string') {
			var typeError = new TypeError('The "base" argument must be of type string or an instance of URL.');
			typeError.code = 'ERR_INVALID_ARG_TYPE';
			throw typeError;
		}
		var baseURL;
		try {
			baseURL = new fileURLConstructor(base);
		} catch (_) {
			var urlError = new TypeError('Invalid URL');
			urlError.code = 'ERR_INVALID_URL';
			throw urlError;
		}
		var error = new Error("Cannot find package '" + initialFile + "' imported from " + fileURLToFilePath(baseURL));
		error.code = 'ERR_MODULE_NOT_FOUND';
		throw error;
	}
	var loaderMethods = {
		__proto__: null,
		internalModuleStat: function internalModuleStat(filename) { return moduleStatNative(filename); },
		realpathSync: realpathSync,
		legacyMainResolve: legacyMainResolve,
		getFormatOfExtensionlessFile: function getFormatOfExtensionlessFile(filePath) { return extensionlessFormatNative(filePath); },
		readPackageJSON: readPackageJSON,
		getNearestParentPackageJSON: nativeNearestParentPackageJSON,
		getPackageScopeConfig: function getPackageScopeConfig(resolved) { return nativePackageScopeConfig(resolved, false); },
		getPackageType: function getPackageType(url) { return nativePackageScopeConfig(url, true); },
		getResolutionRoot: function getResolutionRoot() { return undefined; }
	};

	// --- Node's package.json reader
	// (lib/internal/modules/package_json_reader.js), translated. Ramune has
	// no virtual file systems (whose caches Node purges), no permission model
	// of Node's (whose separate cache keys the module, not its directory,
	// as the result is the same), and no module.findPackageJSON.
	function deserializePackageJSON(jsonPath, contents) {
		if (contents === undefined) {
			return { data: { __proto__: null, type: 'none' }, exists: false, path: jsonPath };
		}
		var name = contents[0];
		var main = contents[1];
		var type = contents[2];
		var plainImports = contents[3];
		var plainExports = contents[4];
		var optionalFilePath = contents[5];
		var isPrivate = contents[6];
		var pjsonPath = optionalFilePath !== undefined && optionalFilePath !== null ? optionalFilePath : jsonPath;
		var data = { __proto__: null };
		if (name != null) data.name = name;
		if (main != null) data.main = main;
		if (type != null) data.type = type;
		if (isPrivate != null) data['private'] = isPrivate;
		if (plainExports !== null) defineParsedField(data, 'exports', plainExports);
		if (plainImports !== null) defineParsedField(data, 'imports', plainImports);
		return { data: data, exists: true, path: pjsonPath };
	}
	// defineParsedField defines the field key of data, the JSON text or
	// string plain, parsed when first read.
	function defineParsedField(data, key, plain) {
		objectDefineProperty(data, key, {
			__proto__: null,
			configurable: true,
			enumerable: true,
			get: function() {
				var value = requiresJSONParse(plain) ? jsonParse(plain) : plain;
				objectDefineProperty(data, key, { __proto__: null, enumerable: true, value: value });
				return value;
			}
		});
	}
	// The exports and imports fields are a string or the JSON text of an
	// object or array.
	function requiresJSONParse(value) {
		return value !== undefined && (value[0] === '[' || value[0] === '{');
	}
	// readPackage is Node's read: the fields of the package.json at jsonPath,
	// with exists and pjsonPath.
	function readPackage(jsonPath, options) {
		var base, specifier, isESM;
		if (options !== undefined) {
			base = options.base;
			specifier = options.specifier;
			isESM = options.isESM;
		}
		var parsed = readPackageJSON(jsonPath, isESM, base == null ? undefined : '' + base, specifier == null ? undefined : '' + specifier);
		var result = deserializePackageJSON(jsonPath, parsed);
		var packageData = { __proto__: null };
		var keys = resolutionObjectKeys(result.data);
		for (var i = 0; i < keys.length; i++) packageData[keys[i]] = result.data[keys[i]];
		packageData.exists = result.exists;
		packageData.pjsonPath = result.path;
		return packageData;
	}
	var directoryToParentPackageJSONPathCache = new resolutionMapConstructor();
	var deserializedPackageJSONCache = new resolutionMapConstructor();
	function getTraversalStartDirectory(checkPath) {
		var last = checkPath[checkPath.length - 1];
		if (last === '/' || (isWindows && last === '\\')) return stringSlice(checkPath, 0, -1);
		return path.dirname(checkPath);
	}
	// getNearestParentPackageJSON returns the package.json nearest to
	// checkPath (a file, or a directory when it ends in a separator),
	// deserialized, and kept for each directory a search starts from.
	function getNearestParentPackageJSON(checkPath) {
		var key = getTraversalStartDirectory(checkPath);
		var parentPackageJSONPath = resolutionMapGet(directoryToParentPackageJSONPathCache, key);
		if (parentPackageJSONPath === undefined) {
			var result = nativeNearestParentPackageJSON(checkPath);
			if (result === undefined) {
				parentPackageJSONPath = null;
			} else {
				var packageConfig = deserializePackageJSON(checkPath, result);
				parentPackageJSONPath = packageConfig.path;
				if (!resolutionMapHas(deserializedPackageJSONCache, parentPackageJSONPath)) {
					resolutionMapSet(deserializedPackageJSONCache, parentPackageJSONPath, packageConfig);
				}
			}
			resolutionMapSet(directoryToParentPackageJSONPathCache, key, parentPackageJSONPath);
		}
		if (parentPackageJSONPath === null) return deserializePackageJSON(checkPath, undefined);
		return resolutionMapGet(deserializedPackageJSONCache, parentPackageJSONPath);
	}
	function getPackageScopeConfig(resolved) {
		var result = nativePackageScopeConfig(resolved, false);
		if (arrayIsArray(result)) {
			var deserialized = deserializePackageJSON('' + resolved, result);
			var data = deserialized.data;
			data.exists = deserialized.exists;
			data.pjsonPath = deserialized.path;
			return data;
		}
		return { __proto__: null, pjsonPath: result, exists: false, type: 'none' };
	}
	function getPackageType(url) {
		var type = nativePackageScopeConfig(url, true);
		return type === undefined ? 'none' : type;
	}
	var invalidPackageNameRegEx = /^\.|%|\\/;
	function parsePackageName(specifier, base) {
		var separatorIndex = stringIndexOf(specifier, '/');
		var validPackageName = true;
		var isScoped = false;
		if (specifier[0] === '@') {
			isScoped = true;
			if (separatorIndex === -1 || specifier.length === 0) {
				validPackageName = false;
			} else {
				separatorIndex = stringIndexOf(specifier, '/', separatorIndex + 1);
			}
		}
		var packageName = separatorIndex === -1 ? specifier : stringSlice(specifier, 0, separatorIndex);
		// A package name cannot start with a dot, or have percent-encoding or
		// backslash separators.
		if (regExpExec(invalidPackageNameRegEx, packageName) !== null) validPackageName = false;
		if (!validPackageName) {
			throw new (resolutionErrors().ERR_INVALID_MODULE_SPECIFIER)(specifier, 'is not a valid package name', fileURLToFilePath(base));
		}
		var packageSubpath = '.' + (separatorIndex === -1 ? '' : stringSlice(specifier, separatorIndex));
		return { packageName: packageName, packageSubpath: packageSubpath, isScoped: isScoped };
	}
	// getPackageJSONURL returns the package.json of the package the bare
	// specifier names from base: the package of base's scope, for its own
	// name when it has exports, or the nearest node_modules directory's.
	function getPackageJSONURL(specifier, base) {
		var parsedName = parsePackageName(specifier, base);
		var packageName = parsedName.packageName;
		var packageSubpath = parsedName.packageSubpath;
		var packageConfig = getPackageScopeConfig(base);
		if (packageConfig.exists) {
			if (packageConfig.exports != null && packageConfig.name === packageName) {
				var selfPath = packageConfig.pjsonPath;
				return { packageJSONUrl: filePathToURL(selfPath), packageJSONPath: selfPath, packageSubpath: packageSubpath };
			}
		}
		var packageJSONUrl = new fileURLConstructor('./node_modules/' + packageName + '/package.json', base);
		var packageJSONPath = fileURLToFilePath(packageJSONUrl);
		var lastPath;
		do {
			var stat = moduleStatNative(stringSlice(packageJSONPath, 0, packageJSONPath.length - 13));
			if (stat !== 1) {
				lastPath = packageJSONPath;
				packageJSONUrl = new fileURLConstructor((parsedName.isScoped ? '../' : '') + '../../../node_modules/' + packageName + '/package.json', packageJSONUrl);
				packageJSONPath = fileURLToFilePath(packageJSONUrl);
				continue;
			}
			return { packageJSONUrl: packageJSONUrl, packageJSONPath: packageJSONPath, packageSubpath: packageSubpath };
		} while (packageJSONPath.length !== lastPath.length);
		throw new (resolutionErrors().ERR_MODULE_NOT_FOUND)(packageName, fileURLToFilePath(base), null);
	}

	// --- require's resolution: Module._resolveFilename and what it calls
	// (Node's lib/internal/modules/cjs/loader.js), translated. Without
	// --preserve-symlinks, a module is the file a request names with its
	// symbolic links resolved.
	//
	// Node tries a request's extensions in the order of its
	// Module._extensions: .js, .json, .node, and those code has registered.
	// Ramune also loads TypeScript and the files of ES modules, and tries
	// their extensions after those. A .node file is found, as in Node, but
	// does not load (Ramune cannot load addons).
	var ramuneExtensions = ['.ts', '.tsx', '.mjs', '.cjs'];
	function moduleExtensions() {
		var exts = objectKeys(Module._extensions);
		for (var i = 0; i < ramuneExtensions.length; i++) {
			if (!arrayIncludes(exts, ramuneExtensions[i])) arrayPush(exts, ramuneExtensions[i]);
		}
		return exts;
	}
	// The folders bare requests look in last (Module._initPaths).
	var modulePaths = [];
	// normalizeRequirableId is BuiltinModule.normalizeRequirableId: the id of
	// the builtin module that require takes id for, if any.
	function normalizeRequirableId(id) {
		if (stringStartsWith(id, 'node:')) {
			var normalizedId = stringSlice(id, 5);
			if (isBuiltinModule(normalizedId)) return normalizedId;
		} else if (isBuiltinModule(id)) {
			return id;
		}
		return undefined;
	}
	// canBeRequiredWithoutScheme is BuiltinModule's: whether id names a
	// builtin module without the node: scheme.
	function canBeRequiredWithoutScheme(id) {
		return typeof id === 'string' && !stringStartsWith(id, 'node:') && isBuiltinModule(id);
	}
	// isRelative is Node's, with its grouping: a request that starts with
	// ..\ is relative on every platform.
	function isRelative(request) {
		if (stringCharCodeAt(request, 0) !== 46) return false;
		return request.length === 1 || request === '..' || stringStartsWith(request, './') || stringStartsWith(request, '../') ||
			((isWindows && stringStartsWith(request, '.\\')) || stringStartsWith(request, '..\\'));
	}
	// stat is the loader's stat of a file: 0 for a file, 1 for a directory,
	// a negative error code otherwise. While the module of the outermost
	// require compiles, the stats that succeed are kept (statCache). Go's
	// file functions take a Windows path as it is, which Node passes through
	// path.toNamespacedPath first.
	function stat(filename) {
		if (typeof filename !== 'string') {
			var internalAssert = nodeModule('internal/assert');
			internalAssert(typeof filename === 'string');
		}
		if (statCache !== null) {
			var cached = mapGet(statCache, filename);
			if (cached !== undefined) return cached;
		}
		var result = loaderMethods.internalModuleStat(filename);
		if (statCache !== null && result >= 0) mapSet(statCache, filename, result);
		return result;
	}
	// Module._stat, which code may replace.
	var _stat = stat;
	// Module._readPackage, which code may replace: the package.json of the
	// directory requestPath.
	var _readPackage = function(requestPath) { return readPackage(path.resolve(requestPath, 'package.json')); };
	// tryPackage returns the file of the package directory requestPath: the
	// file of the main field of its package.json, or its index.
	function tryPackage(requestPath, exts, isMain, originalPath) {
		var packageData = _readPackage(requestPath);
		var main = packageData.main;
		var pjsonPath = packageData.pjsonPath;
		if (!main) return tryExtensions(path.resolve(requestPath, 'index'), exts, isMain);
		var filename = path.resolve(requestPath, main);
		var actual = tryFile(filename, isMain) || tryExtensions(filename, exts, isMain) || tryExtensions(path.resolve(filename, 'index'), exts, isMain);
		if (actual === false) {
			actual = tryExtensions(path.resolve(requestPath, 'index'), exts, isMain);
			if (!actual) {
				var error = new Error("Cannot find module '" + filename + "'. " + 'Please verify that the package.json has a valid "main" entry');
				error.code = 'MODULE_NOT_FOUND';
				error.path = pjsonPath;
				error.requestPath = originalPath;
				throw error;
			}
			p.emitWarning("Invalid 'main' field in '" + pjsonPath + "' of '" + main + "'. " + 'Please either fix that or report it to the module author', 'DeprecationWarning', 'DEP0128');
		}
		return actual;
	}
	function tryFile(requestPath, isMain) {
		var rc = _stat(requestPath);
		if (rc !== 0) return undefined;
		return loaderMethods.realpathSync(requestPath);
	}
	function tryExtensions(basePath, exts, isMain) {
		for (var i = 0; i < exts.length; i++) {
			var filename = tryFile(basePath + exts[i], isMain);
			if (filename) return filename;
		}
		return false;
	}
	// findLongestRegisteredExtension is Node's: the longest extension of the
	// file name filename that Module._extensions has a handler for, or .js.
	function findLongestRegisteredExtension(filename) {
		var name = path.basename(filename);
		var currentExtension;
		var index;
		var startIndex = 0;
		while ((index = stringIndexOf(name, '.', startIndex)) !== -1) {
			startIndex = index + 1;
			if (index === 0) continue; // a dotfile, like .gitignore
			currentExtension = stringSlice(name, index);
			if (Module._extensions[currentExtension]) return currentExtension;
		}
		return '.js';
	}
	function trySelfParentPath(parent) {
		if (!parent) return false;
		if (parent.filename) return parent.filename;
		if (parent.id === '<repl>' || parent.id === 'internal/preload') {
			try {
				return p.cwd() + path.sep;
			} catch (_) {
				return false;
			}
		}
		return undefined;
	}
	// trySelf resolves request as a module of the package of parentPath
	// when it names the package, which has exports.
	function trySelf(parentPath, request, conditions) {
		if (!parentPath) return false;
		var pkg = getNearestParentPackageJSON(parentPath);
		if (pkg === undefined || pkg.data.exports === undefined || pkg.data.name === undefined) return false;
		var expansion;
		if (request === pkg.data.name) {
			expansion = '.';
		} else if (stringStartsWith(request, pkg.data.name + '/')) {
			expansion = '.' + stringSlice(request, pkg.data.name.length);
		} else {
			return false;
		}
		return resolveExpansion(expansion, pkg.path, pkg.data, parentPath, conditions);
	}
	function resolveExpansion(expansion, pkgJsonPath, pkgData, parentPath, conditions) {
		var pkgPath = path.dirname(pkgJsonPath);
		try {
			return finalizeEsmResolution(esmResolver().packageExportsResolve(
				filePathToURL(pkgJsonPath), expansion, pkgData, filePathToURL(parentPath), cjsConditionSet(conditions)), parentPath, pkgPath);
		} catch (error) {
			if (error.code === 'ERR_MODULE_NOT_FOUND') throw createEsmNotFoundErr(expansion, pkgPath);
			throw error;
		}
	}
	var EXPORTS_PATTERN = /^((?:@[^/\\%]+\/)?[^./\\%][^/\\%]*)(\/.*)?$/;
	// resolveExports resolves request through the exports of the package it
	// names in the node_modules directory nmPath, if it has exports.
	function resolveExports(nmPath, request, conditions) {
		var match = regExpExec(EXPORTS_PATTERN, request);
		var name = match === null ? undefined : match[1];
		if (!name) return undefined;
		var expansion = match[2] === undefined ? '' : match[2];
		var pkgPath = path.resolve(nmPath, name);
		var pkg = _readPackage(pkgPath);
		if (pkg.exists && pkg.exports != null) {
			try {
				return finalizeEsmResolution(esmResolver().packageExportsResolve(
					filePathToURL(pkgPath + '/package.json'), '.' + expansion, pkg, null, cjsConditionSet(conditions)), null, pkgPath);
			} catch (error) {
				if (error.code === 'ERR_MODULE_NOT_FOUND') throw createEsmNotFoundErr(request, pkgPath + '/package.json');
				throw error;
			}
		}
		return undefined;
	}
	// Module._findPath: the file of request in the first of paths that has
	// it, or false. The conditions of an exports field are Node's
	// (getCjsConditions) unless the caller gives them, a Set.
	function findPath(request, paths, isMain) {
		var conditions = arguments.length > 3 ? arguments[3] : undefined;
		var absoluteRequest = path.isAbsolute(request);
		if (absoluteRequest) {
			paths = [''];
		} else if (!paths || paths.length === 0) {
			return false;
		}
		var cacheKey = request + '\x00' + arrayJoin(paths, '\x00');
		var entry = Module._pathCache[cacheKey];
		if (entry) return entry;
		var exts;
		var last = stringCharCodeAt(request, request.length - 1);
		var trailingSlash = request.length > 0 && (last === 47 || (last === 46 && (
			request.length === 1 ||
			stringCharCodeAt(request, request.length - 2) === 47 ||
			(stringCharCodeAt(request, request.length - 2) === 46 && (
				request.length === 2 ||
				stringCharCodeAt(request, request.length - 3) === 47)))));
		var insidePath = true;
		if (isRelative(request)) {
			var normalizedRequest = path.normalize(request);
			if (stringStartsWith(normalizedRequest, '..')) insidePath = false;
		}
		for (var i = 0; i < paths.length; i++) {
			// Don't search further if the path does not exist.
			var curPath = paths[i];
			if (typeof curPath !== 'string') throw new (resolutionErrors().ERR_INVALID_ARG_TYPE)('paths', 'array of strings', paths);
			if (insidePath && curPath && _stat(curPath) < 1) continue;
			if (!absoluteRequest) {
				var exportsResolved = resolveExports(curPath, request, conditions);
				if (exportsResolved) return exportsResolved;
			}
			var basePath = path.resolve(curPath, request);
			var filename = undefined;
			var rc = _stat(basePath);
			if (!trailingSlash) {
				if (rc === 0) filename = loaderMethods.realpathSync(basePath);
				if (!filename) {
					if (exts === undefined) exts = moduleExtensions();
					filename = tryExtensions(basePath, exts, isMain);
				}
			}
			if (!filename && rc === 1) {
				if (exts === undefined) exts = moduleExtensions();
				filename = tryPackage(basePath, exts, isMain, request);
			}
			if (filename) {
				Module._pathCache[cacheKey] = filename;
				return filename;
			}
		}
		return false;
	}
	// Module._resolveLookupPaths: the paths require looks in for request
	// from the module parent; null for a builtin module.
	function resolveLookupPaths(request, parent) {
		if (normalizeRequirableId(request)) return null;
		// The node_modules directories, for a request that is not relative.
		if (request[0] !== '.' || (request.length > 1 && request[1] !== '.' && request[1] !== '/' && (!isWindows || request[1] !== '\\'))) {
			var paths;
			if (parent && parent.paths && parent.paths.length) {
				paths = arraySlice(modulePaths);
				reflectApply(arrayUnshiftFunction, paths, parent.paths);
			} else {
				paths = modulePaths;
			}
			return paths.length > 0 ? paths : null;
		}
		// A module without a file name, as in the REPL, resolves from the
		// current directory.
		if (!parent || !parent.id || !parent.filename) return ['.'];
		return [path.dirname(parent.filename)];
	}
	// Module._resolveFilename: the file require loads for request from the
	// module parent (or the builtin module id request names). options are
	// those of require.resolve: paths, the directories to resolve from, in
	// place of the parent's, and conditions, a Set.
	function resolveFilename(request, parent, isMain, options) {
		if (normalizeRequirableId(request)) return request;
		var conditions = (options !== undefined && options !== null && options.conditions) || undefined;
		var paths;
		if (typeof options === 'object' && options !== null) {
			if (arrayIsArray(options.paths)) {
				if (isRelative(request)) {
					paths = options.paths;
				} else {
					var fakeParent = new Module('', null);
					paths = [];
					for (var i = 0; i < options.paths.length; i++) {
						fakeParent.paths = Module._nodeModulePaths(options.paths[i]);
						var lookupPaths = Module._resolveLookupPaths(request, fakeParent);
						for (var j = 0; j < lookupPaths.length; j++) {
							if (!arrayIncludes(paths, lookupPaths[j])) arrayPush(paths, lookupPaths[j]);
						}
					}
				}
			} else if (options.paths === undefined) {
				paths = Module._resolveLookupPaths(request, parent);
			} else {
				throw new (resolutionErrors().ERR_INVALID_ARG_VALUE)('options.paths', options.paths);
			}
		} else {
			paths = Module._resolveLookupPaths(request, parent);
		}
		var parentPath = trySelfParentPath(parent);
		if (request[0] === '#' && (parent.filename || parent.id === '<repl>')) {
			var pkg = getNearestParentPackageJSON(parentPath);
			if (pkg !== undefined && pkg.data.imports != null) {
				try {
					return finalizeEsmResolution(esmResolver().packageImportsResolve(
						request, filePathToURL(parentPath), cjsConditionSet(conditions)), parentPath, pkg.path);
				} catch (error) {
					if (error.code === 'ERR_MODULE_NOT_FOUND') throw createEsmNotFoundErr(request);
					throw error;
				}
			}
		}
		// The package of the parent itself, first.
		var selfResolved = trySelf(parentPath, request, conditions);
		if (selfResolved) {
			var cacheKey = request + '\x00' + (paths.length === 1 ? paths[0] : arrayJoin(paths, '\x00'));
			Module._pathCache[cacheKey] = selfResolved;
			return selfResolved;
		}
		var filename = Module._findPath(request, paths, isMain, conditions);
		if (filename) return filename;
		var requireStack = getRequireStack(parent);
		var message = "Cannot find module '" + request + "'";
		if (requireStack.length > 0) message += '\nRequire stack:\n- ' + arrayJoin(requireStack, '\n- ');
		var notFound = new Error(message);
		setOwnProperty(notFound, 'code', 'MODULE_NOT_FOUND');
		setOwnProperty(notFound, 'requireStack', requireStack);
		throw notFound;
	}
	// getRequireStack is Node's: the file names of parent, the module that
	// requires, and of the modules that required it first.
	function getRequireStack(parent) {
		var requireStack = [];
		for (var cursor = parent; cursor; cursor = weakMapGet(moduleFirstParents, cursor)) {
			arrayPush(requireStack, cursor.filename || cursor.id);
		}
		return requireStack;
	}
	// finalizeEsmResolution returns the file of the URL resolved, which an
	// exports or imports field gave.
	function finalizeEsmResolution(resolved, parentPath, pkgPath) {
		if (regExpExec(esmResolver().encodedSepRegEx, resolved) !== null) {
			throw new (resolutionErrors().ERR_INVALID_MODULE_SPECIFIER)(resolved, 'must not include encoded "/" or "\\" characters', parentPath);
		}
		var filename = fileURLToFilePath(resolved);
		var actual = tryFile(filename);
		if (actual) return actual;
		throw createEsmNotFoundErr(filename, pkgPath);
	}
	function createEsmNotFoundErr(request, errorPath) {
		var error = new Error("Cannot find module '" + request + "'");
		error.code = 'MODULE_NOT_FOUND';
		if (errorPath) error.path = errorPath;
		return error;
	}
	// The modules of the global require, for each file name (see
	// globalRequireParent), as Node's [eval] module is for a script.
	var globalRequireParents = { __proto__: null };
	// globalRequireParent returns the module of the global require: the
	// program's entry, the file of __filename, or [eval] in the directory of
	// __dirname or the current one (programReferrer).
	function globalRequireParent() {
		var filename = programReferrer();
		var parent = globalRequireParents[filename];
		if (parent === undefined) {
			parent = new Module(filename, null);
			parent.filename = filename;
			parent.paths = Module._nodeModulePaths(path.dirname(filename));
			globalRequireParents[filename] = parent;
		}
		return parent;
	}

	// The modules of Node's that resolve.js requires and the runtime
	// implements (inspect_lazy.js takes them): the package.json reader, the
	// loader methods and the condition sets of internal/modules/helpers, a
	// CommonJS loader that resolves, for the hints of its errors, and the
	// parts of internal/url and internal/bootstrap/realm the shims there
	// take from the runtime. path is the module as it was at startup, as
	// Node's modules have it.
	ramuneUtilBridge.provideNodeModule('internal/modules/package_json_reader', function() {
		return {
			__proto__: null,
			read: readPackage,
			getNearestParentPackageJSON: getNearestParentPackageJSON,
			getPackageScopeConfig: getPackageScopeConfig,
			getPackageType: getPackageType,
			getPackageJSONURL: getPackageJSONURL
		};
	});
	ramuneUtilBridge.provideNodeModule('internal/modules/helpers', function() {
		return {
			__proto__: null,
			loaderMethods: loaderMethods,
			legacyMainResolveExtensions: ['', '.js', '.json', '.node', '/index.js', '/index.json', '/index.node', './index.js', './index.json', './index.node'],
			legacyMainResolveExtensionsIndexes: {
				__proto__: null,
				kResolvedByMain: 0,
				kResolvedByMainJs: 1,
				kResolvedByMainJson: 2,
				kResolvedByMainNode: 3,
				kResolvedByMainIndexJs: 4,
				kResolvedByMainIndexJson: 5,
				kResolvedByMainIndexNode: 6,
				kResolvedByPackageAndJs: 7,
				kResolvedByPackageAndJson: 8,
				kResolvedByPackageAndNode: 9
			},
			getCjsConditions: function getCjsConditions() { return nodeModule('internal/modules/esm/utils').getCjsConditions(); },
			getCjsConditionsArray: function getCjsConditionsArray() { return nodeModule('internal/modules/esm/utils').getCjsConditionsArray(); }
		};
	});
	ramuneUtilBridge.provideNodeModule('internal/modules/cjs/loader', function() {
		return { __proto__: null, Module: Module };
	});
	ramuneUtilBridge.provideNodeModule('internal/url', function() {
		return {
			__proto__: null,
			domainToASCII: nodeDomainToASCII,
			domainToUnicode: nodeDomainToUnicode,
			urlToHttpOptions: nodeURLToHttpOptions,
			pathToFileURL: nodePathToFileURL,
			fileURLToPath: nodeFileURLToPath,
			fileURLToPathBuffer: nodeFileURLToPathBuffer,
			isURL: isURL
		};
	});
	// The source text of the scripts of the modules the loader compiled, by
	// name, which V8 has and Node's internalBinding('errors') reads.
	ramuneUtilBridge.provideNodeModule('internal/ramune/script_source', function() {
		return { __proto__: null, scriptSource: scriptSource };
	});
	ramuneUtilBridge.provideNodeModule('internal/bootstrap/realm', function() {
		return {
			__proto__: null,
			canBeRequiredWithoutScheme: canBeRequiredWithoutScheme
		};
	});
	// The public modules Node's modules require, as user code has them: os,
	// timers and worker_threads, whose functions a script that replaces them
	// on the module replaces for Node's modules too, as in Node.
	ramuneUtilBridge.provideNodeModule('timers', function() { return builtinModuleExports('timers'); });
	ramuneUtilBridge.provideNodeModule('os', function() { return builtinModuleExports('os'); });
	ramuneUtilBridge.provideNodeModule('worker_threads', function() { return builtinModuleExports('worker_threads'); });

	// builtinModuleExports returns the exports of the builtin module name
	// (one of Node's own, or one of Ramune's), or undefined if there is
	// none.
	function builtinModuleExports(name) {
		if (nodeLibModules[name] === true) return ramuneUtilBridge.requireNode(name);
		return loadBuiltinModule(name);
	}
	// The packages that Dependencies() bundled (bundle.go), which require
	// and import() give by name before they resolve a file, as they give a
	// builtin module: the runtime registers each package with its value
	// once the bundle has run.
	var dependencyModules = { __proto__: null };
	objectDefineProperty(ramuneUtilBridge, 'registerDependency', {
		__proto__: null,
		value: function registerDependency(name, value) { dependencyModules[name] = { exports: value }; },
		writable: false,
		enumerable: false,
		configurable: false
	});
	// dependencyModule returns {exports} of the package request names, if
	// Dependencies() bundled it and no builtin module has the name.
	function dependencyModule(request) {
		var dependency = dependencyModules[request];
		if (dependency === undefined || normalizeRequirableId(request) !== undefined) return undefined;
		return dependency;
	}
	function validateStringArgument(value, name) {
		if (typeof value !== 'string') throw new (resolutionErrors().ERR_INVALID_ARG_TYPE)(name, 'string', value);
	}
	// requireAsyncModule is require's error, from the module parent, for the
	// ES module with top-level await of the file filename, which only
	// import() loads, as for Node's require(esm). The require stack Node's
	// error adds for a parent (internal/modules/helpers, which the lazy
	// graph does not have) is added here.
	function requireAsyncModule(filename, parent) {
		var ERR_REQUIRE_ASYNC_MODULE = nodeModule('internal/errors').codes.ERR_REQUIRE_ASYNC_MODULE;
		var error = new ERR_REQUIRE_ASYNC_MODULE(filename, undefined, undefined);
		if (parent) {
			var requireStack = getRequireStack(parent);
			if (requireStack.length > 0) error.message += '\nRequire stack:\n- ' + arrayJoin(requireStack, '\n- ');
			objectDefineProperty(error, 'requireStack', { __proto__: null, value: requireStack, writable: true, enumerable: false, configurable: true });
		}
		return error;
	}
	// compileModuleFunction compiles code, the compiled code of the module
	// of the file filename, in Node's module wrapper, and returns the
	// module's function: an async function for a module with top-level
	// await. The module's import() calls (internal/importcall) call its
	// import function, whose referrer is the file, and an ES module's
	// import.meta is a call of its import.meta function, whose url is url
	// or, when it is undefined, the file's.
	function compileModuleFunction(code, filename, async, url, esm) {
		var body = 'return ' + (async ? 'async ' : '') + 'function (exports, require, module, __filename, __dirname) {' + code + '\n};';
		var moduleURL = url !== undefined ? url : moduleURLOf(filename);
		var scriptName = esm === true ? moduleURL : filename;
		// The code starts on the script's first line, after the wrapper's
		// text, whose length maps its frames' columns there.
		var prefix = '(function (__IMPORT_BINDING__, __IMPORT_META_BINDING__, __ramuneAwaitMark) { return ' + (async ? 'async ' : '') + 'function (exports, require, module, __filename, __dirname) {';
		var outer = compileFunctionNative(prefix + code + '\n}; })', scriptName, prefix.length);
		if (typeof outer !== 'function') {
			// It does not compile as a script: the Function constructor
			// throws its SyntaxError.
			outer = new functionConstructor('__IMPORT_BINDING__', '__IMPORT_META_BINDING__', '__ramuneAwaitMark', body);
		} else {
			mapSet(compiledScripts, scriptName, outer);
		}
		return outer(importFunction(filename), moduleImportMeta(moduleURL), moduleAwaitMarker(url !== undefined ? url : filename));
	}
	// The scripts of the modules the loader compiled, by name, whose source
	// lines internalBinding('errors') reads as V8 reads a script's
	// (getErrorSourcePositions in inspect_lazy.js, through scriptSource):
	// the function each script evaluates to, whose source text is the
	// script's but for the parentheses around it, or the text of the script
	// that runs the code a replaced Module.wrap made. A name keeps its
	// latest script, as the module cache keeps a file's latest module.
	// On Ekuma, frames show the positions of the source a script was
	// compiled from (sourcemap_runtime.go): its text is that source, or for
	// a module that runs its source as it is, the script's without the
	// wrapper's text before the code on its first line.
	var compiledScripts = new Map();
	function scriptSource(name) {
		var text = sourceTextNative !== undefined ? sourceTextNative(name) : null;
		if (typeof text === 'string') return text;
		var script = mapGet(compiledScripts, name);
		if (typeof script !== 'function') return script;
		script = '(' + reflectApply(functionToString, script, []) + ')';
		return typeof text === 'number' ? stringSlice(script, text) : script;
	}
	// stripBOM is internal/modules/helpers': the source without its byte
	// order mark.
	function stripBOM(content) {
		if (stringCharCodeAt(content, 0) === 0xFEFF) content = stringSlice(content, 1);
		return content;
	}
	// cjsEmplaceModuleCacheEntry is Node's (esm/translators.js): the module
	// of the cache for the file filename, which import() makes if the cache
	// has none (kIsCachedByESMLoader), to load it in place later.
	function cjsEmplaceModuleCacheEntry(filename, parent) {
		var cjsMod = Module._cache[filename];
		if (cjsMod) return cjsMod;
		cjsMod = new Module(filename, parent);
		cjsMod.filename = filename;
		cjsMod.paths = Module._nodeModulePaths(cjsMod.path);
		cjsMod[kIsCachedByESMLoader] = true;
		Module._cache[filename] = cjsMod;
		return cjsMod;
	}
	// cjsPreparseModuleExports returns the Set of the export names of the
	// CommonJS module of the file filename, for import(), as Node's
	// cjsPreparseModuleExports (lib/internal/modules/esm/translators.js)
	// finds them: the names its lexer finds in the module's source, and
	// those of each module the module re-exports (module.exports =
	// require(...), __exportStar(require(...)) and the like) that require
	// would load from a .js file. The names are kept with the module's
	// cache entry, which a module that has none gets, before the re-exports
	// are followed, so a cycle of re-exports ends. imported is true for the
	// module import() loads, false for the modules it re-exports, whose
	// sources Node reads otherwise (see __go_cjs_parse).
	function cjsPreparseModuleExports(filename, imported) {
		var module = cjsEmplaceModuleCacheEntry(filename);
		var exportNames = weakMapGet(moduleExportNames, module);
		if (exportNames !== undefined) return exportNames;
		var parsed = cjsParseNative(filename, imported);
		exportNames = new setConstructor();
		for (var i = 0; i < parsed[0].length; i++) setAdd(exportNames, parsed[0][i]);
		weakMapSet(moduleExportNames, module, exportNames);
		var reexports = parsed[1];
		if (reexports.length) {
			if (module.filename === null || module.filename === undefined) module.filename = filename;
			if (module.paths === null || module.paths === undefined) module.paths = Module._nodeModulePaths(path.dirname(filename));
			for (var j = 0; j < reexports.length; j++) {
				var resolved = resolveReexport(reexports[j], module);
				if (resolved === undefined) continue;
				if (normalizeRequirableId(resolved) === undefined && findLongestRegisteredExtension(resolved) === '.js') {
					setForEach(cjsPreparseModuleExports(resolved, false), function(name) { setAdd(exportNames, name); });
				}
			}
		}
		return exportNames;
	}
	// resolveReexport returns the file require would load for specifier
	// from module, a builtin module's id, or undefined when it does not
	// resolve: a package that Dependencies() bundled has no file.
	function resolveReexport(specifier, module) {
		if (dependencyModule(specifier) !== undefined) return undefined;
		try {
			return resolveForCJS(specifier, module, false, kEmptyLoadOptions).filename;
		} catch (_) {
			return undefined;
		}
	}
	// dlopenDisabledError is the error of Node's process.dlopen when it
	// cannot load addons (src/node_binding.cc), a plain Error with a code.
	function dlopenDisabledError() {
		var error = new Error('Cannot load native addon because loading addons is disabled.');
		error.code = 'ERR_DLOPEN_DISABLED';
		return error;
	}
	if (typeof p.dlopen !== 'function') {
		// Ramune cannot load addons: process.dlopen fails as it does in Node
		// with --no-addons.
		p.dlopen = function dlopen() { throw dlopenDisabledError(); };
	}

	// --- The loader: Module._load and what it calls, translated.
	var kEmptyLoadOptions = objectFreeze({ __proto__: null });
	var kShouldSkipModuleHooks = objectFreeze({ __proto__: null, shouldSkipModuleHooks: true });
	// The file each request of the modules of a directory resolved to.
	var relativeResolveCache = new resolutionMapConstructor();
	// What module.exports was when each module finished loading (Node's
	// kModuleExport), for import().
	var moduleLoadExports = new WeakMap();
	// The modules whose load is for import() ('import'), for a request of an
	// ES module ('link') or of the main module ('main'): an ES module with
	// top-level await evaluates only for these, and require does not take
	// it.
	var moduleLoadKinds = new WeakMap();
	// Node's warning for a property module.exports does not have, read
	// while the module loads in a cycle of requires.
	function emitCircularRequireWarning(prop) {
		p.emitWarning("Accessing non-existent property '" + String(prop) + "' of module exports inside circular dependency");
	}
	// The prototype a plain module.exports gets while its module loads in a
	// cycle, which warns of properties it does not have.
	var CircularRequirePrototypeWarningProxy = new proxyConstructor({}, {
		__proto__: null,
		get: function(target, prop) {
			// __esModule is how transpiled code recognizes an ES module.
			if (prop in target || prop === '__esModule') return target[prop];
			emitCircularRequireWarning(prop);
			return undefined;
		},
		getOwnPropertyDescriptor: function(target, prop) {
			if (reflectApply(objectHasOwnProperty, target, [prop]) || prop === '__esModule') {
				return reflectGetOwnPropertyDescriptor(target, prop);
			}
			emitCircularRequireWarning(prop);
			return undefined;
		}
	});
	// getExportsForCircularRequire returns the exports of a module that is
	// loading, for a require in a cycle. Ramune's ES modules are CommonJS
	// modules that define __esModule (so the check of Node's for an ES
	// module required in a cycle has nothing to check), and Ramune cannot
	// tell a Proxy (util.types.isProxy).
	function getExportsForCircularRequire(module) {
		var exports = module.exports;
		if (exports && objectGetPrototypeOf(exports) === objectPrototype && !exports.__esModule) {
			objectSetPrototypeOf(exports, CircularRequirePrototypeWarningProxy);
		}
		return module.exports;
	}
	// resolveForCJS is Node's resolveForCJSWithHooks without hooks
	// (Ramune has no module.registerHooks()): {url, format, filename} of the
	// module specifier names. A node: specifier names a builtin module, or
	// is an error; require.resolve passes its options as
	// requireResolveOptions, and resolves it as any other.
	function resolveForCJS(specifier, parent, isMain, internalOptions) {
		var requireResolveOptions = internalOptions.requireResolveOptions;
		if (!requireResolveOptions && stringStartsWith(specifier, 'node:')) {
			var normalized = normalizeRequirableId(specifier);
			if (!normalized) throw new (resolutionErrors().ERR_UNKNOWN_BUILTIN_MODULE)(specifier);
			return { __proto__: null, url: specifier, format: 'builtin', filename: normalized };
		}
		var filename = Module._resolveFilename(specifier, parent, isMain, requireResolveOptions).toString();
		return { __proto__: null, url: undefined, format: undefined, filename: filename };
	}
	// Module._load: the exports of the module request names for the module
	// parent, from the cache, or loaded into a new module that the cache
	// keeps (a builtin module's are its own). isMain makes the module the
	// main module. The internal options are Node's (CJSModuleLoadInternalOptions).
	function moduleLoad(request, parent, isMain) {
		var internalOptions = arguments.length > 3 && arguments[3] !== undefined ? arguments[3] : kEmptyLoadOptions;
		var parentPath;
		var relResolveCacheByDir;
		var cachedModule;
		if (parent) {
			// The modules of the directory of parent, by request.
			parentPath = parent.path;
			relResolveCacheByDir = mapGet(relativeResolveCache, parentPath);
			var cachedFilename = relResolveCacheByDir === undefined ? undefined : relResolveCacheByDir[request];
			if (cachedFilename !== undefined) {
				cachedModule = Module._cache[cachedFilename];
				if (cachedModule !== undefined) {
					if (weakMapGet(moduleFormats, cachedModule) === 'module-async') throw requireAsyncModule(cachedFilename, parent);
					updateChildren(parent, cachedModule, true);
					if (!cachedModule.loaded) return getExportsForCircularRequire(cachedModule);
					return cachedModule.exports;
				}
				delete relResolveCacheByDir[request];
			}
		}
		// Ramune: a package that Dependencies() bundled.
		var dependency = dependencyModule(request);
		if (dependency !== undefined) return dependency.exports;
		var resolveResult = internalOptions.resolved !== undefined && internalOptions.resolved !== null ?
			internalOptions.resolved : resolveForCJS(request, parent, isMain, internalOptions);
		var format = resolveResult.format;
		var url = resolveResult.url;
		var filename = resolveResult.filename;
		// A request with the node: scheme loads its builtin module before
		// the cache is checked.
		if (request === url && stringStartsWith(request, 'node:')) {
			var normalized = normalizeRequirableId(request);
			if (normalized) return builtinModuleExports(normalized);
		}
		cachedModule = Module._cache[filename];
		if (cachedModule !== undefined) {
			// Ramune: an ES module with top-level await that import() loaded
			// is in the cache; require does not take it, loaded or not.
			if (weakMapGet(moduleFormats, cachedModule) === 'module-async') throw requireAsyncModule(filename, parent);
			updateChildren(parent, cachedModule, true);
			if (cachedModule.loaded) return cachedModule.exports;
			// A module that is in the cache because import() put it there
			// loads in place the first time; another one is loading, in a
			// cycle.
			if (!cachedModule[kIsCachedByESMLoader]) return getExportsForCircularRequire(cachedModule);
			if (weakMapGet(moduleCircularVisited, cachedModule)) return getExportsForCircularRequire(cachedModule);
			weakMapSet(moduleCircularVisited, cachedModule, true);
		}
		if (canBeRequiredWithoutScheme(filename)) return builtinModuleExports(filename);
		// The constructor adds the module to the children of parent.
		var module = cachedModule || new Module(filename, parent);
		if (!cachedModule) {
			if (isMain) {
				setOwnProperty(p, 'mainModule', module);
				setOwnProperty(module.require, 'main', p.mainModule);
				module.id = '.';
				module[kIsMainSymbol] = true;
				weakMapSet(moduleLoadKinds, module, 'main');
			} else {
				module[kIsMainSymbol] = false;
			}
			Module._cache[filename] = module;
			module[kIsCachedByESMLoader] = false;
			module[kURL] = url;
			module[kFormat] = format;
		} else {
			weakMapSet(moduleLastParents, module, parent);
		}
		if (parent) {
			if (relResolveCacheByDir === undefined) {
				relResolveCacheByDir = { __proto__: null };
				mapSet(relativeResolveCache, parentPath, relResolveCacheByDir);
			}
			relResolveCacheByDir[request] = filename;
		}
		var threw = true;
		try {
			module.load(filename);
			threw = false;
		} finally {
			if (threw) {
				delete Module._cache[filename];
				if (parent !== undefined) {
					if (relResolveCacheByDir !== undefined) delete relResolveCacheByDir[request];
					removeChild(parent, module);
				}
			} else if (module.exports && objectGetPrototypeOf(module.exports) === CircularRequirePrototypeWarningProxy) {
				objectSetPrototypeOf(module.exports, objectPrototype);
			}
		}
		return module.exports;
	}
	// removeChild takes child out of the children of parent.
	function removeChild(parent, child) {
		var children = parent === null || parent === undefined ? undefined : parent.children;
		if (arrayIsArray(children)) {
			var index = arrayIndexOf(children, child);
			if (index !== -1) arraySplice(children, index, 1);
		}
	}
	// wrapModuleLoad is Node's: Module._load, which Node traces on the
	// module.require channel of diagnostics_channel.
	function wrapModuleLoad(request, parent, isMain, options) {
		return Module._load(request, parent, isMain, options);
	}
	// Module.prototype.load: loads the file filename into the module, with
	// the handler of Module._extensions for its extension. An ES module
	// with top-level await (Ramune's) is loaded once its evaluation
	// settles (see _compile).
	function moduleProtoLoad(filename) {
		if (this.loaded) nodeModule('internal/assert')(!this.loaded);
		if (this.filename === null || this.filename === undefined) this.filename = filename;
		if (this.paths === null || this.paths === undefined) this.paths = Module._nodeModulePaths(path.dirname(filename));
		var extension = this[kFormat] !== undefined ? extensionForFormat(this[kFormat]) : findLongestRegisteredExtension(filename);
		Module._extensions[extension](this, filename);
		if (weakMapGet(moduleEvaluations, this) !== undefined) return;
		this.loaded = true;
		weakMapSet(moduleLoadExports, this, this.exports);
	}
	function extensionForFormat(format) {
		if (format === 'addon') return '.node';
		if (format === 'json') return '.json';
		return '.js';
	}
	// Module.prototype.require: the exports of the module id names, for
	// this module.
	function moduleProtoRequire(id) {
		validateStringArgument(id, 'id');
		if (id === '') throw new (resolutionErrors().ERR_INVALID_ARG_VALUE)('id', id, 'must be a non-empty string');
		requireDepth++;
		try {
			return wrapModuleLoad(id, this, false);
		} finally {
			requireDepth--;
		}
	}
	// Module.wrap and Module.wrapper, Node's module wrapper. A module that
	// replaces either (or changes the wrapper) makes the loader compile
	// modules with them.
	var patched = false;
	var wrap = function(script) {
		return Module.wrapper[0] + script + Module.wrapper[1];
	};
	var wrapper = [
		'(function (exports, require, module, __filename, __dirname) { ',
		'\n});'
	];
	var wrapperProxy = new proxyConstructor(wrapper, {
		__proto__: null,
		set: function(target, property, value, receiver) {
			patched = true;
			return reflectSet(target, property, value, receiver);
		},
		defineProperty: function(target, property, descriptor) {
			patched = true;
			return objectDefineProperty(target, property, descriptor);
		}
	});
	// wrapSafe returns the function of the CommonJS module of the file
	// filename, whose code is content (compiled: see _compile). With
	// Node's wrapper, the function is the module wrapper's
	// (compileModuleFunction); with a wrapper code replaced, the script
	// Module.wrap makes of the code is run, as Node runs it, and its
	// completion value is the function. Ramune runs that script with the
	// import function of the module (internal/importcall) in scope.
	function wrapSafe(filename, content) {
		if (patched) {
			var wrapped = Module.wrap(content);
			validateStringArgument(wrapped, 'code');
			var runWrapped = compileFunctionNative('(function (__IMPORT_BINDING__) { return eval(arguments[1]); })', filename);
			var sourceURL = stringReplace(filename, /[\r\n]/g, ' ');
			var script = wrapped + '\n//# sourceURL=' + sourceURL;
			mapSet(compiledScripts, sourceURL, script);
			return runWrapped(importFunction(filename), script);
		}
		return compileModuleFunction(content, filename, false);
	}
	// Module.prototype._compile: compiles and runs content, the source of
	// the file filename, as the module's code. format is that of Node's
	// loader ('commonjs', 'module', 'commonjs-typescript',
	// 'module-typescript', 'typescript', or undefined, which the source
	// tells). __go_module_compile compiles the source: TypeScript to
	// JavaScript, and an ES module to CommonJS, whose static imports are
	// calls of a require function that resolves as import() does
	// (makeImportRequire). An ES module with top-level await evaluates
	// asynchronously, for import() and as the main module; require does
	// not take it.
	function moduleProtoCompile(content, filename, format) {
		return evaluateModuleCode(this, compileModuleSource(content, filename, format, undefined), filename, undefined);
	}
	// compileModuleSource compiles content, the source of a module of the
	// file filename, with __go_module_compile, and returns what it returns,
	// [code, format], or throws the SyntaxError of a source that does not
	// parse. url is the URL of an ES module that is not its file's
	// (urlModule), or undefined.
	function compileModuleSource(content, filename, format, url) {
		var key = url !== undefined ? url : filename;
		var linked = mapGet(linkedCompiles, key);
		if (linked !== undefined && linked[0] === content && linked[1] === format) return linked[2];
		var compiled = moduleCompileNative(content, filename, format, url !== undefined ? url : moduleURLOf(filename));
		if (compiled[1] === 'syntax-error') throw moduleSyntaxError(compiled, filename, content, url);
		mapSet(moduleSources, key, content);
		if (compiled[3] !== undefined) mapSet(moduleAwaitPoints, key, compiled[3]);
		return compiled;
	}
	// A ReferenceError for one of the names a CommonJS module's wrapper binds,
	// which an ES module uses without declaring it, says where the name is
	// not defined, as Node's ModuleJob says it of the errors a module's
	// evaluation throws (lib/internal/modules/esm/module_job.js). The module's
	// own uses of the name took a fresh one (internal/importcall's scope.go),
	// which the engine's message names in its own words.
	var commonJSNameErrorPattern = /^(?:(exports|require|module|__filename|__dirname)\$\d* is not defined|Can't find variable: (exports|require|module|__filename|__dirname)\$\d*)$/;
	var jsFileURLPattern = /\.js(\?[^#]*)?(#.*)?$/;
	function decorateCommonJSNameError(error, filename, url) {
		if (error === null || typeof error !== 'object' || error.name !== 'ReferenceError' || typeof error.message !== 'string') return;
		var match = regExpExec(commonJSNameErrorPattern, error.message);
		if (match === null) return;
		var name = match[1] !== undefined ? match[1] : match[2];
		var message = name + ' is not defined in ES module scope';
		if (name === 'require') message += ', you can use import instead';
		var moduleURL = url !== undefined ? url : moduleURLOf(filename);
		if (stringStartsWith(moduleURL, 'file://') && regExpExec(jsFileURLPattern, moduleURL) !== null) {
			var packageConfig = getPackageScopeConfig(moduleURL);
			if (packageConfig.type === 'module') {
				message += '\nThis file is being treated as an ES module because it has a ' +
					"'.js' file extension and '" + packageConfig.pjsonPath + "' contains " +
					'"type": "module". To treat it as a CommonJS script, rename it ' +
					"to use the '.cjs' file extension.";
			}
		}
		error.message = message;
	}
	// evaluateModuleCode runs compiled, the code of module whose file is
	// filename (compileModuleSource), as Module.prototype._compile does,
	// and returns what the module's function returns. url is as
	// compileModuleSource's.
	function evaluateModuleCode(module, compiled, filename, url) {
		var code = compiled[0];
		var outFormat = compiled[1];
		weakMapSet(moduleFormats, module, outFormat);
		var loadKind = weakMapGet(moduleLoadKinds, module);
		var async = outFormat === 'module-async';
		if (async && loadKind === undefined) throw requireAsyncModule(filename, weakMapGet(moduleLastParents, module));
		var esm = async || outFormat === 'module';
		// An ES module's requested modules evaluate before it, once its
		// graph is linked; it waits for those that evaluate asynchronously.
		var waitFor;
		if (esm) {
			var key = url !== undefined ? url : filename;
			var requests = compiled[2] || [];
			var linked = mapGet(linkedModules, key);
			var linkedHere;
			// A module that compiled to other requests than those linked (its
			// source changed in between, or a require.extensions hook
			// changed it) links again.
			if (linked === undefined || linked[0] !== requests) {
				linkedHere = [];
				try {
					linkModuleGraph(key, filename, requests, async, linkedHere);
				} catch (error) {
					unlinkModules(linkedHere);
					throw error;
				}
			}
			try {
				// Node's hasAsyncGraph: require does not take a module that
				// has a module with top-level await in its graph.
				if (mapGet(linkedAsync, key) === true) {
					weakMapSet(moduleFormats, module, 'module-async');
					if (loadKind === undefined) throw requireAsyncModule(filename, weakMapGet(moduleLastParents, module));
				}
				// The module's exports are its namespace before it evaluates,
				// as an ES module's: a module that imports it in a cycle, and
				// evaluates first, takes them, not a copy (the module's own
				// first statement marks them, and __importStar copies an
				// object without the mark).
				objectDefineProperty(module.exports, '__esModule', { __proto__: null, value: true });
				waitFor = evaluateModuleRequests(module, requests, mapGet(linkedModules, key)[1]);
			} finally {
				if (linkedHere !== undefined) unlinkModules(linkedHere);
			}
		}
		var compiledWrapper = esm ? compileModuleFunction(code, filename, async, url, true) : wrapSafe(filename, code);
		// import() finds the export names of a CommonJS module before it
		// evaluates the module, as Node's createCJSModuleWrap does.
		if (!esm && loadKind === 'import' && weakMapGet(pluginModules, module) !== true) cjsPreparseModuleExports(filename, true);
		var dirname = path.dirname(filename);
		var require = esm ? makeImportRequire(module) : makeRequireFunction(module);
		var exports = module.exports;
		// An ES module's code runs with this undefined (ECMA-262's
		// ModuleEnvironment), a CommonJS module's with its exports.
		var thisValue = esm ? undefined : exports;
		function run() {
			if (requireDepth === 0) statCache = new resolutionMapConstructor();
			module[kIsExecuting] = true;
			try {
				var result = reflectApply(compiledWrapper, thisValue, [exports, require, module, filename, dirname]);
				// An async module's evaluation fails through its Promise.
				if (async) {
					result = reflectApply(modulePromiseThen, result, [undefined, function(error) {
						decorateCommonJSNameError(error, filename, url);
						throw error;
					}]);
				}
				return result;
			} catch (error) {
				if (esm) decorateCommonJSNameError(error, filename, url);
				throw error;
			} finally {
				module[kIsExecuting] = false;
				if (requireDepth === 0) statCache = null;
			}
		}
		if (waitFor !== undefined) {
			// The module evaluates once the modules it waits for have; one
			// of theirs that fails is its failure.
			var evaluation = reflectApply(modulePromiseThen, reflectApply(promiseAll, importPromiseConstructor, [waitFor]), [run]);
			followModuleEvaluation(module, filename, evaluation, loadKind === 'main');
			return undefined;
		}
		if (!async) return run();
		// Register the evaluation before the module body can import its own
		// module. The body's async function starts synchronously, so the
		// evaluation is a Promise whose resolution the body's Promise
		// controls; a cycle back to the module already finds it.
		var resolveStarted, rejectStarted;
		var started = new importPromiseConstructor(function(resolve, reject) { resolveStarted = resolve; rejectStarted = reject; });
		followModuleEvaluation(module, filename, started, loadKind === 'main');
		var result;
		try {
			result = run();
		} catch (error) {
			rejectStarted(error);
			return undefined;
		}
		reflectApply(modulePromiseThen, result, [resolveStarted, rejectStarted]);
		return undefined;
	}

	// --- The module graph of an ES module ---
	//
	// The static imports and re-exports of an ES module, its module
	// requests (importcall.ModuleRequests, which __go_module_compile
	// returns), are require calls of its CommonJS code (makeImportRequire),
	// which would load each module where the code reaches it. As ECMA-262's
	// modules do, the loader instead links the graph of a module it is about
	// to evaluate: it resolves the requests of the module and of each ES
	// module they reach that has not begun to evaluate, validates their
	// import attributes and compiles their sources, so that an error in any
	// of them fails before any of them evaluates (linkModuleGraph). Then the
	// requested modules of each module evaluate before the module, as
	// InnerModuleEvaluation evaluates them: in order and each once, one
	// whose evaluation has begun (in a cycle) as it is. A module with
	// top-level await, or one that waits for such a module, evaluates
	// asynchronously: the modules after it do not wait for it, the module
	// that requested it does (evaluateModuleRequests).

	// For each module whose graph a linkModuleGraph that has not finished
	// linked, by its key (linkModuleGraph): its requests and what they
	// resolved to, [requests, requests resolved], with which it evaluates
	// without linking again; whether its graph has a module with top-level
	// await; and what linkModuleGraph compiled of its source, [source,
	// format, compiled], which compileModuleSource takes when the module
	// compiles the same.
	var linkedModules = new Map();
	var linkedAsync = new Map();
	var linkedCompiles = new Map();
	var mapDelete = uncurryThis(Map.prototype.delete);
	var promiseAll = Promise.all;
	// For each ES module, by specifier, what each of its requests resolved
	// to and the ES module it evaluated to, if any: what its require
	// (makeImportRequire) takes.
	var requestedModules = new WeakMap();
	// linkModuleGraph links the graph of the ES module whose key is key: the
	// module of a file, its path, or that of a URL (data:, or a file's with a
	// query or a fragment), the URL. requests are the module's, resolved from
	// referrer, its module.filename; ownAsync is whether the module has
	// top-level await. It adds the keys it links to added and records, for
	// each, whether its graph has a module with top-level await
	// (linkedAsync), which it returns.
	function linkModuleGraph(key, referrer, requests, ownAsync, added) {
		var resolved = [];
		mapSet(linkedModules, key, [requests, resolved]);
		mapSet(linkedAsync, key, ownAsync);
		arrayPush(added, key);
		var async = ownAsync;
		for (var i = 0; i < requests.length; i++) {
			var request = resolveImport(referrer, requests[i][0]);
			if (request.kind === 'data') loadDataURL(request);
			validateImportAttributes(request.url, request.format, requests[i][1]);
			resolved[i] = request;
			if (linkRequestedModule(request, added)) async = true;
		}
		mapSet(linkedAsync, key, async);
		return async;
	}
	// linkRequestedModule links the module of request, a request of a
	// module whose graph is being linked, unless it is not an ES module or
	// has begun to evaluate, and returns whether its graph has a module with
	// top-level await.
	function linkRequestedModule(request, added) {
		if (request.kind === 'builtin' || request.kind === 'dependency') return false;
		var key, referrer, source, format, existing;
		var url;
		if (request.kind === 'data') {
			// A JSON module, or one Ramune does not load, which fails here.
			if (request.format !== 'module') {
				dataModule(request);
				return false;
			}
			key = url = request.url;
			referrer = key;
			existing = mapGet(urlModules, key);
			format = 'module';
		} else {
			if (request.format === 'json' || stringEndsWith(request.path, '.node')) return false;
			referrer = request.path;
			if (request.suffix !== '') {
				key = url = request.url;
				existing = mapGet(urlModules, key);
			} else {
				key = referrer;
				existing = Module._cache[key];
			}
			// A file that a plugin of Ramune.plugin() loads, or a CommonJS
			// module, has no module requests.
			var resolvePlugin = globalThis.__bunPluginResolve;
			if (typeof resolvePlugin === 'function') {
				var plugin = resolvePlugin(referrer);
				if (plugin && plugin.callback) return false;
			}
			format = fileFormat(referrer);
			if (format === 'commonjs' || format === 'commonjs-typescript') return false;
		}
		if (existing !== undefined) return weakMapGet(moduleFormats, existing) === 'module-async';
		if (mapGet(linkedModules, key) !== undefined) return mapGet(linkedAsync, key) === true;
		source = request.kind === 'data' ? dataModuleSource(request) : moduleReadNative(referrer);
		var compiled = moduleCompileNative(source, referrer, format, url !== undefined ? url : moduleURLOf(referrer));
		if (compiled[1] === 'syntax-error') throw moduleSyntaxError(compiled, referrer, source, url);
		mapSet(linkedCompiles, key, [source, format, compiled]);
		if (compiled[1] !== 'module' && compiled[1] !== 'module-async') {
			arrayPush(added, key);
			return false;
		}
		return linkModuleGraph(key, referrer, compiled[2] || [], compiled[1] === 'module-async', added);
	}
	// unlinkModules forgets what a linkModuleGraph recorded for the modules
	// whose keys are keys, once their modules evaluated or failed.
	function unlinkModules(keys) {
		for (var i = 0; i < keys.length; i++) {
			mapDelete(linkedModules, keys[i]);
			mapDelete(linkedAsync, keys[i]);
			mapDelete(linkedCompiles, keys[i]);
		}
	}
	// evaluateModuleRequests evaluates the modules of requests, the
	// requests of module, an ES module, which resolved to resolved
	// (linkModuleGraph), in order, and returns the Promises of the
	// evaluations it has to wait for, or undefined.
	function evaluateModuleRequests(module, requests, resolved) {
		var modules = new Map();
		var waitFor;
		for (var i = 0; i < requests.length; i++) {
			var request = resolved[i];
			var requested = evaluateRequestedModule(request, module);
			if (requested !== undefined) {
				var parentKey = moduleKeyOf(module);
				var childKey = moduleKeyOf(requested);
				var parents = mapGet(moduleStaticParents, childKey);
				if (parents === undefined) {
					parents = new Map();
					mapSet(moduleStaticParents, childKey, parents);
				}
				mapSet(parents, parentKey, true);
			}
			var format = requested === undefined ? undefined : weakMapGet(moduleFormats, requested);
			mapSet(modules, requests[i][0], [request, format === 'module' || format === 'module-async' ? requested : undefined]);
			if (requested === undefined) continue;
			var evaluation = weakMapGet(moduleEvaluations, requested);
			if (evaluation === undefined) continue;
			if (waitFor === undefined) waitFor = [];
			arrayPush(waitFor, evaluation);
		}
		weakMapSet(requestedModules, module, modules);
		return waitFor;
	}
	// evaluateRequestedModule evaluates the module of request, a request of
	// the ES module parent, unless it has begun to, and returns it; or
	// undefined for a builtin module, a dependency of Ramune.Dependencies or
	// a JSON or addon file, which parent's require loads.
	function evaluateRequestedModule(request, parent) {
		if (request.kind === 'builtin' || request.kind === 'dependency') return undefined;
		if (request.kind === 'data') {
			loadDataURL(request);
			return dataModule(request);
		}
		if (request.format === 'json' || stringEndsWith(request.path, '.node')) return undefined;
		if (request.suffix !== '') {
			var moduleOfURL = urlModule(request);
			if (moduleOfURL !== undefined) return moduleOfURL;
		}
		return loadModuleForImport(request.path, parent, 'link')[0];
	}
	// moduleSyntaxError returns the SyntaxError of content, the source of the
	// module of the file filename, which does not parse: compiled is what
	// __go_module_compile returns for it, [message, 'syntax-error', line,
	// startColumn, endColumn, esm]. As Node does for a module's (its
	// AppendExceptionLine), the error has the arrow that an uncaught one
	// prints above itself (errorArrow), which names an ES module by its URL
	// (url, when it is not its file's) and a CommonJS one by its path.
	var syntaxErrorConstructor = SyntaxError;
	function moduleSyntaxError(compiled, filename, content, url) {
		var error = new syntaxErrorConstructor(compiled[0]);
		var resourceName = filename;
		if (compiled[5] === true) resourceName = url !== undefined ? url : moduleURLOf(filename);
		setErrorArrow(error, resourceName, content, compiled[2], compiled[3], compiled[4]);
		return error;
	}
	// The arrows of errors: where in the source of a script an error is, as
	// Node's arrow_message_private_symbol holds it for an error V8 reports.
	var errorArrows = new WeakMap();
	var arrowLineTerminator = /\r\n?|[\n\u2028\u2029]/;
	// setErrorArrow gives error the arrow of the line (from 1) of source,
	// the source of the script resourceName, with carets under the columns
	// [startColumn, endColumn): Node's GetErrorSource (src/node_errors.cc),
	// whose columns are V8's.
	function setErrorArrow(error, resourceName, source, line, startColumn, endColumn) {
		var lines = stringSplit(source, arrowLineTerminator);
		var sourceLine = line >= 1 && line <= lines.length ? lines[line - 1] : '';
		var arrow = resourceName + ':' + line + '\n' + sourceLine + '\n';
		if (startColumn <= endColumn && startColumn >= 0 && endColumn <= sourceLine.length) {
			var underline = '';
			for (var i = 0; i < startColumn; i++) underline += sourceLine[i] === '\t' ? '\t' : ' ';
			for (var j = startColumn; j < endColumn; j++) underline += '^';
			arrow += underline + '\n';
		}
		weakMapSet(errorArrows, error, arrow);
	}
	// errorArrow returns the arrow of error, or undefined.
	function errorArrow(error) {
		if (error === null || (typeof error !== 'object' && typeof error !== 'function')) return undefined;
		var arrow = weakMapGet(errorArrows, error);
		if (arrow !== undefined) return arrow;
		// A runtime error has no private arrow as one V8 parses has. Make
		// Node's report shape from its first frame in one of the loader's
		// scripts, whose positions are in the text scriptSource gives: the
		// source's on Ekuma, the compiled script's on JavaScriptCore.
		var stack = error.stack;
		if (typeof stack !== 'string') return undefined;
		var stackLines = stringSplit(stack, '\n');
		for (var i = 0; i < stackLines.length; i++) {
			var frame = stringReplace(stackLines[i], /^\s+|\s+$/g, '');
			var resourceStart = -1;
			if (stringStartsWith(frame, 'at ')) resourceStart = 3;
			else {
				var atSign = stringIndexOf(frame, '@');
				if (atSign >= 0) resourceStart = atSign + 1;
			}
			if (resourceStart < 0) continue;
			var close = stringEndsWith(frame, ')') ? frame.length - 1 : frame.length;
			var before = frame;
			var lineText = '';
			var columnText = '';
			var pos = close;
			while (pos > 0 && frame.charAt(pos - 1) >= '0' && frame.charAt(pos - 1) <= '9') { columnText = frame.charAt(pos - 1) + columnText; pos--; }
			if (pos === 0 || frame.charAt(pos - 1) !== ':') continue;
			pos--;
			while (pos > 0 && frame.charAt(pos - 1) >= '0' && frame.charAt(pos - 1) <= '9') { lineText = frame.charAt(pos - 1) + lineText; pos--; }
			if (pos === 0 || frame.charAt(pos - 1) !== ':' || lineText === '' || columnText === '') continue;
			var resource = stringSlice(frame, resourceStart, pos - 1);
			var paren = stringLastIndexOf(resource, '(');
			if (paren >= 0) resource = stringSlice(resource, paren + 1);
			if (!stringStartsWith(resource, 'file:') && !stringStartsWith(resource, 'data:')) continue;
			var source = scriptSource(resource);
			if (source === undefined) continue;
			var line = parseInt(lineText, 10);
			var column = parseInt(columnText, 10) - 1;
			var fake = { __proto__: null };
			setErrorArrow(fake, resource, source, line, column, column + 1);
			return errorArrow(fake);
		}
		return undefined;
	}
	// followModuleEvaluation keeps the Promise of the evaluation of module,
	// an ES module with top-level await, until it settles: the module is
	// loaded then, or leaves the cache. The main module's rejection is
	// uncaught, as Node's ESM loader reports an entry's.
	var moduleSources = new Map();
	var moduleAwaitPoints = new Map();
	var moduleStaticParents = new Map();
	var pendingAsyncModuleKeys = new Map();
	function moduleAwaitMarker(key) {
		return function(line, column) {
			mapSet(moduleAwaitPoints, key, [line, column]);
		};
	}
	function moduleKeyOf(module) {
		var url = module[kURL];
		return typeof url === 'string' ? url : module.filename;
	}
	function rememberAsyncModule(module, evaluation) {
		var key = moduleKeyOf(module);
		mapSet(pendingAsyncModuleKeys, key, true);
		reflectApply(modulePromiseThen, evaluation, [function() { mapDelete(pendingAsyncModuleKeys, key); }, function() { mapDelete(pendingAsyncModuleKeys, key); }]);
	}
	function followModuleEvaluation(module, filename, evaluation, isMain) {
		weakMapSet(moduleEvaluations, module, evaluation);
		rememberAsyncModule(module, evaluation);
		reflectApply(modulePromiseThen, evaluation, [function() {
			weakMapDelete(moduleEvaluations, module);
			module.loaded = true;
			weakMapSet(moduleLoadExports, module, module.exports);
		}, function(reason) {
			weakMapDelete(moduleEvaluations, module);
			if (Module._cache[filename] === module) delete Module._cache[filename];
			var url = module[kURL];
			if (typeof url === 'string' && mapGet(urlModules, url) === module) urlModulesDelete(urlModules, url);
			removeChild(weakMapGet(moduleLastParents, module), module);
			if (isMain) webEvents.reportException(reason);
		}]);
	}
	// loadSource is Node's: the source of the module's file, read as
	// fs.readFileSync(filename, 'utf8') reads it.
	function loadSource(mod, filename, formatFromNode) {
		if (mod[kFormat] === undefined) mod[kFormat] = formatFromNode;
		// The module of a graph being linked evaluates the source that
		// linkModuleGraph read, as Node's loader evaluates what it loaded for
		// the link, without reading the file again.
		var linked = mapGet(linkedCompiles, filename);
		var source = linked !== undefined && linked[1] === formatFromNode ? linked[0] : moduleReadNative(filename);
		return { __proto__: null, source: source, format: formatFromNode };
	}
	// pluginLoad returns what the first plugin of Ramune.plugin()
	// (buncompat.go) whose filter matches filename gives for its module:
	// {exports} or {contents, loader}, or undefined.
	function pluginLoad(filename) {
		var resolvePlugin = globalThis.__bunPluginResolve;
		if (typeof resolvePlugin !== 'function') return undefined;
		var plugin = resolvePlugin(filename);
		if (!plugin || !plugin.callback) return undefined;
		return plugin.callback({ path: filename, loader: plugin.loader || 'js' });
	}
	// typeFromPackageJSON is the type field of the package.json nearest
	// filename.
	function typeFromPackageJSON(filename) {
		var pkg = getNearestParentPackageJSON(filename);
		return pkg === undefined ? undefined : pkg.data.type;
	}
	// Module._extensions['.js'], which loads the files of every extension
	// that has no handler of its own, with the format of Node's loader:
	// that of the extension, and of a .js, .ts or extensionless file the
	// type of its package. Ramune also loads .tsx files, as .ts files.
	// A plugin of Ramune.plugin() whose filter matches the file gives its
	// exports, or its code.
	var extensionJS = function(module, filename) {
		var pluginResult = pluginLoad(filename);
		if (pluginResult && pluginResult.exports) {
			weakMapSet(pluginModules, module, true);
			module.exports = pluginResult.exports;
			return;
		}
		if (pluginResult && pluginResult.contents) {
			weakMapSet(pluginModules, module, true);
			var loader = pluginResult.loader;
			module._compile(pluginResult.contents, filename, loader === 'ts' || loader === 'tsx' ? 'typescript' : undefined);
			return;
		}
		var format = fileFormat(filename);
		var loaded = loadSource(module, filename, format);
		module._compile(loaded.source, filename, loaded.format);
	};
	// fileFormat returns the format of Node's loader for the file filename,
	// which Module._extensions['.js'] loads: that of its extension, or of a
	// .js, .ts or extensionless file the type of its package, or undefined
	// where the source tells.
	function fileFormat(filename) {
		var format;
		var typeFromPjson;
		if (stringEndsWith(filename, '.cjs')) {
			format = 'commonjs';
		} else if (stringEndsWith(filename, '.mjs')) {
			format = 'module';
		} else if (stringEndsWith(filename, '.js')) {
			typeFromPjson = typeFromPackageJSON(filename);
			if (typeFromPjson === 'module' || typeFromPjson === 'commonjs' || !typeFromPjson) format = typeFromPjson;
		} else if (stringEndsWith(filename, '.mts')) {
			format = 'module-typescript';
		} else if (stringEndsWith(filename, '.cts')) {
			format = 'commonjs-typescript';
		} else if (stringEndsWith(filename, '.ts') || stringEndsWith(filename, '.tsx')) {
			typeFromPjson = typeFromPackageJSON(filename);
			if (typeFromPjson === 'module') {
				format = 'module-typescript';
			} else if (typeFromPjson === 'commonjs') {
				format = 'commonjs-typescript';
			} else {
				format = 'typescript';
			}
		} else if (path.extname(filename) === '') {
			typeFromPjson = typeFromPackageJSON(filename);
			if (typeFromPjson === 'commonjs' || typeFromPjson === 'module') format = typeFromPjson;
		}
		return format;
	}
	// Module._extensions['.json']: the module's exports are the file's JSON.
	var extensionJSON = function(module, filename) {
		var content = loadSource(module, filename, 'json').source;
		try {
			setOwnProperty(module, 'exports', jsonParse(stripBOM(content)));
		} catch (err) {
			err.message = filename + ': ' + err.message;
			throw err;
		}
	};
	// Module._extensions['.node']: an addon, which process.dlopen loads.
	var extensionNode = function(module, filename) {
		return p.dlopen(module, filename);
	};
	// requireResolve is require.resolve(request, options) of the module mod.
	function requireResolve(mod, request, options) {
		validateStringArgument(request, 'request');
		var resolved = resolveForCJS(request, mod, false, {
			__proto__: null,
			shouldSkipModuleHooks: false,
			requireResolveOptions: options === undefined || options === null ? {} : options
		});
		if (resolved.url === request && stringStartsWith(request, 'node:')) return resolved.url;
		return resolved.filename;
	}
	// makeRequireFunction is Node's (internal/modules/helpers): the require
	// function of the module mod, which calls its require method.
	function makeRequireFunction(mod) {
		if (!(mod instanceof Module)) throw new (resolutionErrors().ERR_INVALID_ARG_TYPE)('mod', 'Module', mod);
		function require(path) {
			return mod.require(path);
		}
		function resolve(request, options) {
			return requireResolve(mod, request, options);
		}
		require.resolve = resolve;
		function paths(request) {
			validateStringArgument(request, 'request');
			return Module._resolveLookupPaths(request, mod);
		}
		resolve.paths = paths;
		setOwnProperty(require, 'main', p.mainModule);
		require.extensions = Module._extensions;
		require.cache = Module._cache;
		return require;
	}
	// makeImportRequire returns the require function of the module of an
	// ES module, which Ramune compiles to CommonJS, so that the module's
	// static imports are calls of it: it resolves as import() does
	// (resolveImport), with the import conditions, and loads files through
	// Module._load, as Node's ESM loader loads the CommonJS modules an ES
	// module imports (Ramune's ES modules too). Its other properties are
	// those of require.
	function makeImportRequire(module) {
		var commonJSRequire = makeRequireFunction(module);
		function require(specifier) {
			validateStringArgument(specifier, 'id');
			if (specifier === '') throw new (resolutionErrors().ERR_INVALID_ARG_VALUE)('id', specifier, 'must be a non-empty string');
			var requested = weakMapGet(requestedModules, module);
			var linked = requested === undefined ? undefined : mapGet(requested, specifier);
			if (linked !== undefined && linked[1] !== undefined) return linked[1].exports;
			var request = linked !== undefined ? linked[0] : resolveImport(module.filename, specifier);
			if (request.kind === 'builtin') return builtinModuleExports(request.id);
			if (request.kind === 'dependency') return request.exports;
			if (request.kind === 'data') return dataModuleExports(request);
			if (request.suffix !== '') {
				var moduleOfURL = urlModule(request);
				if (moduleOfURL !== undefined) return urlModuleExports(moduleOfURL, request.url);
			}
			return wrapModuleLoad(request.path, module, false, kShouldSkipModuleHooks);
		}
		require.resolve = commonJSRequire.resolve;
		setOwnProperty(require, 'main', p.mainModule);
		require.extensions = Module._extensions;
		require.cache = Module._cache;
		return require;
	}
	// module.createRequire(filename) is Node's: the require function of a
	// module of the file filename, a file URL or an absolute path (of a
	// directory, when it ends in a separator).
	function createRequireFromPath(filename, fileURL) {
		var trailingSlash = stringEndsWith(filename, '/') || (isWindows && stringEndsWith(filename, '\\'));
		var proxyPath = trailingSlash ? path.join(filename, 'noop.js') : filename;
		var m = new Module(proxyPath);
		m.filename = proxyPath;
		if (fileURL !== undefined) m[kURL] = fileURL.href;
		m.paths = Module._nodeModulePaths(m.path);
		return makeRequireFunction(m);
	}
	var createRequireError = 'must be a file URL object, file URL string, or absolute path string';
	function createRequire(filenameOrURL) {
		var filepath;
		var fileURL;
		if (isURL(filenameOrURL) || (typeof filenameOrURL === 'string' && !path.isAbsolute(filenameOrURL))) {
			try {
				fileURL = new fileURLConstructor(filenameOrURL);
				filepath = fileURLToFilePath(fileURL);
			} catch (_) {
				throw new (resolutionErrors().ERR_INVALID_ARG_VALUE)('filename', filenameOrURL, createRequireError);
			}
		} else if (typeof filenameOrURL !== 'string') {
			throw new (resolutionErrors().ERR_INVALID_ARG_VALUE)('filename', filenameOrURL, createRequireError);
		} else {
			filepath = filenameOrURL;
		}
		return createRequireFromPath(filepath, fileURL);
	}
	// The ids of Node v26.14.0's builtin modules (BuiltinModule's
	// getAllBuiltinModuleIds); module.builtinModules has those require
	// loads in Ramune, and module.isBuiltin takes those.
	var nodeBuiltinModuleIds = [
		'_http_agent', '_http_client', '_http_common', '_http_incoming', '_http_outgoing', '_http_server',
		'_tls_common', '_tls_wrap', 'assert', 'assert/strict', 'async_hooks', 'buffer', 'child_process',
		'cluster', 'console', 'constants', 'crypto', 'dgram', 'diagnostics_channel', 'dns', 'dns/promises',
		'domain', 'events', 'fs', 'fs/promises', 'http', 'http2', 'https', 'inspector', 'inspector/promises',
		'module', 'net', 'os', 'path', 'path/posix', 'path/win32', 'perf_hooks', 'process', 'punycode',
		'querystring', 'readline', 'readline/promises', 'repl', 'stream', 'stream/consumers',
		'stream/promises', 'stream/web', 'string_decoder', 'sys', 'timers', 'timers/promises', 'tls',
		'trace_events', 'tty', 'url', 'util', 'util/types', 'v8', 'vm', 'wasi', 'worker_threads', 'zlib',
		'node:ffi', 'node:sea', 'node:sqlite', 'node:test', 'node:test/reporters'
	];
	var nodeBuiltinModuleIdSet = { __proto__: null };
	for (var nodeBuiltinIndex = 0; nodeBuiltinIndex < nodeBuiltinModuleIds.length; nodeBuiltinIndex++) {
		nodeBuiltinModuleIdSet[nodeBuiltinModuleIds[nodeBuiltinIndex]] = true;
	}
	function allBuiltinModuleIds() {
		var ids = [];
		for (var i = 0; i < nodeBuiltinModuleIds.length; i++) {
			if (normalizeRequirableId(nodeBuiltinModuleIds[i]) !== undefined) arrayPush(ids, nodeBuiltinModuleIds[i]);
		}
		return ids;
	}
	// The builtinModules array the runtime made last. A builtin module that
	// an install step registers after the loader is set up (dns, vm,
	// dgram, ...) makes a new one, while code has not replaced it.
	var currentBuiltinModules;
	function refreshBuiltinModules(name) {
		if (currentBuiltinModules === undefined || Module.builtinModules !== currentBuiltinModules) return;
		if (nodeBuiltinModuleIdSet[name] !== true || arrayIncludes(currentBuiltinModules, name)) return;
		currentBuiltinModules = objectFreeze(allBuiltinModuleIds());
		Module.builtinModules = currentBuiltinModules;
	}
	// module.isBuiltin(moduleName): whether moduleName names one of Node's
	// builtin modules that require loads.
	function isBuiltin(moduleName) {
		if (typeof moduleName !== 'string') return false;
		if (nodeBuiltinModuleIdSet[moduleName] === true) return normalizeRequirableId(moduleName) !== undefined;
		if (!stringStartsWith(moduleName, 'node:')) return false;
		var id = stringSlice(moduleName, 5);
		if (nodeBuiltinModuleIdSet[id] !== true && nodeBuiltinModuleIdSet[moduleName] !== true) return false;
		return isBuiltinModule(id);
	}
	// Module._initPaths: the directories bare requests look in last, from
	// NODE_PATH, the home directory and the runtime's prefix.
	function initPaths() {
		var homeDir = isWindows ? p.env.USERPROFILE : safeGetenv('HOME');
		var nodePath = isWindows ? p.env.NODE_PATH : safeGetenv('NODE_PATH');
		var execPath = typeof p.execPath === 'string' ? p.execPath : '';
		var prefixDir = isWindows ? path.resolve(execPath, '..') : path.resolve(execPath, '..', '..');
		var paths = [path.resolve(prefixDir, 'lib', 'node')];
		if (homeDir) {
			reflectApply(arrayUnshiftFunction, paths, [path.resolve(homeDir, '.node_libraries')]);
			reflectApply(arrayUnshiftFunction, paths, [path.resolve(homeDir, '.node_modules')]);
		}
		if (nodePath) reflectApply(arrayUnshiftFunction, paths, arrayFilter(stringSplit(nodePath, path.delimiter), Boolean));
		modulePaths = paths;
		Module.globalPaths = arraySlice(modulePaths);
	}
	// Module._preloadModules: requires each of requests (Node's --require)
	// from a module in the current directory.
	function preloadModules(requests) {
		if (!arrayIsArray(requests)) return;
		isPreloading = true;
		var parent = new Module('internal/preload', null);
		try {
			parent.paths = Module._nodeModulePaths(p.cwd());
		} catch (e) {
			if (e.code !== 'ENOENT') {
				isPreloading = false;
				throw e;
			}
		}
		for (var n = 0; n < requests.length; n++) parent.require(requests[n]);
		isPreloading = false;
	}
	// Module.runMain is run_main.js's executeUserEntryPoint: it loads the
	// file main as the main module. Ramune's ES modules load through the
	// CommonJS loader (see _compile).
	function executeUserEntryPoint() {
		var main = arguments.length > 0 && arguments[0] !== undefined ? arguments[0] : p.argv[1];
		wrapModuleLoad(main, null, true);
	}
	// module.syncBuiltinESMExports: what code changed on the exports of a
	// builtin module becomes the namespace's that import() gave for it.
	function syncBuiltinESMExports() {
		for (var i = 0; i < builtinFacades.length; i++) {
			var facade = builtinFacades[i];
			for (var j = 0; j < facade.names.length; j++) {
				var name = facade.names[j];
				facade.values[name] = reflectApply(objectHasOwnProperty, facade.exports, [name]) ? facade.exports[name] : undefined;
			}
		}
	}
	// The compile cache of module.enableCompileCache is V8's, which Ramune
	// does not have: it stays disabled, as NODE_DISABLE_COMPILE_CACHE
	// leaves it in Node.
	var compileCacheStatus = objectFreeze({ __proto__: null, FAILED: 0, ENABLED: 1, ALREADY_ENABLED: 2, DISABLED: 3 });
	function enableCompileCache(options) {
		return { status: compileCacheStatus.DISABLED, message: 'Disabled because Ramune has no compile cache' };
	}
	function flushCompileCache() {}
	function getCompileCacheDir() {
		return undefined;
	}
	// module.findPackageJSON(specifier, base) is Node's
	// (package_json_reader.js): the package.json of the package specifier
	// names, or of the module it resolves to, from base.
	var urlCanParse = fileURLConstructor.canParse;
	function findPackageJSON(specifier) {
		var base = arguments.length > 1 && arguments[1] !== undefined ? arguments[1] : 'data:';
		if (arguments.length === 0) throw new (resolutionErrors().ERR_MISSING_ARGS)('specifier');
		if (typeof specifier === 'symbol') validateStringArgument(specifier, 'specifier');
		try {
			specifier = String(specifier);
		} catch (_) {
			validateStringArgument(specifier, 'specifier');
		}
		var parentURL = base;
		if (!isURL(base)) {
			validateStringArgument(base, 'base');
			parentURL = path.isAbsolute(base) ? filePathToURL(base) : new fileURLConstructor(base);
		}
		if (specifier && specifier[0] !== '.' && specifier[0] !== '/' && !reflectApply(urlCanParse, fileURLConstructor, [specifier])) {
			return getPackageJSONURL(specifier, parentURL).packageJSONPath;
		}
		var resolvedTarget;
		try {
			resolvedTarget = esmResolver().defaultResolve(specifier, { parentURL: String(parentURL) }).url;
		} catch (err) {
			if (err.code === 'ERR_UNSUPPORTED_DIR_IMPORT') {
				resolvedTarget = err.url;
			} else {
				throw err;
			}
		}
		var pkg = getNearestParentPackageJSON(fileURLToFilePath(resolvedTarget));
		return pkg === undefined ? undefined : pkg.path;
	}
	// A function that Node defines by assignment to a property has no name.
	function anonymous(fn) {
		objectDefineProperty(fn, 'name', { __proto__: null, value: '' });
		return fn;
	}

	// Module's properties, in Node's order.
	objectDefineProperty(Module, '_stat', {
		__proto__: null,
		get: function get() { return _stat; },
		set: function set(stat) {
			nodeModule('internal/util').emitExperimentalWarning('Module._stat');
			_stat = stat;
			return true;
		},
		configurable: true
	});
	Module._cache = { __proto__: null };
	Module._pathCache = { __proto__: null };
	Module._extensions = { __proto__: null };
	Module.globalPaths = [];
	objectDefineProperty(Module, 'wrap', {
		__proto__: null,
		get: function get() { return wrap; },
		set: function set(value) {
			patched = true;
			wrap = value;
		}
	});
	objectDefineProperty(Module, 'wrapper', {
		__proto__: null,
		get: function get() { return wrapperProxy; },
		set: function set(value) {
			patched = true;
			wrapperProxy = value;
		}
	});
	objectDefineProperty(Module.prototype, 'isPreloading', {
		__proto__: null,
		get: function get() { return isPreloading; }
	});
	// module.parent is the module that required the module first
	// (deprecated: DEP0144, which Node reports with --pending-deprecation).
	objectDefineProperty(Module.prototype, 'parent', {
		__proto__: null,
		get: objectDefineProperty(function() { return weakMapGet(moduleFirstParents, this); }, 'name', { __proto__: null, value: 'deprecated' }),
		set: objectDefineProperty(function(value) { weakMapSet(moduleFirstParents, this, value); }, 'name', { __proto__: null, value: 'deprecated' })
	});
	Module.isBuiltin = isBuiltin;
	objectDefineProperty(Module, '_readPackage', {
		__proto__: null,
		get: function get() { return _readPackage; },
		set: function set(readPackage) {
			nodeModule('internal/util').emitExperimentalWarning('Module._readPackage');
			_readPackage = readPackage;
			return true;
		},
		configurable: true
	});
	Module._findPath = anonymous(findPath);
	Module._nodeModulePaths = anonymous(nodeModulePaths);
	Module._resolveLookupPaths = anonymous(resolveLookupPaths);
	Module._load = anonymous(moduleLoad);
	Module._resolveFilename = anonymous(resolveFilename);
	Module.prototype.load = anonymous(moduleProtoLoad);
	Module.prototype.require = anonymous(moduleProtoRequire);
	Module.prototype._compile = anonymous(moduleProtoCompile);
	Module._extensions['.js'] = extensionJS;
	Module._extensions['.json'] = extensionJSON;
	Module._extensions['.node'] = extensionNode;
	Module.createRequire = createRequire;
	Module._initPaths = anonymous(initPaths);
	Module._preloadModules = anonymous(preloadModules);
	Module.syncBuiltinESMExports = syncBuiltinESMExports;
	objectDefineProperty(Module.prototype, 'constructor', {
		__proto__: null,
		get: function get() { return Module; },
		configurable: false,
		enumerable: false
	});
	Module.Module = Module;
	// What Node's initializeCJS adds.
	currentBuiltinModules = objectFreeze(allBuiltinModuleIds());
	Module.builtinModules = currentBuiltinModules;
	Module._initPaths();
	Module.runMain = executeUserEntryPoint;
	// What lib/module.js adds. Ramune has no module.register(),
	// module.registerHooks(), stripTypeScriptTypes or source map support.
	Module.constants = objectFreeze({ __proto__: null, compileCacheStatus: compileCacheStatus });
	Module.enableCompileCache = enableCompileCache;
	Module.findPackageJSON = findPackageJSON;
	Module.flushCompileCache = flushCompileCache;
	Module.getCompileCacheDir = getCompileCacheDir;
	_modules['module'] = Module;

	// The global require, of code that is in no module (Runtime.Exec and
	// Eval, a program's scripts): the require of the module
	// globalRequireParent gives, which resolves from the program's entry,
	// the file of __filename or [eval] (programReferrer).
	function makeGlobalRequire() {
		function require(id) {
			return globalRequireParent().require(id);
		}
		function resolve(request, options) {
			return requireResolve(globalRequireParent(), request, options);
		}
		require.resolve = resolve;
		function paths(request) {
			validateStringArgument(request, 'request');
			return Module._resolveLookupPaths(request, globalRequireParent());
		}
		resolve.paths = paths;
		setOwnProperty(require, 'main', p.mainModule);
		require.extensions = Module._extensions;
		require.cache = Module._cache;
		return require;
	}
	globalThis.require = makeGlobalRequire();

	// --- import(): ECMAScript's ImportCall, as Node's ESM loader runs it for
	// CommonJS modules and scripts (lib/internal/modules/esm). Neither
	// engine loads a module for import() in a script, so each import() call
	// is a call of an import function (internal/importcall): a module's
	// wrapper binds its own, whose referrer is the module, and the global
	// one is the program's, for its scripts. A file's module loads through
	// the CommonJS loader, as Node's ESM loader loads a CommonJS module
	// (Module._load, into the module it puts in the cache first); Ramune's
	// ES modules, which it compiles to CommonJS, load the same way, and the
	// import() of one with top-level await waits for its evaluation. A JSON
	// module shares require's cache, as in Node. The result is a module namespace object
	// (moduleNamespace), cached for each URL and type, as Node's module
	// jobs are: one whose evaluation threw rejects again.
	var importPromiseResolve = Promise.resolve;
	var importPromiseReject = Promise.reject;
	var importPromiseConstructor = Promise;
	var typeErrorConstructor = TypeError;
	var objectIs = Object.is;
	var objectPreventExtensions = Object.preventExtensions;
	var reflectOwnKeys = Reflect.ownKeys;
	var reflectDefineProperty = Reflect.defineProperty;
	var reflectDeleteProperty = Reflect.deleteProperty;
	var symbolToStringTag = Symbol.toStringTag;
	var arraySort = uncurryThis(Array.prototype.sort);
	var markModuleNamespace = ramuneUtilBridge.markModuleNamespace;
	delete ramuneUtilBridge.markModuleNamespace;
	var importCache = new Map();
	function importErrors() { return nodeModule('internal/errors').codes; }
	function isObjectLike(value) {
		return (typeof value === 'object' && value !== null) || typeof value === 'function';
	}

	// importFunction returns the import function of the module or script
	// whose file name is referrer.
	function importFunction(referrer) {
		return function(specifier, options) {
			return importModule(referrer, specifier, options);
		};
	}

	// --- import.meta ---
	//
	// An ES module reads import.meta through a function that its code calls
	// in place of each import.meta (internal/importcall) and that the
	// module's wrapper, or a program's entry function, binds. It returns
	// the module's import.meta object, which it makes on first use, as
	// Node's DefaultImportMetaObjectInitializer (src/module_wrap.cc) makes
	// it: an object with no prototype, whose keys are in alphabetical
	// order, dirname and filename for the module of a file URL, then main,
	// resolve and url. Node makes dirname, filename and resolve lazy data
	// properties, which JavaScript cannot make; here they are data
	// properties that hold their values, which reads do not tell apart.
	var stringLastIndexOf = uncurryThis(String.prototype.lastIndexOf);
	function createImportMeta(url, isMain) {
		var meta = { __proto__: null };
		if (stringStartsWith(url, 'file:')) {
			// PathHelpersLazyGetter: the path of the URL, and its part
			// before the last separator.
			var filename = fileURLToFilePath(new fileURLConstructor(url));
			meta.dirname = stringSlice(filename, 0, stringLastIndexOf(filename, path.sep));
			meta.filename = filename;
		}
		meta.main = isMain === true;
		meta.resolve = importMetaResolve(url);
		meta.url = url;
		return meta;
	}
	// importMetaResolve returns import.meta.resolve of the module of
	// moduleURL: Node's createImportMetaResolve
	// (lib/internal/modules/esm/loader.js) and the ModuleLoader's
	// resolveSync. Without --experimental-import-meta-resolve, which Ramune
	// does not have, the parent URL is the module's whatever the second
	// argument is. It resolves as Node's ESM resolution does
	// (defaultResolve of resolve.js), without what resolveImport adds, and
	// gives the URL of a module it does not find.
	function importMetaResolve(moduleURL) {
		return function resolve(specifier, parentURL) {
			// The template literal of resolveSync, and V8's message for a
			// Symbol.
			if (typeof specifier === 'symbol') throw new typeErrorConstructor('Cannot convert a Symbol value to a string');
			var request = reflectApply(stringConcatFunction, '', [specifier]);
			var url;
			try {
				url = esmResolver().defaultResolve(request, { __proto__: null, parentURL: moduleURL }).url;
				return url;
			} catch (error) {
				var code = error === null || error === undefined ? undefined : error.code;
				if (code === 'ERR_UNSUPPORTED_DIR_IMPORT' || code === 'ERR_MODULE_NOT_FOUND') {
					url = error.url;
					if (url) return url;
				}
				throw error;
			}
		};
	}
	// moduleImportMeta returns the import.meta function of the ES module of
	// the URL url, which the loader compiled: the module's import.meta
	// object, whose main is false, as for every module but a program's
	// entry.
	function moduleImportMeta(url) {
		var meta;
		return function() {
			if (meta === undefined) meta = createImportMeta(url, entryKind === 'esm' && entryName !== '[stdin]' && url === entryMainURL);
			return meta;
		};
	}
	// moduleURLOf returns the URL of the module or script whose file is
	// filename: its file's, or for the module of a data: URL, whose file is
	// the URL (dataModule), the URL.
	function moduleURLOf(filename) {
		if (stringStartsWith(filename, 'data:')) return filename;
		var href = mapGet(moduleFileURLs, filename);
		if (href === undefined) {
			href = filePathToURL(filename).href;
			// A relative name resolves against the working directory, which
			// can change; a module's file name is absolute.
			if (path.isAbsolute(filename)) mapSet(moduleFileURLs, filename, href);
		}
		return href;
	}
	var moduleFileURLs = new Map();
	// programImportMeta returns the import.meta function of a program's
	// entry function (runfile.go's entrySource). The files of the entry's
	// bundle call it with their path and, the entry's, with true as well
	// (importcall.MetaArguments), and it returns the import.meta object of
	// the module of the file. The code on standard input, which has no file,
	// calls it with an empty path: its URL is the one Node's
	// getEvalModuleUrl (lib/internal/process/execution.js) gives it.
	function programImportMeta() {
		var metas = new Map();
		return function(filename, isMain) {
			var meta = mapGet(metas, filename);
			if (meta === undefined) {
				var url = filename === '' ? filePathToURL(tryGetCwd()).href + '/[eval1]' : filePathToURL(filename).href;
				meta = createImportMeta(url, isMain === true);
				mapSet(metas, filename, meta);
			}
			return meta;
		};
	}
	// importModule is import(specifier, options) in the module or script
	// referrer: what the call evaluates throws into the Promise it returns,
	// and the module loads in a later job.
	function importModule(referrer, specifier, options) {
		var specifierString;
		var attributes;
		try {
			if (typeof specifier === 'symbol') throw new typeErrorConstructor('Cannot convert a Symbol value to a string');
			specifierString = String(specifier);
			attributes = importAttributes(options);
		} catch (error) {
			return reflectApply(importPromiseReject, importPromiseConstructor, [error]);
		}
		var resolved = reflectApply(importPromiseResolve, importPromiseConstructor, [undefined]);
		return reflectApply(modulePromiseThen, resolved, [function() {
			return loadImport(referrer, specifierString, attributes);
		}]);
	}
	// importAttributes returns the import attributes of options, the second
	// argument of import(), validated as V8 does.
	function importAttributes(options) {
		var attributes = { __proto__: null };
		if (options === undefined) return attributes;
		if (!isObjectLike(options)) throw new typeErrorConstructor('The second argument to import() must be an object');
		var attributesObject = options.with;
		if (attributesObject === undefined) return attributes;
		if (!isObjectLike(attributesObject)) throw new typeErrorConstructor("The 'with' option must be an object");
		var keys = reflectOwnKeys(attributesObject);
		for (var i = 0; i < keys.length; i++) {
			var key = keys[i];
			if (typeof key !== 'string') continue;
			var descriptor = reflectGetOwnPropertyDescriptor(attributesObject, key);
			if (descriptor === undefined || !descriptor.enumerable) continue;
			var value = attributesObject[key];
			if (typeof value !== 'string') throw new typeErrorConstructor('Import attribute value must be a string');
			attributes[key] = value;
		}
		return attributes;
	}
	// loadImport resolves specifier from referrer and returns the namespace
	// of its module, or the Promise of it: from the cache, or loaded once
	// its attributes are valid for it.
	function loadImport(referrer, specifier, attributes, kind) {
		var request = resolveImport(referrer, specifier);
		// As Node's loadCache, whose key is the URL and the type, the
		// implicit javascript for none.
		var key = request.url + '\u0000' + (objectHasOwn(attributes, 'type') ? attributes.type : 'javascript');
		var cached = mapGet(importCache, key);
		if (cached !== undefined) return cached;
		// As Node's defaultLoad, a data: URL's source and format come before
		// the attributes are validated.
		if (request.kind === 'data') loadDataURL(request);
		validateImportAttributes(request.url, request.format, attributes);
		var result;
		try {
			result = reflectApply(importPromiseResolve, importPromiseConstructor, [evaluateImport(request, kind)]);
		} catch (error) {
			result = reflectApply(importPromiseReject, importPromiseConstructor, [error]);
		}
		mapSet(importCache, key, result);
		return result;
	}
	// validateImportAttributes is Node's validateAttributes
	// (lib/internal/modules/esm/assert.js): a JSON module needs the type
	// json, and other modules have none.
	function validateImportAttributes(url, format, attributes) {
		var codes = importErrors();
		var keys = objectKeys(attributes);
		for (var i = 0; i < keys.length; i++) {
			if (keys[i] !== 'type') throw new codes.ERR_IMPORT_ATTRIBUTE_UNSUPPORTED(keys[i], attributes[keys[i]], url);
		}
		// Node ignores the type of a module whose format its formatTypeMap
		// lacks: one it does not know (null), which then fails
		// (throwUnknownModuleFormat), and TypeScript's.
		if (format === null || format === 'typescript') return;
		var hasType = objectHasOwn(attributes, 'type');
		if (format === 'json') {
			if (attributes.type === 'json') return;
			if (!hasType) throw new codes.ERR_IMPORT_ATTRIBUTE_MISSING(url, 'type', 'json');
		} else if (!hasType) {
			return;
		}
		if (attributes.type !== 'json') throw new codes.ERR_IMPORT_ATTRIBUTE_UNSUPPORTED('type', attributes.type, url);
		throw new codes.ERR_IMPORT_ATTRIBUTE_TYPE_INCOMPATIBLE(url, attributes.type);
	}

	// isRelativeOrAbsolute is Node's shouldBeTreatedAsRelativeOrAbsolutePath.
	function isRelativeOrAbsolute(specifier) {
		if (specifier === '') return false;
		if (specifier[0] === '/') return true;
		if (specifier[0] !== '.') return false;
		if (specifier.length === 1 || specifier[1] === '/') return true;
		return specifier[1] === '.' && (specifier.length === 2 || specifier[2] === '/');
	}
	// isBareSpecifier reports whether specifier names a package: it is not
	// relative or absolute, not a URL, and not one of the package's imports.
	function isBareSpecifier(specifier) {
		if (isRelativeOrAbsolute(specifier) || specifier[0] === '#') return false;
		try {
			new fileURLConstructor(specifier);
			return false;
		} catch (_) {
			return true;
		}
	}
	// resolveImport resolves specifier from the module or script referrer
	// into a request: the URL of the module, its format, and what
	// evaluateImport needs to load it. A builtin module, and then a package
	// that Dependencies() bundled, come first; then Node's ESM resolution
	// (defaultResolve of resolve.js) resolves it, and where it finds no file
	// Ramune also tries what require tries (lenientImportPath).
	function resolveImport(referrer, specifier) {
		var codes = importErrors();
		if (isBuiltinModule(specifier)) return { kind: 'builtin', id: specifier, url: 'node:' + specifier, format: 'builtin' };
		if (stringStartsWith(specifier, 'node:')) {
			var builtinId = stringSlice(specifier, 5);
			if (!isBuiltinModule(builtinId)) throw new codes.ERR_UNKNOWN_BUILTIN_MODULE(specifier);
			return { kind: 'builtin', id: builtinId, url: specifier, format: 'builtin' };
		}
		if (isBareSpecifier(specifier)) {
			var dependency = dependencyModule(specifier);
			if (dependency !== undefined) return { kind: 'dependency', exports: dependency.exports, url: 'ramune-dependency:' + specifier, format: 'commonjs' };
		}
		var parentURL = moduleURLOf(referrer);
		var resolved;
		try {
			resolved = esmResolver().defaultResolve(specifier, { __proto__: null, parentURL: parentURL });
		} catch (error) {
			var lenient = lenientImportPath(error, specifier, parentURL);
			if (lenient === undefined) throw error;
			return fileRequest(lenient.path, lenient.search, lenient.hash);
		}
		var resolvedURL = resolved.url;
		if (stringStartsWith(resolvedURL, 'node:')) {
			var id = stringSlice(resolvedURL, 5);
			if (!isBuiltinModule(id)) throw new codes.ERR_UNKNOWN_BUILTIN_MODULE(resolvedURL);
			return { kind: 'builtin', id: id, url: resolvedURL, format: 'builtin' };
		}
		// The module of a data: URL, whose source and format loadDataURL
		// finds.
		if (stringStartsWith(resolvedURL, 'data:')) return { kind: 'data', url: resolvedURL, format: undefined, source: undefined };
		var url = new fileURLConstructor(resolvedURL);
		if (url.protocol !== 'file:') throw new codes.ERR_UNSUPPORTED_ESM_URL_SCHEME(url, ['file', 'data']);
		return fileRequest(fileURLToFilePath(url), url.search, url.hash);
	}
	// lenientImportPath returns where Ramune finds a module that Node's ESM
	// resolution does not, from the error of Node's resolution: as require
	// finds them, a file named without its extension or a directory, for a
	// relative or absolute specifier, a file URL, or a subpath of a package
	// without exports, and the main or index of a package without exports
	// that Node's legacy main resolution misses (files of a kind only Ramune
	// loads, such as TypeScript). It returns {path,
	// search, hash}, or undefined, when the error stands, as it does for
	// what exports and imports resolve to.
	function lenientImportPath(error, specifier, parentURL) {
		if (error === null || typeof error !== 'object') return undefined;
		if (error.code !== 'ERR_MODULE_NOT_FOUND' && error.code !== 'ERR_UNSUPPORTED_DIR_IMPORT') return undefined;
		if (specifier[0] === '#') return undefined;
		try {
			if (isBareSpecifier(specifier)) {
				var located = getPackageJSONURL(specifier, parentURL);
				var packageData = readPackage(located.packageJSONPath, { __proto__: null, base: parentURL, specifier: specifier, isESM: true });
				if (packageData.exports != null) return undefined;
				if (located.packageSubpath === '.') {
					var main = lenientPackageFile(path.dirname(located.packageJSONPath));
					return main === undefined ? undefined : { path: main, search: '', hash: '' };
				}
			}
			var errorURL = objectHasOwn(error, 'url') ? error.url : undefined;
			if (typeof errorURL !== 'string') return undefined;
			var url = new fileURLConstructor(errorURL);
			if (url.protocol !== 'file:') return undefined;
			var filePath = fileURLToFilePath(url);
			var found = tryExtensions(filePath, moduleExtensions(), false);
			if (!found && moduleStatNative(filePath) === 1) found = lenientPackageFile(filePath);
			return found ? { path: found, search: url.search, hash: url.hash } : undefined;
		} catch (_) {
			return undefined;
		}
	}
	// lenientPackageFile returns the file of the package directory
	// packagePath as require finds it (tryPackage), without its warning and
	// error, or undefined.
	function lenientPackageFile(packagePath) {
		var main = readPackage(path.resolve(packagePath, 'package.json')).main;
		if (main) {
			var mainPath = path.resolve(packagePath, main);
			var exts = moduleExtensions();
			var found = tryFile(mainPath, false) || tryExtensions(mainPath, exts, false) || tryExtensions(path.resolve(mainPath, 'index'), exts, false);
			if (found) return found;
		}
		return tryExtensions(path.resolve(packagePath, 'index'), moduleExtensions(), false) || undefined;
	}
	// fileRequest is the request for the module of the file absPath, whose
	// URL has the query search and the fragment hash (its suffix, which
	// gives an ES module of its own: urlModule). Its format is as much
	// of Node's as the validation of import attributes needs: json, a
	// TypeScript format (Node's module-typescript and commonjs-typescript),
	// or javascript.
	function fileRequest(absPath, search, hash) {
		var extension = path.extname(absPath);
		var format = 'javascript';
		if (extension === '.json') {
			format = 'json';
		} else if (extension === '.ts' || extension === '.mts' || extension === '.cts' || extension === '.tsx') {
			format = 'typescript';
		}
		return {
			kind: 'file',
			path: absPath,
			url: filePathToURL(absPath).href + search + hash,
			suffix: search + hash,
			format: format
		};
	}
	// evaluateImport loads the module of request and returns its namespace,
	// or the Promise of it.
	function evaluateImport(request, loadKind) {
		if (request.kind === 'builtin') return builtinNamespace(builtinModuleExports(request.id));
		if (request.kind === 'dependency') return commonJSNamespace(request.exports);
		if (request.kind === 'data') return dataNamespace(request);
		if (request.format === 'json') return jsonNamespace(request);
		var filename = request.path;
		if (stringEndsWith(filename, '.node')) {
			// An addon, which Ramune cannot load: it fails as it does in
			// Node with --no-addons.
			nodeModule('internal/util').emitExperimentalWarning('Importing addons');
			throw dlopenDisabledError();
		}
		// The ES module of a URL with a query or a fragment is the URL's.
		if (request.suffix !== '') {
			var moduleOfURL = urlModule(request);
			if (moduleOfURL !== undefined) return esModuleResult(moduleOfURL);
		}
		var loaded = loadModuleForImport(filename, undefined, loadKind === undefined ? 'import' : loadKind);
		var moduleObj = loaded[0];
		var exports = loaded[1];
		var loadedNow = loaded[2];
		var format = weakMapGet(moduleFormats, moduleObj);
		if (format === 'module' || format === 'module-async') return esModuleResult(moduleObj);
		if (loadedNow) {
			if (!moduleObj.loaded) {
				moduleObj.exports = exports;
				moduleObj.loaded = true;
			}
		} else {
			exports = weakMapGet(moduleLoadExports, moduleObj);
			if (exports === undefined) exports = moduleObj.exports;
		}
		weakMapDelete(moduleLoadExports, moduleObj);
		if (weakMapGet(pluginModules, moduleObj) === true) return commonJSNamespace(exports);
		// A module that require loaded before has no export names yet.
		var exportNames = weakMapGet(moduleExportNames, moduleObj);
		if (exportNames === undefined) exportNames = cjsPreparseModuleExports(filename, true);
		return commonJSNamespace(exports, exportNames);
	}
	// loadModuleForImport loads the module of the file filename, for import()
	// or an ES module's request (kind, moduleLoadKinds), from the module
	// parent, unless it has begun to load. As Node's createCJSModuleWrap and
	// loadCJSModuleWithModuleLoad: the module is in the cache before it
	// loads, and import() takes what Module._load returns (which a replaced
	// Module._load may give without loading the module). It returns
	// [module, exports, whether it loaded now].
	function loadModuleForImport(filename, parent, kind) {
		var moduleObj = cjsEmplaceModuleCacheEntry(filename);
		var exports;
		var loadedNow = false;
		if (!moduleObj.loaded && weakMapGet(moduleEvaluations, moduleObj) === undefined) {
			weakMapSet(moduleLoadKinds, moduleObj, kind);
			try {
				exports = wrapModuleLoad(filename, parent, false, kShouldSkipModuleHooks);
			} finally {
				weakMapDelete(moduleLoadKinds, moduleObj);
			}
			loadedNow = true;
		}
		if (kind === 'entry') entryModuleKey = moduleKeyOf(moduleObj);
		return [moduleObj, exports, loadedNow];
	}
	// esModuleResult is the namespace of moduleObj, an ES module, or the
	// Promise of it while the module evaluates (top-level await).
	function esModuleResult(moduleObj) {
		var evaluation = weakMapGet(moduleEvaluations, moduleObj);
		if (evaluation !== undefined) {
			return reflectApply(modulePromiseThen, evaluation, [function() { return esModuleNamespace(moduleObj); }]);
		}
		return esModuleNamespace(moduleObj);
	}

	// --- Modules of data: URLs ---
	//
	// import() and the static imports of ES modules load the module of a
	// data: URL as Node's loader does (lib/internal/modules/esm/load.js and
	// translators.js): its source is the body of the URL, and its format
	// the one the URL's MIME type gives, an ES module or a JSON module. A
	// data: URL module's file is its URL, which names its script, is the
	// referrer of its imports (moduleURLOf), and is the url of its
	// import.meta.

	// loadDataURL gives request, that of the module of a data: URL, the
	// module's source and format, as Node's defaultLoad does: the body of
	// the URL (getSourceSync, with internal/data_url's dataURLProcessor),
	// whose absence is an ERR_INVALID_URL, and the format of its MIME type
	// (get_format.js's defaultGetFormat), null for one Node does not load.
	function loadDataURL(request) {
		if (request.source !== undefined) return;
		var url = new fileURLConstructor(request.url);
		var result = nodeModule('internal/data_url').dataURLProcessor(url);
		if (result === 'failure') throw new (importErrors().ERR_INVALID_URL)(request.url);
		request.source = result.body;
		request.format = nodeModule('internal/modules/esm/get_format').defaultGetFormat(url, { __proto__: null, source: result.body });
	}
	// The modules whose identity is their URL, which are not in require's
	// cache: those of data: URLs, and the ES modules of file: URLs with a
	// query or a fragment (urlModule). A module whose evaluation fails
	// leaves it, as a file's module leaves require's cache.
	var urlModules = new Map();
	var urlModulesDelete = uncurryThis(Map.prototype.delete);
	// dataModule returns the module of request, that of a data: URL with
	// its source and format (loadDataURL), evaluating it the first time:
	// translators.js's JSON and ES module translators, whose source is the
	// URL's body as UTF-8 (stringify). Ramune has no translator for other
	// formats: one Node does not know fails as in Node
	// (throwUnknownModuleFormat), and WebAssembly as Node's loader fails for
	// a format without a translator.
	function dataModule(request) {
		var url = request.url;
		var module = mapGet(urlModules, url);
		if (module !== undefined) return module;
		var format = request.format;
		if (format === 'wasm') throw new (importErrors().ERR_UNKNOWN_MODULE_FORMAT)(format, url);
		if (format !== 'module' && format !== 'json') throwUnknownModuleFormat(url, format);
		var source = dataModuleSource(request);
		module = new Module(url, null);
		module.filename = url;
		module.paths = [];
		module[kURL] = url;
		module[kFormat] = format;
		if (format === 'json') {
			try {
				module.exports = jsonParse(stripBOM(source));
			} catch (err) {
				err.message = url + ': ' + err.message;
				throw err;
			}
			module.loaded = true;
			mapSet(urlModules, url, module);
			return module;
		}
		mapSet(urlModules, url, module);
		weakMapSet(moduleLoadKinds, module, 'import');
		var threw = true;
		try {
			reflectApply(moduleProtoCompile, module, [source, url, 'module']);
			threw = false;
		} finally {
			weakMapDelete(moduleLoadKinds, module);
			if (threw) urlModulesDelete(urlModules, url);
		}
		if (weakMapGet(moduleEvaluations, module) === undefined) module.loaded = true;
		return module;
	}
	// dataModuleSource is the source of the module of request, that of a
	// data: URL with its source (loadDataURL): the URL's body as UTF-8.
	function dataModuleSource(request) {
		return new (nodeModule('internal/encoding').TextDecoder)().decode(request.source);
	}
	// dataNamespace is the namespace of the module of request, that of a
	// data: URL, or the Promise of it.
	function dataNamespace(request) {
		var module = dataModule(request);
		if (request.format !== 'json') return esModuleResult(module);
		var exports = module.exports;
		return moduleNamespace(['default'], function() { return exports; });
	}
	// dataModuleExports is what an ES module's static import of the module
	// of request, that of a data: URL, takes: its exports.
	function dataModuleExports(request) {
		loadDataURL(request);
		return urlModuleExports(dataModule(request), request.url);
	}
	// urlModuleExports is what an ES module's static import of module, a
	// module of the URL url (urlModules), takes: its exports, which one
	// with top-level await does not have while it evaluates.
	function urlModuleExports(module, url) {
		if (weakMapGet(moduleEvaluations, module) !== undefined) throw requireAsyncModule(url, undefined);
		return module.exports;
	}
	// urlModule returns the module of request, that of a file whose URL
	// has a query or a fragment, when the file is an ES module, evaluating
	// it the first time. Node's loader has a module per URL, so the URL
	// has a module of its own, not the file's in require's cache, whose
	// import.meta.url keeps the query and the fragment. It returns
	// undefined for a CommonJS module, which Node loads once per file
	// (createCJSModuleWrap takes CJSModule._cache[filename]), and for a
	// file a plugin of Ramune.plugin() loads: the file's module is theirs.
	function urlModule(request) {
		var url = request.url;
		var module = mapGet(urlModules, url);
		if (module !== undefined) return module;
		var filename = request.path;
		if (request.format === 'json' || stringEndsWith(filename, '.node')) return undefined;
		var resolvePlugin = globalThis.__bunPluginResolve;
		if (typeof resolvePlugin === 'function') {
			var plugin = resolvePlugin(filename);
			if (plugin && plugin.callback) return undefined;
		}
		var format = fileFormat(filename);
		if (format === 'commonjs' || format === 'commonjs-typescript') return undefined;
		module = new Module(filename, null);
		module.filename = filename;
		module.paths = Module._nodeModulePaths(module.path);
		module[kURL] = url;
		var loaded = loadSource(module, filename, format);
		var compiled = compileModuleSource(loaded.source, filename, loaded.format, url);
		if (compiled[1] !== 'module' && compiled[1] !== 'module-async') return undefined;
		mapSet(urlModules, url, module);
		weakMapSet(moduleLoadKinds, module, 'import');
		var threw = true;
		try {
			evaluateModuleCode(module, compiled, filename, url);
			threw = false;
		} finally {
			weakMapDelete(moduleLoadKinds, module);
			if (threw) urlModulesDelete(urlModules, url);
		}
		if (weakMapGet(moduleEvaluations, module) === undefined) module.loaded = true;
		return module;
	}
	// throwUnknownModuleFormat is Node's (lib/internal/modules/esm/load.js):
	// the failure of a module of a format the loader does not know, which
	// names the MIME type of a data: URL.
	function throwUnknownModuleFormat(url, format) {
		var dataUrl = regExpExec(/^data:([^/]+\/[^;,]+)(?:;[^,]*)?,/, url);
		throw new (importErrors().ERR_UNKNOWN_MODULE_FORMAT)(dataUrl ? dataUrl[1] : format, url);
	}

	// jsonNamespace is the namespace of the JSON module of request, as
	// Node's json translator makes it: the module of the file in the cache
	// of require, if it is loaded, or a new one that goes into the cache,
	// unless the URL has a query or a fragment, which makes the module its
	// own.
	function jsonNamespace(request) {
		var url = request.url;
		var modulePath = request.path;
		var shared = stringIndexOf(url, '?') === -1 && stringIndexOf(url, '#') === -1;
		var module;
		if (shared) {
			module = Module._cache[modulePath];
			if (module && module.loaded) {
				var cachedExports = module.exports;
				return moduleNamespace(['default'], function() { return cachedExports; });
			}
		}
		var source = moduleReadNative(modulePath);
		var exports;
		try {
			exports = jsonParse(stripBOM(source));
		} catch (err) {
			err.message = modulePath + ': ' + err.message;
			throw err;
		}
		if (shared) Module._cache[modulePath] = { exports: exports, loaded: true };
		return moduleNamespace(['default'], function() { return exports; });
	}

	// moduleNamespace returns a module namespace object, as ECMAScript's
	// module namespace exotic objects are, whose exports are names, and the
	// value of each read(name): a Proxy, which util.types and util.inspect
	// recognize as a namespace.
	function moduleNamespace(names, read) {
		var sorted = arraySort(arraySlice(names));
		var exported = { __proto__: null };
		var keys = [];
		var target = { __proto__: null };
		for (var i = 0; i < sorted.length; i++) {
			var name = sorted[i];
			if (exported[name] === true) continue;
			exported[name] = true;
			arrayPush(keys, name);
			objectDefineProperty(target, name, { __proto__: null, value: undefined, writable: true, enumerable: true, configurable: false });
		}
		objectDefineProperty(target, symbolToStringTag, { __proto__: null, value: 'Module', writable: false, enumerable: false, configurable: false });
		objectPreventExtensions(target);
		var namespace = new proxyConstructor(target, {
			__proto__: null,
			get: function(target, key) {
				if (typeof key === 'string') return exported[key] === true ? read(key) : undefined;
				return target[key];
			},
			set: function() { return false; },
			has: function(target, key) {
				if (typeof key === 'string') return exported[key] === true;
				return reflectHas(target, key);
			},
			deleteProperty: function(target, key) {
				if (typeof key === 'string') return exported[key] !== true;
				return reflectDeleteProperty(target, key);
			},
			getOwnPropertyDescriptor: function(target, key) {
				if (typeof key !== 'string') return reflectGetOwnPropertyDescriptor(target, key);
				if (exported[key] !== true) return undefined;
				return { value: read(key), writable: true, enumerable: true, configurable: false };
			},
			defineProperty: function(target, key, descriptor) {
				if (typeof key !== 'string') return reflectDefineProperty(target, key, descriptor);
				if (exported[key] !== true) return false;
				if (objectHasOwn(descriptor, 'configurable') && descriptor.configurable === true) return false;
				if (objectHasOwn(descriptor, 'enumerable') && descriptor.enumerable === false) return false;
				if (objectHasOwn(descriptor, 'get') || objectHasOwn(descriptor, 'set')) return false;
				if (objectHasOwn(descriptor, 'writable') && descriptor.writable === false) return false;
				if (objectHasOwn(descriptor, 'value')) return objectIs(descriptor.value, read(key));
				return true;
			},
			ownKeys: function() {
				var ownKeys = arraySlice(keys);
				arrayPush(ownKeys, symbolToStringTag);
				return ownKeys;
			}
		});
		markModuleNamespace(namespace);
		return namespace;
	}
	// commonJSNamespace is the namespace of a CommonJS module whose
	// module.exports is exports, as Node's createCJSModuleWrap makes it:
	// default and 'module.exports' are exports, and its other exports are
	// exportNames, the names Node's lexer finds in the module's source
	// (cjsPreparseModuleExports), with the values exports had for them when
	// it was evaluated (undefined for a name it does not have as an own
	// property, or whose getter throws). A module that has no source to lex
	// (a plugin's, a Dependencies() package) has no exportNames: its other
	// exports are the own enumerable properties of exports, and __esModule,
	// which the CommonJS of TypeScript and Babel defines (not enumerable)
	// and the lexer finds.
	function commonJSNamespace(exports, exportNames) {
		var values = { __proto__: null };
		var names = ['default', 'module.exports'];
		if (exportNames !== undefined) {
			setForEach(exportNames, function(name) {
				arrayPush(names, name);
				// hasOwnProperty throws for null and undefined, as in Node.
				if (name === 'default' || name === 'module.exports' || !reflectApply(objectHasOwnProperty, exports, [name])) return;
				var value;
				try {
					value = exports[name];
				} catch (_) {
					value = undefined;
				}
				values[name] = value;
			});
		} else if (isObjectLike(exports)) {
			var keys = objectKeys(exports);
			if (objectHasOwn(exports, '__esModule') && !reflectGetOwnPropertyDescriptor(exports, '__esModule').enumerable) arrayPush(keys, '__esModule');
			for (var i = 0; i < keys.length; i++) {
				var name = keys[i];
				if (name === 'default' || name === 'module.exports') continue;
				var value;
				try {
					value = exports[name];
				} catch (_) {
					value = undefined;
				}
				values[name] = value;
				arrayPush(names, name);
			}
		}
		values['default'] = exports;
		values['module.exports'] = exports;
		return moduleNamespace(names, function(name) { return values[name]; });
	}
	// esModuleNamespace is the namespace of an ES module, whose exports
	// are live: those of the module's CommonJS exports object.
	var esModuleNamespaces = new WeakMap();
	function esModuleNamespace(moduleObj) {
		var namespace = weakMapGet(esModuleNamespaces, moduleObj);
		if (namespace !== undefined) return namespace;
		var exports = moduleObj.exports;
		namespace = moduleNamespace(objectKeys(exports), function(name) { return exports[name]; });
		weakMapSet(esModuleNamespaces, moduleObj, namespace);
		return namespace;
	}
	// builtinNamespace is the namespace of a builtin module, as Node's
	// getESMFacade makes it: default is the module, and its other exports
	// are the module's own enumerable properties when it was imported, with
	// the values they had then, or when module.syncBuiltinESMExports() ran
	// last (builtinFacades).
	var builtinFacades = [];
	function builtinNamespace(exports) {
		var values = { __proto__: null };
		var names = objectKeys(exports);
		for (var i = 0; i < names.length; i++) values[names[i]] = exports[names[i]];
		arrayPush(builtinFacades, { exports: exports, names: arraySlice(names), values: values });
		values['default'] = exports;
		arrayPush(names, 'default');
		return moduleNamespace(names, function(name) { return values[name]; });
	}

	// The import function of the program's scripts, and of code that is in
	// no module: its referrer is the program's entry or, outside a program,
	// the file of __filename, or [eval] in the directory of __dirname or the
	// current one. The global require resolves from it too.
	function programReferrer() {
		if (entryModule !== undefined) return entryModule.filename;
		if (entryKind === 'esm') return entryName;
		var filename = globalThis.__filename;
		if (typeof filename === 'string' && path.isAbsolute(filename)) return filename;
		var dirname = globalThis.__dirname;
		if (typeof dirname === 'string' && path.isAbsolute(dirname)) return path.join(dirname, '[eval]');
		return path.join(tryGetCwd(), '[eval]');
	}
	objectDefineProperty(globalThis, '__IMPORT_BINDING__', {
		__proto__: null,
		value: function(specifier, options) {
			return importModule(programReferrer(), specifier, options);
		},
		writable: true,
		enumerable: false,
		configurable: true
	});

	// module/exports (for CommonJS bundles)
	if (typeof globalThis.module === 'undefined') {
		globalThis.module = { exports: {} };
	}
	if (typeof globalThis.exports === 'undefined') {
		globalThis.exports = globalThis.module.exports;
	}

	globalThis.module.createRequire = createRequire;

	// --- The program: what ramune run, RunFile and a worker thread run
	// (program.go). ramuneUtil.program starts it and runs its entry, as
	// Node's lib/internal/modules/run_main.js and evalScript do, and ends
	// it, as SpinEventLoop in Node's src/api/embed_helpers.cc does:
	// beforeExit each time the event loop has no work left, then exit.
	var indirectEval = globalThis.eval;
	var promiseThen = Promise.prototype.then;
	var objectPrototypeToString = Object.prototype.toString;
	var programEndNative = __go_program_end;
	var entryName = '';
	var entryKind = '';
	var entryModule;
	var entryPending = false;
	var entryMainURL = '';
	var entryModuleKey = '';
	// entryFromMemory reports whether the program's ES module entry is of a
	// file whose source is not the file's (RunFileOptions.Source).
	var entryFromMemory = false;

	// emitProcessEvent emits beforeExit or exit with the exit code, and
	// reports whether process had listeners for it. What a listener
	// throws is uncaught.
	function emitProcessEvent(type) {
		try {
			return p.emit(type, currentExitCode(0));
		} catch (error) {
			webEvents.reportException(error);
			return true;
		}
	}
	function exceptionText(error) {
		try { return '' + error; } catch (_) {}
		try { return reflectApply(objectPrototypeToString, error, []); } catch (_) {}
		return 'exception';
	}
	// defaultProgramEnd ends a program on the main thread: the exception is
	// reported on the console, as the web's report does, and program.go
	// ends the program with code.
	function defaultProgramEnd(error, fromPromise, code) {
		try {
			if (typeof console !== 'undefined' && console.error) {
				// Above the error, its arrow, as Node prints it
				// (ReportFatalException in src/node_errors.cc).
				var arrow = errorArrow(error);
				if (arrow !== undefined) console.error('%s', arrow);
				console.error(fromPromise ? 'Uncaught (in promise)' : 'Uncaught', error);
			}
		} catch (_) {}
		var stack = '';
		try {
			if (error !== null && (typeof error === 'object' || typeof error === 'function') && typeof error.stack === 'string') {
				stack = error.stack;
			}
		} catch (_) {}
		programEndNative(code, exceptionText(error), stack);
	}
	// followEntry follows the Promise of an async entry. Its rejection is a
	// rejection nothing handled; until it settles, exit reports it.
	function followEntry(promise) {
		entryPending = true;
		reflectApply(promiseThen, promise, [function() {
			entryPending = false;
			if (entryKind === 'main') entryModule.loaded = true;
		}, function(reason) {
			entryPending = false;
			if (entryKind === 'esm') webEvents.reportException(reason);
			else webEvents.unhandledRejection(promise, reason);
		}]);
	}

	// programLoadMemoryEntry evaluates the program's ES module entry of the
	// source source, which is not a file's: the module read from standard
	// input, whose identity is the [eval1] URL Node gives it, or the module
	// of a file whose source the program was given (entryFromMemory), whose
	// identity is the file's.
	function programLoadMemoryEntry(source) {
				var stdin = !entryFromMemory;
				var base = stdin ? tryGetCwd() : path.dirname(entryName);
				var filename = stdin ? path.join(base, '[eval1]') : entryName;
				var url = entryMainURL;
				var module = new Module(filename, null);
				module.filename = filename;
				module.path = base;
				module.paths = Module._nodeModulePaths(module.path);
				module[kURL] = url;
				entryModuleKey = url;
				var compiled;
				try {
					compiled = compileModuleSource(source, filename, 'module', url);
					weakMapSet(moduleLoadKinds, module, 'entry');
					evaluateModuleCode(module, compiled, filename, url);
				} catch (error) {
					return reflectApply(importPromiseReject, importPromiseConstructor, [error]);
				} finally {
					weakMapDelete(moduleLoadKinds, module);
				}
				return reflectApply(importPromiseResolve, importPromiseConstructor, [esModuleResult(module)]);
			}

	function programUnsettledAwaitWarning() {
				var key = entryModuleKey;
				var found;
				var pending = [];
				pendingAsyncModuleKeys.forEach(function(_, pendingKey) { arrayPush(pending, pendingKey); });
				for (var i = 0; i < pending.length; i++) {
					var current = pending[i];
					var seen = new Map();
					var cursor = current;
					var reaches = cursor === key;
					while (!reaches && cursor !== undefined && mapGet(seen, cursor) === undefined) {
						mapSet(seen, cursor, true);
						var parents = mapGet(moduleStaticParents, cursor);
						cursor = undefined;
						if (parents !== undefined) {
							parents.forEach(function(_, parentKey) { if (cursor === undefined) cursor = parentKey; });
						}
						reaches = cursor === key;
					}
					if (reaches) { found = current; break; }
				}
				if (found === undefined) found = key;
				var point = mapGet(moduleAwaitPoints, found);
				var line = point !== undefined ? point[0] : 1;
				var url = stringStartsWith(found, 'data:') || stringStartsWith(found, 'file:') ? found : filePathToURL(found).href;
				var header = 'Warning: Detected unsettled top-level await at ' + url + ':' + line;
				var source = mapGet(moduleSources, found);
				if (source === undefined && !stringStartsWith(found, 'data:') && !stringStartsWith(found, 'file:')) {
					try { source = moduleReadNative(found); } catch (_) {}
				}
				if (point === undefined || source === undefined) return header + '\n\n\n';
				var lines = stringSplit(source, /\r\n|[\n\r\u2028\u2029]/);
				var text = lines[line - 1];
				if (text === undefined) return header + '\n\n\n';
				var column = point[1];
				var caret = '';
				for (var j = 0; j < column; j++) caret += ' ';
				caret += '^';
				// console.error contributes the last newline. Node's warning
				// has three empty lines after the caret.
				return header + '\n' + text + '\n' + caret + '\n\n\n';
			}

	objectDefineProperty(ramuneUtilBridge, 'program', {
		__proto__: null,
		value: {
			// start(kind, name, options) starts a program whose entry is
			// name. Kind 'main' makes the file name the main module; 'eval'
			// gives the script name ('[stdin]', '[worker eval]') a module
			// object but no main module, as Node's evalScript does; 'esm' is
			// an ES module that the module loader evaluates as the entry,
			// which changes no module object. Each sets __filename and
			// __dirname. options.end(error, fromPromise, code) ends the
			// program after an exception nothing handled (by default, the
			// program ends on the main thread); options.stopped() reports
			// whether the program is stopping, and options.worker that it is
			// a worker's. options.memory says that the 'esm' entry's source
			// is not its file's: runEntry is given it (entryFromMemory).
			start: function(kind, name, options) {
				entryModule = undefined;
				programEnd = options !== undefined && typeof options.end === 'function' ? options.end : defaultProgramEnd;
				programStopped = options !== undefined && typeof options.stopped === 'function' ? options.stopped : null;
				programInWorker = options !== undefined && options.worker === true;
				programEnded = false;
				entryName = name;
				entryKind = kind;
				entryFromMemory = kind === 'esm' && options !== undefined && options !== null && options.memory === true;
				var module;
				var base;
				if (kind === 'main') {
					// The main module, as Module._load makes it for
					// Module.runMain, and loads it (load).
					module = new Module(name, null);
					setOwnProperty(p, 'mainModule', module);
					setOwnProperty(module.require, 'main', p.mainModule);
					module.id = '.';
					module[kIsMainSymbol] = true;
					Module._cache[name] = module;
					module[kIsCachedByESMLoader] = false;
					module[kURL] = undefined;
					module[kFormat] = undefined;
					module.filename = name;
					module.paths = Module._nodeModulePaths(module.path);
					base = module.path;
					globalThis.__filename = name;
					globalThis.__dirname = base;
				} else if (kind === 'eval') {
					// evalScript's module (lib/internal/process/execution.js).
					base = tryGetCwd();
					module = new Module(name);
					module.filename = path.join(base, name);
					module.paths = Module._nodeModulePaths(base);
					globalThis.__filename = name;
					globalThis.__dirname = '.';
				} else {
					globalThis.__filename = name;
					globalThis.__dirname = path.isAbsolute(name) ? path.dirname(name) : '.';
					if (kind === 'esm') {
						entryMainURL = name === '[stdin]' ? filePathToURL(tryGetCwd()).href + '/[eval1]' : filePathToURL(name).href;
						entryModuleKey = entryMainURL;
					}
					return;
				}
				entryModule = module;
				globalThis.module = module;
				globalThis.exports = module.exports;
				globalThis.require = makeRequireFunction(module);
			},
			// loadMemoryEntry evaluates the program's ES module entry whose
			// source is not a file's (programLoadMemoryEntry).
			loadMemoryEntry: programLoadMemoryEntry,

			// runEntry(entry, shape) runs the entry: a script for shape
			// 'script'; for 'function' a function, or the source of a
			// function expression, of the entry's import function and its
			// import.meta function (internal/importcall), which returns the
			// function that runs the entry, called with module.exports as
			// this for the main module; for 'async' one that returns the
			// Promise of an entry with top-level await. What it throws is
			// uncaught.
			runEntry: function(entry, shape) {
				var result = entry;
				if (entryKind === 'esm') {
					var evaluation;
					var previousStatCache = statCache;
					if (previousStatCache === null) statCache = new resolutionMapConstructor();
					try {
						evaluation = entryName === '[stdin]' || entryFromMemory ? programLoadMemoryEntry(entry) : loadImport(entryName, entryMainURL, { __proto__: null }, 'entry');
					} catch (error) {
						webEvents.reportException(error);
						return;
					} finally {
						statCache = previousStatCache;
					}
					followEntry(evaluation);
					if (!programEnded) eventLoop.afterCallback();
					return;
				}
				// The main module runs as _compile runs a module.
				var main = entryKind === 'main';
				if (main) {
					if (requireDepth === 0) statCache = new resolutionMapConstructor();
					entryModule[kIsExecuting] = true;
				}
				try {
					// The entry's script is one of the loader's
					// (compiledScripts): a function's source text is that of
					// runfile.go's entrySource but for its parentheses.
					if (typeof entry !== 'function') {
						var entryURL = stringReplace(entryName, /[\r\n]/g, ' ');
						var entryScript = entry + '\n//# sourceURL=' + entryURL;
						mapSet(compiledScripts, entryURL, entryScript);
						result = indirectEval(entryScript);
					} else {
						mapSet(compiledScripts, entryName, entry);
					}
					if (shape !== 'script') {
						var entryFunction = result(importFunction(programReferrer()), programImportMeta());
						result = reflectApply(entryFunction, main ? entryModule.exports : undefined, []);
					}
				} catch (error) {
					webEvents.reportException(error);
					return;
				} finally {
					if (main) {
						entryModule[kIsExecuting] = false;
						if (requireDepth === 0) statCache = null;
					}
				}
				if (shape === 'async') {
					followEntry(result);
				} else if (entryKind === 'main') {
					entryModule.loaded = true;
				}
				// The ticks the entry queued run now, before its microtasks.
				if (!programEnded) eventLoop.afterCallback();
			},
			// beforeExit() emits beforeExit, once the event loop has no work
			// left, and reports whether process had listeners for it.
			beforeExit: function() {
				if (programEnded) return false;
				var listened = emitProcessEvent('beforeExit');
				if (!programEnded) eventLoop.afterCallback();
				return listened;
			},
			// unsettledAwaitWarning finds the pending top-level await of the
			// entry's graph and formats the warning Node's module loader
			// prints. moduleAwaitPoints holds the original source position
			// that __go_module_compile parses out of each async module.
			unsettledAwaitWarning: programUnsettledAwaitWarning,

			// exit() emits exit, unless the program is exiting already, and
			// returns the exit code. An entry with top-level await that has
			// not settled makes it 13, unless process.exitCode is set, as in
			// Node.
			exit: function() {
				if (!programEnded) {
					if (entryPending && currentExitCode(undefined) === undefined) {
						entryPending = false;
						try {
							var warning = programUnsettledAwaitWarning();
							if (typeof console !== 'undefined' && console.error) {
								console.error('%s', warning);
							}
						} catch (_) {}
						p.exitCode = 13;
					}
					if (!p._exiting) {
						p._exiting = true;
						emitProcessEvent('exit');
					}
				}
				return currentExitCode(0);
			},
			// finish() ends the program: later exceptions are reported as in
			// any Runtime.
			finish: function() {
				programEnd = null;
				programStopped = null;
				programInWorker = false;
				programEnded = false;
				eventLoop.resetTicks();
			}
		},
		writable: false,
		enumerable: false,
		configurable: false
	});
})();
`
	src = strings.Replace(src, "__NODE_FS__", strconv.FormatBool(nodefs.Supported), 1)
	src = strings.Replace(src, "__NODE_NET__", strconv.FormatBool(nodeNetPorted), 1)
	src = strings.Replace(src, "__PLATFORM__", guessPlatform(), 1)
	src = strings.Replace(src, "__ARCH__", guessArch(), 1)
	src = strings.Replace(src, "__USER_AGENT__", userAgent, 1)
	src = strings.ReplaceAll(src, "__IMPORT_BINDING__", importcall.Binding)
	src = strings.ReplaceAll(src, "__IMPORT_META_BINDING__", importcall.MetaBinding)
	return src
}
