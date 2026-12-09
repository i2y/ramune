package ramune

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"

	"github.com/i2y/ramune/internal/nodefs"
)

// fsManager handles asynchronous filesystem operations.
type fsManager struct {
	mu       sync.Mutex
	events   []fsEvent
	wakeFn   func()
	pending  atomic.Int32 // number of in-flight async ops
	payloads *bytePayloadStore
}

type fsEvent struct {
	ID         int    `json:"id"`
	Kind       string `json:"kind"`                // "readFile", "writeFile", "stat", "readdir"
	Data       string `json:"data"`                // result data or error message
	PayloadID  int    `json:"payloadId,omitempty"` // readFile bytes in the payload store
	Err        bool   `json:"err"`                 // true if error
	Code       string `json:"code,omitempty"`      // error code: "ENOENT", "EACCES", etc.
	Permission string `json:"permission,omitempty"`
	Resource   string `json:"resource,omitempty"`
}

func fsErrorCode(err error) string {
	if name, ok := uvErrorName(uvErrorOf(err)); ok && name != "EIO" {
		return name
	}
	if errors.Is(err, os.ErrNotExist) {
		return "ENOENT"
	}
	if errors.Is(err, os.ErrPermission) {
		return "EACCES"
	}
	if errors.Is(err, os.ErrExist) {
		return "EEXIST"
	}
	return "ERR"
}

func newFSManager(payloads *bytePayloadStore) *fsManager {
	return &fsManager{payloads: payloads}
}

// deny delivers err, a refusal of the Runtime's permission policy, as the
// result of operation id instead of running it.
func (fm *fsManager) deny(id int, kind, permission, path string, err error) {
	fm.mu.Lock()
	fm.events = append(fm.events, fsEvent{ID: id, Kind: kind, Err: true, Data: err.Error(), Code: "ERR_ACCESS_DENIED", Permission: permission, Resource: path})
	fm.mu.Unlock()
	if fm.wakeFn != nil {
		fm.wakeFn()
	}
}

func (fm *fsManager) readFile(id int, path string) {
	fm.pending.Add(1)
	go func() {
		data, err := os.ReadFile(path)
		fm.pending.Add(-1)
		fm.mu.Lock()
		if err != nil {
			fm.events = append(fm.events, fsEvent{ID: id, Kind: "readFile", Err: true, Data: err.Error(), Code: fsErrorCode(err)})
		} else {
			fm.events = append(fm.events, fsEvent{ID: id, Kind: "readFile", PayloadID: fm.payloads.add(data)})
		}
		fm.mu.Unlock()
		if fm.wakeFn != nil {
			fm.wakeFn()
		}
	}()
}

func (fm *fsManager) writeFile(id int, path string, content []byte) {
	fm.pending.Add(1)
	go func() {
		err := os.WriteFile(path, content, 0644)
		fm.pending.Add(-1)
		fm.mu.Lock()
		if err != nil {
			fm.events = append(fm.events, fsEvent{ID: id, Kind: "writeFile", Err: true, Data: err.Error(), Code: fsErrorCode(err)})
		} else {
			fm.events = append(fm.events, fsEvent{ID: id, Kind: "writeFile"})
		}
		fm.mu.Unlock()
		if fm.wakeFn != nil {
			fm.wakeFn()
		}
	}()
}

func (fm *fsManager) stat(id int, path string) {
	fm.pending.Add(1)
	go func() {
		info, err := os.Stat(path)
		fm.pending.Add(-1)
		fm.mu.Lock()
		if err != nil {
			fm.events = append(fm.events, fsEvent{ID: id, Kind: "stat", Err: true, Data: err.Error(), Code: fsErrorCode(err)})
		} else {
			s := map[string]any{
				"isFile":      !info.IsDir(),
				"isDirectory": info.IsDir(),
				"size":        info.Size(),
				"mtimeMs":     float64(info.ModTime().UnixMilli()),
			}
			data, _ := json.Marshal(s)
			fm.events = append(fm.events, fsEvent{ID: id, Kind: "stat", Data: string(data)})
		}
		fm.mu.Unlock()
		if fm.wakeFn != nil {
			fm.wakeFn()
		}
	}()
}

