//go:build !darwin && !linux

package ramune

// nodeNetPorted is false where the libuv-style Unix stream translation is
// not built. require('net') keeps the runtime's earlier implementation
// there, as fs keeps its polyfill where internal/nodefs has no port.
const nodeNetPorted = false

func (r *Runtime) installNodeNetLocked() error { return nil }
