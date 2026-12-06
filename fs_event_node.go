package ramune

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/fsnotify/fsnotify"
	"github.com/i2y/ramune/internal/nodefs"
)

// The watches of nodebinding/fs_event_wrap.js's FSEvent handles, libuv's
// uv_fs_event_t, over fsnotify (inotify on Linux, kqueue on macOS). As
// libuv reports them, an event names the entry of a watched directory it is
// about, or the watched file itself by its base name, and is a rename
// (an entry made, removed or renamed) or a change (its contents or
// attributes); a recursive watch, which only macOS and Windows take from
// Node's fs.watch (Linux's is internal/fs/recursive_watch.js), names
// entries by their path below the watched directory. libuv's macOS backend
// is FSEvents for a directory, whose coalesced events fsnotify's kqueue
// does not reproduce event for event.

// An fsEventWatch is one FSEvent handle's watch.
type fsEventWatch struct {
	id        int
	root      string // the watched path, cleaned
	isDir     bool
	recursive bool
	watcher   *fsnotify.Watcher
	ref       bool // whether it keeps the event loop alive (uv_ref)
	closed    bool
}

// An fsWatchNotice is an event of a watch for the binding's onWatch.
type fsWatchNotice struct {
	id     int
	rename bool
	name   string
}

type fsEventWatches struct {
	mu      sync.Mutex
	watches map[int]*fsEventWatch
	events  []fsWatchNotice
	nextID  int
	onWatch *JSFunc
}

// watchStart is uv_fs_event_start: the handle's number, or libuv's error
// code.
func (m *nodeFsManager) watchStart(path string, recursive bool) any {
	root := filepath.Clean(path)
	info, err := os.Stat(root)
	if err != nil {
		return fsCode(nodefs.ErrorCode(err))
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return fsCode(nodefs.ErrorCode(err))
	}
	if err := w.Add(root); err != nil {
		w.Close()
		return fsCode(nodefs.ErrorCode(err))
	}
	isDir := info.IsDir()
	watch := &fsEventWatch{root: root, isDir: isDir, recursive: recursive && isDir, watcher: w, ref: true}
	if watch.recursive {
		addSubdirectories(w, root)
	}
	ws := &m.watches
	ws.mu.Lock()
	ws.nextID++
	watch.id = ws.nextID
	ws.watches[watch.id] = watch
	ws.mu.Unlock()
	go m.readWatch(watch)
	return float64(watch.id)
}

// addSubdirectories watches the directories below dir, for a recursive
// watch.
func addSubdirectories(w *fsnotify.Watcher, dir string) {
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && p != dir {
			_ = w.Add(p)
		}
		return nil
	})
}

// readWatch takes a watch's events until it closes.
func (m *nodeFsManager) readWatch(watch *fsEventWatch) {
	ws := &m.watches
	for {
		select {
		case event, ok := <-watch.watcher.Events:
			if !ok {
				return
			}
			name, ok := watch.eventName(event.Name)
			if !ok {
				continue
			}
			rename := event.Op&(fsnotify.Create|fsnotify.Remove|fsnotify.Rename) != 0
			if watch.recursive && event.Op&fsnotify.Create != 0 {
				if info, err := os.Lstat(event.Name); err == nil && info.IsDir() {
					_ = watch.watcher.Add(event.Name)
					addSubdirectories(watch.watcher, event.Name)
				}
			}
			ws.mu.Lock()
			if watch.closed {
				ws.mu.Unlock()
				return
			}
			ws.events = append(ws.events, fsWatchNotice{id: watch.id, rename: rename, name: name})
			ws.mu.Unlock()
			m.r.Wake()
		case _, ok := <-watch.watcher.Errors:
			if !ok {
				return
			}
		}
	}
}

// eventName is the name libuv reports for an event on path: below a
// watched directory its path from there (an entry's name unless the watch
// is recursive), else the base name of the watched file.
func (watch *fsEventWatch) eventName(path string) (string, bool) {
	path = filepath.Clean(path)
	if !watch.isDir || path == watch.root {
		return filepath.Base(path), true
	}
	rel, ok := strings.CutPrefix(path, watch.root+string(filepath.Separator))
	if !ok || rel == "" {
		return "", false
	}
	if !watch.recursive && strings.ContainsRune(rel, filepath.Separator) {
		return "", false
	}
	return rel, true
}

// watchClose is uv_close of the handle.
func (m *nodeFsManager) watchClose(id int) {
	ws := &m.watches
	ws.mu.Lock()
	watch := ws.watches[id]
	if watch != nil {
		watch.closed = true
		delete(ws.watches, id)
	}
	ws.mu.Unlock()
	if watch != nil {
		watch.watcher.Close()
	}
}

// watchRef is uv_ref and uv_unref of the handle.
func (m *nodeFsManager) watchRef(id int, ref bool) {
	ws := &m.watches
	ws.mu.Lock()
	if watch := ws.watches[id]; watch != nil {
		watch.ref = ref
	}
	ws.mu.Unlock()
}

// deliverWatchEvents hands the events to the binding, on the engine thread.
func (m *nodeFsManager) deliverWatchEvents() {
	ws := &m.watches
	ws.mu.Lock()
	events := ws.events
	ws.events = nil
	onWatch := ws.onWatch
	ws.mu.Unlock()
	if onWatch == nil {
		return
	}
	for _, e := range events {
		// The binding queues the event's task, which calls onchange.
		_, _ = onWatch.callLocked(float64(e.id), 0.0, e.rename, fsName(e.name))
	}
}

// watchesActive: a watch the script has not unref'ed keeps the event loop
// alive.
func (m *nodeFsManager) watchesActive() bool {
	ws := &m.watches
	ws.mu.Lock()
	defer ws.mu.Unlock()
	if len(ws.events) > 0 {
		return true
	}
	for _, watch := range ws.watches {
		if watch.ref {
			return true
		}
	}
	return false
}

func (m *nodeFsManager) closeWatches() {
	ws := &m.watches
	ws.mu.Lock()
	watches := ws.watches
	ws.watches = map[int]*fsEventWatch{}
	ws.events = nil
	onWatch := ws.onWatch
	ws.onWatch = nil
	for _, watch := range watches {
		watch.closed = true
	}
	ws.mu.Unlock()
	for _, watch := range watches {
		watch.watcher.Close()
	}
	if onWatch != nil {
		_ = onWatch.Close()
	}
}
