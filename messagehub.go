package ramune

import (
	"encoding/json"
	"sync"
)

// The message hub entangles MessagePorts that live in different Runtimes:
// the port pair between a Worker and its parent, and the ports of a
// MessageChannel once one of them has been transferred to another Runtime.
// An endpoint belongs to one Runtime at a time, its owner. A message posted
// on an endpoint goes into the queue of the endpoint entangled with it, and
// the owner's event loop delivers it. An endpoint that a message transfers
// has no owner until the Runtime that receives the message adopts it, and
// its queue keeps what was posted to it meanwhile.
//
// Messages are serialized records (webmessaging.go's portable
// serialization): JSON text, the ArrayBuffer contents it refers to, the
// memories of the SharedArrayBuffers it carries, and the endpoints
// transferred with it. The hub also carries a Worker's control
// messages to its parent (online, error, exit) on the parent's endpoint, so
// that the parent receives them in order with the worker's messages.

// hubMessage is a message in an endpoint's queue. kind is "" for a message
// that script posted; otherwise it names a control message.
type hubMessage struct {
	kind    string
	data    string
	buffers [][]byte
	shared  []sharedBlockRef
	ports   []uint64
	code    int
}

type hubEndpoint struct {
	id    uint64
	peer  *hubEndpoint // nil once disentangled
	owner *messagePortManager
	queue []*hubMessage
	// closed is set when the endpoint's own port is closed. peerClosed is
	// set when the entangled endpoint was closed, and closeDelivered once
	// the owner was told so.
	closed         bool
	peerClosed     bool
	closeDelivered bool
	// refed reports whether the endpoint keeps its owner's event loop
	// alive: Node's MessagePort ref() and unref().
	refed bool
	// ready reports whether the endpoint is in its owner's ready list.
	ready bool
}

type messageHub struct {
	mu        sync.Mutex
	endpoints map[uint64]*hubEndpoint
	next      uint64
}

// processMessageHub is the hub of every Runtime of the process.
var processMessageHub = &messageHub{endpoints: map[uint64]*hubEndpoint{}}

// pair creates two entangled endpoints owned by owner.
func (h *messageHub) pair(owner *messagePortManager) (uint64, uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.next++
	a := &hubEndpoint{id: h.next}
	h.next++
	b := &hubEndpoint{id: h.next}
	a.peer, b.peer = b, a
	h.endpoints[a.id] = a
	h.endpoints[b.id] = b
	h.setOwnerLocked(a, owner)
	h.setOwnerLocked(b, owner)
	return a.id, b.id
}

// setOwnerLocked moves e to owner, which may be nil.
func (h *messageHub) setOwnerLocked(e *hubEndpoint, owner *messagePortManager) {
	if e.owner != nil {
		delete(e.owner.owned, e.id)
	}
	e.owner = owner
	e.ready = false
	if owner != nil {
		owner.owned[e.id] = e
	}
}

// markReadyLocked puts e in its owner's ready list and wakes the owner.
func (h *messageHub) markReadyLocked(e *hubEndpoint) {
	if e.owner == nil || e.ready {
		return
	}
	e.ready = true
	e.owner.ready = append(e.owner.ready, e)
	e.owner.r.Wake()
}

// post puts m in the queue of the endpoint entangled with the endpoint id.
// A message posted on an endpoint that is closed, or whose entangled
// endpoint is, is dropped, and the endpoints it transfers are closed.
func (h *messageHub) post(id uint64, m *hubMessage) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.endpoints[id]
	if e == nil || e.closed || e.peer == nil || e.peer.closed {
		h.closeMessagePortsLocked(m)
		return
	}
	target := e.peer
	target.queue = append(target.queue, m)
	h.markReadyLocked(target)
}

// postTo puts m in the queue of the endpoint id itself: how a Worker's
// control messages reach its parent.
func (h *messageHub) postTo(id uint64, m *hubMessage) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.endpoints[id]
	if e == nil || e.closed {
		h.closeMessagePortsLocked(m)
		return
	}
	e.queue = append(e.queue, m)
	h.markReadyLocked(e)
}

// release gives up the endpoint id, which a message transfers.
func (h *messageHub) release(id uint64, owner *messagePortManager) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e := h.endpoints[id]; e != nil && e.owner == owner {
		h.setOwnerLocked(e, nil)
		e.refed = false
	}
}

// adopt makes owner the owner of the endpoint id, which a message it
// received transferred. It reports whether the endpoint exists.
func (h *messageHub) adopt(id uint64, owner *messagePortManager) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.endpoints[id]
	if e == nil || e.owner != nil {
		return false
	}
	h.setOwnerLocked(e, owner)
	if len(e.queue) != 0 || (e.peerClosed && !e.closeDelivered) {
		h.markReadyLocked(e)
	}
	return true
}

// close closes the endpoint id: it is disentangled, and the endpoint it was
// entangled with is told so. The messages still queued for it are dropped.
func (h *messageHub) close(id uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e := h.endpoints[id]; e != nil {
		h.closeLocked(e)
	}
}

