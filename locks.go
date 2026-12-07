package ramune

import (
	"errors"
	"sync"
)

// Web Locks as Node.js v26.14.0 has them: src/node_locks.cc's lock manager,
// reached from nodebinding/locks.js through the native __go_locks.
//
// Node has one lock manager for the process. Ramune can run several
// independent Runtimes in one Go process, and query() exposes the names of a
// manager's locks, so one Runtime made by New has a manager of its own. A
// worker thread shares its parent's manager, recursively, as the threads of
// Node's process share theirs; two Runtimes made by New never see each
// other's locks.
//
// A lock request or release of one Runtime can make another Runtime's
// request grantable. Like a worker message, that wakeup only wakes the
// target Runtime (Wake): the target's event loop runs the queue pass and
// calls its JavaScript. No goroutine calls another Runtime's engine. Node
// does not keep an event loop alive for a pending lock request or a held
// lock (a program whose callback promise never settles exits), so HasActive
// is false.

// webLockManager is the shared state of one Runtime tree.
type webLockManager struct {
	mu      sync.Mutex
	clients map[*webLockClient]struct{}
	held    []*webLockHeld
	pending []*webLockRequest
	stolen  map[*webLockClient]map[int64]bool
	cleaned bool
}

// webLockClient is one Runtime's environment in a manager.
type webLockClient struct {
	r   *Runtime
	mgr *webLockManager

	mu            sync.Mutex
	events        []webLockEvent
	processQueued bool
	onEvent       *JSFunc
	closed        bool
}

type webLockEvent struct {
	kind string
	id   int64
}

type webLockRequest struct {
	client      *webLockClient
	id          int64
	name        string
	clientID    string
	mode        string
	steal       bool
	ifAvailable bool
}

type webLockHeld struct {
	client   *webLockClient
	id       int64
	name     string
	clientID string
	mode     string
	stolen   bool
}

// withWebLocks gives a worker's Runtime its parent's lock manager.
func withWebLocks(mgr *webLockManager) Option {
	return func(c *config) { c.webLocks = mgr }
}

// installWebLocks registers __go_locks, the native of nodebinding/locks.js.
func (r *Runtime) installWebLocks() error {
	mgr := r.webLocks
	if mgr == nil {
		mgr = &webLockManager{
			clients: map[*webLockClient]struct{}{},
			stolen:  map[*webLockClient]map[int64]bool{},
		}
		r.webLocks = mgr
	}
	client := &webLockClient{r: r, mgr: mgr}
	mgr.mu.Lock()
	mgr.clients[client] = struct{}{}
	mgr.mu.Unlock()
	r.webLockClient = client
	r.customTickMgrs = append(r.customTickMgrs, client)
	return r.registerFuncLocked("__go_locks", func(args []any) (any, error) {
		op, _ := goFuncArg(args, 0).(string)
		return client.call(op, args[1:])
	})
}

func (c *webLockClient) call(op string, args []any) (any, error) {
	switch op {
	case "onEvent":
		// onEvent(fn): fn(kind, id) receives this Runtime's lock events.
		fn, _ := goFuncArg(args, 0).(*JSFunc)
		c.mu.Lock()
		old := c.onEvent
		c.onEvent = fn
		c.mu.Unlock()
		if old != nil {
			_ = old.Close()
		}
		return nil, nil
	case "request":
		// The name is its UTF-16 code units in little-endian bytes, so a
		// lone surrogate survives the trip through Go, which a JS string
		// converted to UTF-8 would not.
		nameBytes := append([]byte(nil), goFuncBytesArg(args, 1)...)
		req := &webLockRequest{
			client:      c,
			id:          int64(goFuncIntArg(args, 0)),
			name:        string(nameBytes),
			clientID:    goFuncStringArg(args, 2),
			mode:        goFuncStringArg(args, 3),
			steal:       goFuncBoolArg(args, 4),
			ifAvailable: goFuncBoolArg(args, 5),
		}
		mgr := c.mgr
		mgr.mu.Lock()
		c.mu.Lock()
		closed := c.closed
		c.mu.Unlock()
		if !closed {
			if req.steal {
				mgr.pending = append([]*webLockRequest{req}, mgr.pending...)
			} else {
				mgr.pending = append(mgr.pending, req)
			}
		}
		mgr.mu.Unlock()
		return nil, nil
	case "process":
		return c.processOne(), nil
	case "release":
		// release(id) removes the held lock. It reports whether the lock was
		// stolen, which the binding needs when the callback promise settled
		// before this Runtime took the steal event.
		stolen := c.release(int64(goFuncIntArg(args, 0)))
		return stolen, nil
	case "query":
		return c.query(), nil
	}
	return nil, errors.New("locks: unknown operation " + op)
}

// isGrantableLocked is node_locks.cc's IsGrantable, with stolen locks gone:
// a stolen lock is released at once, as the Web Locks standard's steal step
// has it, rather than blocking later requests until its owner's queue pass.
func (m *webLockManager) isGrantableLocked(req *webLockRequest) bool {
	if req.steal {
		return true
	}
	for _, held := range m.held {
		if held.name != req.name {
			continue
		}
		if req.mode == "exclusive" || held.mode == "exclusive" {
			return false
		}
	}
	return true
}

// queueEventLocked wakes a client with an event. The manager's lock is held.
func (m *webLockManager) queueEventLocked(client *webLockClient, kind string, id int64) {
	client.mu.Lock()
	if !client.closed {
		if kind != "process" || !client.processQueued {
			if kind == "process" {
				client.processQueued = true
			}
			client.events = append(client.events, webLockEvent{kind: kind, id: id})
		}
	}
	client.mu.Unlock()
	client.r.Wake()
}

