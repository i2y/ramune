package ramune

import (
	"io"
	goruntime "runtime"
	"testing"
	"time"
)

func TestCryptoNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "crypto", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "crypto", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

func TestCryptoNodeCorpus2(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "crypto", "cases2.js", "node2.json", "pinned_ekuma2.json")
	} else {
		runNodeCorpus(t, "crypto", "cases2.js", "node2.json", "pinned_jsc2.json")
	}
}

func TestCryptoNodeCorpus3(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "crypto", "cases3.js", "node3.json", "pinned_ekuma3.json")
	} else {
		runNodeCorpus(t, "crypto", "cases3.js", "node3.json", "pinned_jsc3.json")
	}
}

func TestCryptoNodeCorpus4(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "crypto", "cases4.js", "node4.json", "pinned_ekuma4.json")
	} else {
		runNodeCorpus(t, "crypto", "cases4.js", "node4.json", "pinned_jsc4.json")
	}
}

// Streaming objects release their Go state when JavaScript collects them
// before digest() or final(). The callbacks themselves are the engines'
// FinalizationRegistry callbacks (runloop_test.go); this test checks that
// they reach the crypto table on the backend under test.
func TestCryptoNodeStreamingStateFinalized(t *testing.T) {
	r, err := New(NodeCompat(), WithStdout(io.Discard), WithStderr(io.Discard))
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	if err := r.Exec(`
		require('crypto');
		globalThis.__makeCryptoGarbage = () => {
			for (let i = 0; i < 100; i++) {
				require('crypto').createHash('sha256').update(Buffer.alloc(70000));
				require('crypto').createHmac('sha256', 'k').update(Buffer.alloc(70000));
				require('crypto').createCipheriv('aes-128-cbc', Buffer.alloc(16), Buffer.alloc(16)).update('x');
			}
		};
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Eval("__makeCryptoGarbage()"); err != nil {
		t.Fatal(err)
	}
	before := r.cryptoNodeMgr.stateCount()
	if before == 0 {
		t.Fatal("no streaming crypto state was registered")
	}
	if err := r.Exec(`
		globalThis.__churnCryptoGC = () => {
			let keep = [];
			for (let i = 0; i < 100000; i++) {
				keep.push({ i, pad: new Array(8) });
				if (keep.length === 1000) keep = [];
			}
		};
	`); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := r.Eval("__churnCryptoGC()"); err != nil {
			t.Fatal(err)
		}
		goruntime.GC()
		for i := 0; i < 10; i++ {
			if _, err := r.Tick(); err != nil {
				t.Fatal(err)
			}
		}
		if got := r.cryptoNodeMgr.stateCount(); got < before {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("crypto streaming state table did not shrink: before %d after %d", before, r.cryptoNodeMgr.stateCount())
}