func (fm *fsManager) readdir(id int, path string) {
	fm.pending.Add(1)
	go func() {
		entries, err := os.ReadDir(path)
		fm.pending.Add(-1)
		fm.mu.Lock()
		if err != nil {
			fm.events = append(fm.events, fsEvent{ID: id, Kind: "readdir", Err: true, Data: err.Error(), Code: fsErrorCode(err)})
		} else {
			names := make([]string, len(entries))
			for i, e := range entries {
				names[i] = e.Name()
			}
			data, _ := json.Marshal(names)
			fm.events = append(fm.events, fsEvent{ID: id, Kind: "readdir", Data: string(data)})
		}
		fm.mu.Unlock()
		if fm.wakeFn != nil {
			fm.wakeFn()
		}
	}()
}

func (fm *fsManager) processEvents(r *Runtime) {
	fm.mu.Lock()
	events := fm.events
	fm.events = nil
	fm.mu.Unlock()

	if len(events) == 0 {
		return
	}

	data, _ := json.Marshal(events)
	r.execLocked(fmt.Sprintf(`
		if (typeof __fsDeliverEvents === 'function') {
			__fsDeliverEvents(%q);
		}
	`, string(data)))
}

func (fm *fsManager) hasActive() bool {
	if fm.pending.Load() > 0 {
		return true
	}
	fm.mu.Lock()
	defer fm.mu.Unlock()
	return len(fm.events) > 0
}

// installAsyncFS sets up the async fs Go callbacks and JS delivery function
// of the polyfill fs, which is require('fs') only where internal/nodefs has
// no port of libuv's file system (fs_node.go).
func (r *Runtime) installAsyncFS() error {
	if nodefs.Supported {
		return nil
	}
	fm := newFSManager(r.bytePayloads)
	fm.wakeFn = r.Wake
	r.fsMgr = fm

	if err := r.registerFuncLocked("__go_async_fs_read", func(args []any) (any, error) {
		if len(args) < 2 {
			return nil, fmt.Errorf("async readFile: id and path required")
		}
		id := int(args[0].(float64))
		path, _ := args[1].(string)
		if err := r.perms.CheckRead(path); err != nil {
			fm.deny(id, "readFile", "FileSystemRead", path, err)
			return nil, nil
		}
		fm.readFile(id, path)
		return nil, nil
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_async_fs_write", func(args []any) (any, error) {
		if len(args) < 3 {
			return nil, fmt.Errorf("async writeFile: id, path, and data required")
		}
		id := int(args[0].(float64))
		path, _ := args[1].(string)
		data, _ := args[2].([]byte)
		if err := r.perms.CheckWrite(path); err != nil {
			fm.deny(id, "writeFile", "FileSystemWrite", path, err)
			return nil, nil
		}
		fm.writeFile(id, path, data)
		return nil, nil
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_async_fs_stat", func(args []any) (any, error) {
		if len(args) < 2 {
			return nil, fmt.Errorf("async stat: id and path required")
		}
		id := int(args[0].(float64))
		path, _ := args[1].(string)
		if err := r.perms.CheckRead(path); err != nil {
			fm.deny(id, "stat", "FileSystemRead", path, err)
			return nil, nil
		}
		fm.stat(id, path)
		return nil, nil
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_async_fs_readdir", func(args []any) (any, error) {
		if len(args) < 2 {
			return nil, fmt.Errorf("async readdir: id and path required")
		}
		id := int(args[0].(float64))
		path, _ := args[1].(string)
		if err := r.perms.CheckRead(path); err != nil {
			fm.deny(id, "readdir", "FileSystemRead", path, err)
			return nil, nil
		}
		fm.readdir(id, path)
		return nil, nil
	}); err != nil {
		return err
	}

	return r.execLocked(asyncFSJSSource())
}