// processOne is one pass of node_locks.cc's ProcessQueue for this client:
// the first request of its own that can make progress, or null. Requests of
// other clients that can make progress wake their clients.
func (c *webLockClient) processOne() any {
	m := c.mgr
	m.mu.Lock()
	defer m.mu.Unlock()

	firstSeen := map[string]*webLockRequest{}
	for i, req := range m.pending {
		first := firstSeen[req.name]
		if first == nil {
			first = req
			firstSeen[req.name] = req
		}
		waitForEarlier := false
		if first != req && (req.mode == "exclusive" || first.mode == "exclusive") {
			waitForEarlier = true
		}
		grantable := !waitForEarlier && m.isGrantableLocked(req)
		if req.client != c {
			if grantable || req.ifAvailable {
				m.queueEventLocked(req.client, "process", 0)
			}
			continue
		}
		if !grantable {
			if !req.ifAvailable {
				continue
			}
			m.pending = append(m.pending[:i], m.pending[i+1:]...)
			return jsArray{"miss", float64(req.id)}
		}

		m.pending = append(m.pending[:i], m.pending[i+1:]...)
		stolenIDs := jsArray{}
		if req.steal {
			kept := m.held[:0]
			for _, held := range m.held {
				if held.name != req.name {
					kept = append(kept, held)
					continue
				}
				held.stolen = true
				if m.stolen[held.client] == nil {
					m.stolen[held.client] = map[int64]bool{}
				}
				m.stolen[held.client][held.id] = true
				if held.client == c {
					stolenIDs = append(stolenIDs, float64(held.id))
				} else {
					m.queueEventLocked(held.client, "stolen", held.id)
				}
			}
			m.held = kept
		}
		m.held = append(m.held, &webLockHeld{
			client: c, id: req.id, name: req.name, clientID: req.clientID, mode: req.mode,
		})
		return jsArray{"grant", float64(req.id), []byte(req.name), req.mode, req.clientID, stolenIDs}
	}
	return nil
}

// release removes the client's held lock id and wakes the clients whose
// requests can now make progress. It reports whether the lock had been
// stolen.
func (c *webLockClient) release(id int64) bool {
	m := c.mgr
	m.mu.Lock()
	defer m.mu.Unlock()
	stolen := false
	if ids := m.stolen[c]; ids != nil && ids[id] {
		stolen = true
		delete(ids, id)
		if len(ids) == 0 {
			delete(m.stolen, c)
		}
	}
	for i, held := range m.held {
		if held.client == c && held.id == id {
			stolen = stolen || held.stolen
			m.held = append(m.held[:i], m.held[i+1:]...)
			break
		}
	}
	m.wakeProgressLocked()
	return stolen
}

// wakeProgressLocked wakes every client that has a request which can make
// progress. It is a coarser version of ProcessQueue's scan, used where the
// exact scan's answer only matters once that client runs its own pass.
func (m *webLockManager) wakeProgressLocked() {
	firstSeen := map[string]*webLockRequest{}
	for _, req := range m.pending {
		first := firstSeen[req.name]
		if first == nil {
			first = req
			firstSeen[req.name] = req
		}
		waitForEarlier := false
		if first != req && (req.mode == "exclusive" || first.mode == "exclusive") {
			waitForEarlier = true
		}
		if (!waitForEarlier && m.isGrantableLocked(req)) || req.ifAvailable {
			m.queueEventLocked(req.client, "process", 0)
		}
	}
}

func lockInfoJS(name, mode, clientID string) jsArray {
	return jsArray{[]byte(name), mode, clientID}
}

// query is node_locks.cc's Query: the locks and pending requests of this
// client only. Entries cross as flat arrays; the binding makes objects of
// them, so their property order is the dictionary's.
func (c *webLockClient) query() any {
	m := c.mgr
	m.mu.Lock()
	defer m.mu.Unlock()
	held := jsArray{}
	for _, lock := range m.held {
		if lock.client == c {
			held = append(held, lockInfoJS(lock.name, lock.mode, lock.clientID))
		}
	}
	pending := jsArray{}
	for _, req := range m.pending {
		if req.client == c {
			pending = append(pending, lockInfoJS(req.name, req.mode, req.clientID))
		}
	}
	return jsArray{held, pending}
}

// ProcessEvents delivers the events that other Runtimes queued for this one.
func (c *webLockClient) ProcessEvents(r *Runtime) {
	c.mu.Lock()
	events := c.events
	c.events = nil
	c.processQueued = false
	onEvent := c.onEvent
	c.mu.Unlock()
	for _, ev := range events {
		if onEvent != nil {
			_, _ = onEvent.callLocked(ev.kind, float64(ev.id))
		}
	}
}

// HasActive is false: Node does not keep an event loop alive for a pending
// lock request or a held lock.
func (c *webLockClient) HasActive() bool { return false }

// Close is the environment cleanup of node_locks.cc: the Runtime's held
// locks are released and its pending requests dropped, waking the others.
func (c *webLockClient) Close() {
	m := c.mgr
	m.mu.Lock()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		m.mu.Unlock()
		return
	}
	c.closed = true
	c.events = nil
	onEvent := c.onEvent
	c.onEvent = nil
	c.mu.Unlock()

	held := m.held[:0]
	for _, lock := range m.held {
		if lock.client != c {
			held = append(held, lock)
		}
	}
	m.held = held
	pending := m.pending[:0]
	for _, req := range m.pending {
		if req.client != c {
			pending = append(pending, req)
		}
	}
	m.pending = pending
	delete(m.stolen, c)
	delete(m.clients, c)
	m.wakeProgressLocked()
	m.mu.Unlock()
	if onEvent != nil {
		_ = onEvent.Close()
	}
}
