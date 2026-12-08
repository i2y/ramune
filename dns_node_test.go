package ramune

import (
	"fmt"
	"net"
	"testing"
	"time"
)

func TestDNSNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "dns", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "dns", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

// A query holds its Resolver's channel until it completes, as Node's
// QueryWrap holds its ChannelWrap: a Resolver that only its query references
// is not collected, so the query is not cancelled with ECANCELLED.
func TestDNSQueryKeepsItsResolver(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	release := make(chan struct{})
	go func() {
		buf := make([]byte, 512)
		n, addr, err := pc.ReadFrom(buf)
		if err != nil {
			return
		}
		<-release
		resp := append([]byte(nil), buf[:n]...)
		resp[2], resp[3] = 0x84, 3 // a response, authoritative; NXDOMAIN
		pc.WriteTo(resp, addr)
	}()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()

	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	if err := r.Exec(fmt.Sprintf(`
		globalThis.result = 'pending';
		(function () {
			const resolver = new (require('dns').promises.Resolver)({ timeout: 10000, tries: 1 });
			resolver.setServers(['127.0.0.1:%d']);
			resolver.resolve4('nx.example').then(() => { result = 'resolved'; }, (e) => { result = e.code; });
		})();
	`, pc.LocalAddr().(*net.UDPAddr).Port)); err != nil {
		t.Fatal(err)
	}
	// The Resolver is garbage unless its query holds it. The loop runs the
	// FinalizationRegistry callbacks of what the collection found while the
	// query waits for its answer.
	collectGarbageForTest(r)
	r.RunEventLoopFor(300 * time.Millisecond)
	close(release)
	if err := r.RunEventLoopFor(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	if got := evalString(t, r, "result"); got != "ENOTFOUND" {
		t.Fatalf("resolve4 of a collected Resolver: %s, want ENOTFOUND", got)
	}
}