func (h *messageHub) closeLocked(e *hubEndpoint) {
	if e.closed {
		return
	}
	e.closed = true
	e.refed = false
	for _, m := range e.queue {
		h.closeMessagePortsLocked(m)
	}
	e.queue = nil
	if peer := e.peer; peer != nil {
		e.peer = nil
		peer.peer = nil
		peer.peerClosed = true
		// An endpoint in transit learns it when it is adopted.
		h.markReadyLocked(peer)
	}
	h.forgetLocked(e)
}

// forgetLocked removes e from the hub once it is closed: it is no longer
// entangled, and its owner no longer has it.
func (h *messageHub) forgetLocked(e *hubEndpoint) {
	if e.closed && e.peer == nil {
		h.setOwnerLocked(e, nil)
		delete(h.endpoints, e.id)
	}
}

// closeMessagePortsLocked closes the endpoints a message that will not be
// delivered transfers.
func (h *messageHub) closeMessagePortsLocked(m *hubMessage) {
	for _, id := range m.ports {
		if e := h.endpoints[id]; e != nil {
			h.closeLocked(e)
		}
	}
}

func (h *messageHub) setRef(id uint64, owner *messagePortManager, refed bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e := h.endpoints[id]; e != nil && e.owner == owner && !e.closed {
		e.refed = refed
	}
}

// take removes the first message queued for the endpoint id, for
// receiveMessageOnPort and for draining a Worker's messages.
func (h *messageHub) take(id uint64, owner *messagePortManager) *hubMessage {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.endpoints[id]
	if e == nil || e.owner != owner || len(e.queue) == 0 {
		return nil
	}
	m := e.queue[0]
	e.queue[0] = nil
	e.queue = e.queue[1:]
	return m
}

// messagePortManager delivers the messages of the endpoints a Runtime owns.
type messagePortManager struct {
	r   *Runtime
	hub *messageHub
	// owned holds the endpoints the Runtime owns, and ready those with
	// something to deliver; both are guarded by hub.mu.
	owned map[uint64]*hubEndpoint
	ready []*hubEndpoint
	// deliver is the function of webmessaging.go that receives a message:
	// deliver(id, kind, data, ports, code, parcel, ...buffers), where ports
	// is a JSON array of endpoint ids and parcel holds the memories of the
	// message's SharedArrayBuffers for the call (sharedbuf.go), or is 0.
	// kind "close" tells that the entangled endpoint was closed.
	deliver *JSFunc
}

func newMessagePortManager(r *Runtime) *messagePortManager {
	return &messagePortManager{r: r, hub: processMessageHub, owned: map[uint64]*hubEndpoint{}}
}

// deliverMessage calls deliver with m. It runs on the engine goroutine:
// from ProcessEvents, or from a GoFunc (hub_receive).
func (pm *messagePortManager) deliverMessage(id uint64, m *hubMessage) error {
	if pm.deliver == nil {
		return nil
	}
	ports := "[]"
	if len(m.ports) != 0 {
		b, _ := json.Marshal(m.ports)
		ports = string(b)
	}
	var parcel uint64
	if len(m.shared) != 0 {
		parcel = putSABParcel(m.shared)
		// deliver unpacks it at once; what it leaves is dropped.
		defer takeSABParcel(parcel)
	}
	args := make([]any, 0, 6+len(m.buffers))
	args = append(args, float64(id), m.kind, m.data, ports, float64(m.code), float64(parcel))
	for _, b := range m.buffers {
		args = append(args, b)
	}
	_, err := pm.deliver.callLocked(args...)
	return err
}

func (pm *messagePortManager) ProcessEvents(r *Runtime) {
	h := pm.hub
	for {
		h.mu.Lock()
		if len(pm.ready) == 0 {
			h.mu.Unlock()
			return
		}
		e := pm.ready[0]
		pm.ready[0] = nil
		pm.ready = pm.ready[1:]
		e.ready = false
		if e.owner != pm {
			h.mu.Unlock()
			continue
		}
		queue := e.queue
		e.queue = nil
		closeNow := e.peerClosed && !e.closeDelivered
		if closeNow {
			e.closeDelivered = true
		}
		h.mu.Unlock()
		// The delivery function only queues the message's task, or emits
		// a Worker's events, which report their own exceptions.
		for _, m := range queue {
			_ = pm.deliverMessage(e.id, m)
		}
		if closeNow {
			_ = pm.deliverMessage(e.id, &hubMessage{kind: "close"})
		}
	}
}

// HasActive reports whether an endpoint the Runtime owns keeps its event loop
// alive: it is referenced and open, or has messages to deliver.
func (pm *messagePortManager) HasActive() bool {
	h := pm.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range pm.owned {
		if e.refed && !e.closed && (e.peer != nil || len(e.queue) != 0 || (e.peerClosed && !e.closeDelivered)) {
			return true
		}
	}
	return false
}

// Close closes every endpoint the Runtime owns.
func (pm *messagePortManager) Close() {
	h := pm.hub
	h.mu.Lock()
	for _, e := range pm.owned {
		h.closeLocked(e)
		h.setOwnerLocked(e, nil)
	}
	pm.ready = nil
	deliver := pm.deliver
	pm.deliver = nil
	h.mu.Unlock()
	if deliver != nil {
		_ = deliver.Close()
	}
}
