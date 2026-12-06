package ramune

import (
	"testing"
	"time"
)

func TestWorkerThreadsNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "worker_threads", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "worker_threads", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

func hubEndpointCount() int {
	processMessageHub.mu.Lock()
	defer processMessageHub.mu.Unlock()
	return len(processMessageHub.endpoints)
}

// TestWorkerHubEndpointsReleased checks that the message hub forgets the
// endpoints of a Runtime's workers and of the ports it sent them, whether a
// worker ends, is terminated with a port still queued for it, or is still
// running when the Runtime is closed.
func TestWorkerHubEndpointsReleased(t *testing.T) {
	before := hubEndpointCount()
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	err = r.Exec(`
		const { Worker, MessageChannel } = require('worker_threads');
		globalThis.log = [];
		const echo = new Worker('const { parentPort } = require("worker_threads"); parentPort.on("message", (m) => { m.port.postMessage("via port"); m.port.close(); });', { eval: true });
		const { port1, port2 } = new MessageChannel();
		port1.on('message', (m) => { log.push(m); port1.close(); echo.terminate(); });
		echo.on('exit', (code) => log.push('echo exit ' + code));
		echo.postMessage({ port: port2 }, [port2]);

		const doomed = new Worker('setInterval(() => {}, 1000)', { eval: true });
		const queued = new MessageChannel();
		doomed.postMessage(queued.port2, [queued.port2]);
		doomed.on('exit', () => { log.push('doomed exit'); queued.port1.close(); });
		doomed.terminate();

		const idle = new Worker('setInterval(() => {}, 1000)', { eval: true });
		idle.unref();
	`)
	if err != nil {
		r.Close()
		t.Fatalf("Exec: %v", err)
	}
	if err := r.RunEventLoop(); err != nil {
		r.Close()
		t.Fatalf("RunEventLoop: %v", err)
	}
	v, err := r.Eval(`JSON.stringify(log.slice().sort())`)
	if err != nil {
		r.Close()
		t.Fatalf("Eval: %v", err)
	}
	got, _ := v.GoString()
	v.Close()
	if want := `["doomed exit","echo exit 1","via port"]`; got != want {
		r.Close()
		t.Fatalf("log got %s, want %s", got, want)
	}
	r.Close()
	// Closing the Runtime stops the idle worker; its goroutine closes the
	// worker's endpoint as it ends.
	deadline := time.Now().Add(10 * time.Second)
	for hubEndpointCount() != before {
		if time.Now().After(deadline) {
			t.Fatalf("hub endpoints: %d after Close, %d before", hubEndpointCount(), before)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
