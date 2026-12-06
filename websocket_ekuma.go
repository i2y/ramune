//go:build ekuma

package ramune

import (
	"context"

	"github.com/hajimehoshi/ekuma"
)

// processWSEvents processes pending WebSocket events by calling JS handlers.
// Must be called on the engine goroutine (inside event loop tick).
func (s *bunServerState) processWSEvents(r *Runtime) {
	if s == nil || s.wsMgr == nil {
		return
	}
	events := s.wsMgr.drain()
	if len(events) == 0 {
		return
	}
	handle, err := r.vm.Global().Get(context.Background(), "__wsHandleEvent")
	if err != nil || handle.Type() != ekuma.TypeFunction {
		return
	}
	for _, ev := range events {
		switch ev.Kind {
		case "open", "close":
			r.call(handle, ev.Kind, ev.ConnID, "", 0, false)
		case "message":
			r.call(handle, ev.Kind, ev.ConnID, "", ev.PayloadID, ev.Binary)
		case "error":
			r.call(handle, ev.Kind, ev.ConnID, ev.Data, 0, false)
		default:
			continue
		}
	}
}
