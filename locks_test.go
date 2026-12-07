package ramune

import "testing"

// TestWebLocksRuntimeScope checks the deliberate Ramune scope of a lock
// manager: one per Runtime made by New, shared only with its workers.
func TestWebLocksRuntimeScope(t *testing.T) {
	r1, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r1.Close()
	r2, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r2.Close()

	// r1 holds scope-name without settling its callback promise. If the two
	// Runtimes shared a manager, r2's ifAvailable request would receive null.
	if err := r1.Exec(`navigator.locks.request('scope-name', () => new Promise(() => {}))`); err != nil {
		t.Fatalf("hold lock in first runtime: %v", err)
	}
	if err := r2.Exec(`globalThis.scopeResult = undefined;
navigator.locks.request('scope-name', { ifAvailable: true }, (lock) => {
	globalThis.scopeResult = lock === null ? 'blocked' : 'granted';
})`); err != nil {
		t.Fatalf("request lock in second runtime: %v", err)
	}
	v, err := r2.Eval(`globalThis.scopeResult`)
	if err != nil {
		t.Fatalf("read result: %v", err)
	}
	defer v.Close()
	if got := v.String(); got != "granted" {
		t.Fatalf("independent runtime lock got %q, want granted", got)
	}
}

// TestWebLocksCloseReleasesHeld checks the environment cleanup of
// node_locks.cc directly: closing a Runtime drops the locks it holds.
func TestWebLocksCloseReleasesHeld(t *testing.T) {
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	if err := r.Exec(`navigator.locks.request('close-name', () => new Promise(() => {}))`); err != nil {
		_ = r.Close()
		t.Fatalf("hold lock: %v", err)
	}
	mgr := r.webLocks
	mgr.mu.Lock()
	heldBefore := len(mgr.held)
	mgr.mu.Unlock()
	if heldBefore != 1 {
		_ = r.Close()
		t.Fatalf("held locks before close = %d, want 1", heldBefore)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("close runtime: %v", err)
	}
	mgr.mu.Lock()
	heldAfter := len(mgr.held)
	pendingAfter := len(mgr.pending)
	mgr.mu.Unlock()
	if heldAfter != 0 || pendingAfter != 0 {
		t.Fatalf("after close held=%d pending=%d, want 0 and 0", heldAfter, pendingAfter)
	}
}