func asyncFSJSSource() string {
	return `
(function() {
	var requireNode = globalThis.__ramuneUtil.requireNode;
	var takeBytePayload = globalThis.__ramuneUtil.bytePayloadTake;
	var _fsCallbacks = {};
	var _fsNextID = 1;

	globalThis.__fsDeliverEvents = function(eventsJSON) {
		var events = JSON.parse(eventsJSON);
		for (var i = 0; i < events.length; i++) {
			(function(ev) {
				globalThis.__eventLoop.queueTask(function() {
					var cb = _fsCallbacks[ev.id];
					if (!cb) {
						if (ev.payloadId) takeBytePayload(ev.payloadId);
						return;
					}
					delete _fsCallbacks[ev.id];
					if (ev.err) {
						var err = new Error(ev.data);
						err.code = ev.code || 'ERR';
						if (ev.permission !== undefined) err.permission = ev.permission;
						if (ev.resource !== undefined) err.resource = ev.resource;
						cb.reject(err);
					} else {
						cb.resolve(ev.payloadId ? takeBytePayload(ev.payloadId) : ev.data);
					}
				});
			})(events[i]);
		}
	};

	// Patch fs module to add real async methods.
	var fs = globalThis.__ramuneUtil.loadBuiltinModule('fs');
	if (!fs) return;

	function fsAsync(goFn, id, args, resolveFn, rejectFn) {
		_fsCallbacks[id] = { resolve: resolveFn, reject: rejectFn };
		goFn.apply(null, [id].concat(args));
	}

	fs.readFile = function(path, opts, cb) {
		if (typeof opts === 'function') { cb = opts; opts = null; }
		var encoding = typeof opts === 'string' ? opts : (opts && opts.encoding);
		var id = _fsNextID++;
		function convert(u8) {
			var B = requireNode('buffer').Buffer;
			var buf = B.from(u8.buffer, u8.byteOffset, u8.byteLength);
			return encoding ? buf.toString(encoding) : buf;
		}
		if (cb) {
			fsAsync(__go_async_fs_read, id, [String(path)],
				function(data) { cb(null, convert(data)); },
				function(err) { cb(err); });
		} else {
			var p = {};
			var promise = new Promise(function(res, rej) { p.resolve = res; p.reject = rej; });
			fsAsync(__go_async_fs_read, id, [String(path)],
				function(data) { p.resolve(convert(data)); },
				function(err) { p.reject(err); });
			return promise;
		}
	};

	fs.writeFile = function(path, data, opts, cb) {
		if (typeof opts === 'function') { cb = opts; opts = null; }
		var id = _fsNextID++;
		if (cb) {
			fsAsync(__go_async_fs_write, id, [String(path), typeof data === 'string' ? requireNode('buffer').Buffer.from(data, (typeof opts === 'string' ? opts : (opts && opts.encoding)) || 'utf8') : data],
				function() { cb(null); }, function(err) { cb(err); });
		} else {
			var p = {};
			var promise = new Promise(function(res, rej) { p.resolve = res; p.reject = rej; });
			fsAsync(__go_async_fs_write, id, [String(path), typeof data === 'string' ? requireNode('buffer').Buffer.from(data, (typeof opts === 'string' ? opts : (opts && opts.encoding)) || 'utf8') : data],
				function() { p.resolve(); }, function(err) { p.reject(err); });
			return promise;
		}
	};

	fs.stat = function(path, cb) {
		var id = _fsNextID++;
		function parse(raw) {
			var s = JSON.parse(raw);
			return { isFile: function() { return s.isFile; }, isDirectory: function() { return s.isDirectory; }, size: s.size, mtimeMs: s.mtimeMs, mtime: new Date(s.mtimeMs) };
		}
		if (cb) {
			fsAsync(__go_async_fs_stat, id, [String(path)],
				function(data) { cb(null, parse(data)); }, function(err) { cb(err); });
		} else {
			var p = {};
			var promise = new Promise(function(res, rej) { p.resolve = res; p.reject = rej; });
			fsAsync(__go_async_fs_stat, id, [String(path)],
				function(data) { p.resolve(parse(data)); }, function(err) { p.reject(err); });
			return promise;
		}
	};

	fs.readdir = function(path, opts, cb) {
		if (typeof opts === 'function') { cb = opts; opts = null; }
		var id = _fsNextID++;
		if (cb) {
			fsAsync(__go_async_fs_readdir, id, [String(path)],
				function(data) { cb(null, JSON.parse(data)); }, function(err) { cb(err); });
		} else {
			var p = {};
			var promise = new Promise(function(res, rej) { p.resolve = res; p.reject = rej; });
			fsAsync(__go_async_fs_readdir, id, [String(path)],
				function(data) { p.resolve(JSON.parse(data)); }, function(err) { p.reject(err); });
			return promise;
		}
	};

	// Override fs.promises to use the async versions.
	fs.promises.readFile = function(path, opts) { return fs.readFile(path, opts); };
	fs.promises.writeFile = function(path, data, opts) { return fs.writeFile(path, data, opts); };
	fs.promises.stat = function(path) { return fs.stat(path); };
	fs.promises.readdir = function(path, opts) { return fs.readdir(path, opts); };
})();
`
}
