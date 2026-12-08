package ramune

import (
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestParseResolvConfText(t *testing.T) {
	c := parseResolvConfText("# c\nnameserver 192.0.2.1\nnameserver [2001:db8::1]:5353\nsearch example.com example.org\noptions ndots:2 timeout:3 attempts:5 rotate use-vc\n")
	if len(c.Servers) != 2 || c.Servers[0].IP.String() != "192.0.2.1" || c.Servers[1].Port != 5353 {
		t.Fatalf("servers: %#v", c.Servers)
	}
	if c.NDots != 2 || c.Timeout != 3000 || c.Tries != 5 || !c.Rotate || !c.UseTCP {
		t.Fatalf("options: %#v", c)
	}
	if len(c.Domains) != 2 || c.Domains[1] != "example.org" {
		t.Fatalf("domains: %#v", c.Domains)
	}
}

func TestParseDNSAnswerA(t *testing.T) {
	// Response to a.example A, one answer 192.0.2.1 with TTL 123. The answer
	// owner is a compression pointer to the question.
	wire := []byte{0, 1, 0x85, 0x80, 0, 1, 0, 1, 0, 0, 0, 0, 1, 'a', 7, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 0, 0, 1, 0, 1, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 123, 0, 4, 192, 0, 2, 1}
	st, records, ttls := parseAnswer(wire, 1)
	if st != aresOK || len(records) != 1 || records[0]["address"] != "192.0.2.1" || len(ttls) != 1 || ttls[0] != 123 {
		t.Fatalf("%d %#v %#v", st, records, ttls)
	}
}

func TestReverseName(t *testing.T) {
	n, st := reverseName("127.0.0.1")
	if st != aresOK || n != "1.0.0.127.in-addr.arpa" {
		t.Fatalf("%q %d", n, st)
	}
}

func dnsTestQuestionEnd(msg []byte) int {
	p := 12
	for p < len(msg) {
		l := int(msg[p])
		if l == 0 {
			return p + 5
		}
		p += 1 + l
	}
	return len(msg)
}

func dnsTestResponse(query []byte, rcode byte, answers ...[]byte) []byte {
	end := dnsTestQuestionEnd(query)
	out := append([]byte(nil), query[:end]...)
	out[2] = 0x84
	out[3] = rcode
	binary.BigEndian.PutUint16(out[6:8], uint16(len(answers)))
	for _, answer := range answers {
		out = append(out, answer...)
	}
	return out
}

func dnsTestAAnswer(ip netip.Addr, ttl uint32) []byte {
	out := []byte{0xc0, 0x0c, 0, 1, 0, 1, byte(ttl >> 24), byte(ttl >> 16), byte(ttl >> 8), byte(ttl), 0, 4}
	return append(out, ip.AsSlice()...)
}

func startTestQuery(c *dnsChannel, name string, typ uint16) <-chan int {
	q := &dnsQuery{cancel: make(chan struct{})}
	if !c.track(q) {
		panic("track failed")
	}
	ch := make(chan int, 1)
	go func() {
		st, _, _ := c.runResolverQuery(q, name, typ)
		ch <- st
	}()
	return ch
}

func TestDNSUDPConnectionReuseConcurrent(t *testing.T) {
	addr, err := net.ResolveUDPAddr("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	u, err := net.ListenUDP("udp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	port := u.LocalAddr().(*net.UDPAddr).Port
	type request struct {
		data []byte
		addr *net.UDPAddr
	}
	requests := make(chan request, 2)
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		var got []request
		_ = u.SetDeadline(time.Now().Add(2 * time.Second))
		for len(got) < 2 {
			buf := make([]byte, 2048)
			n, from, err := u.ReadFromUDP(buf)
			if err != nil {
				return
			}
			got = append(got, request{append([]byte(nil), buf[:n]...), from})
		}
		for _, req := range got {
			answer := dnsTestAAnswer(netip.MustParseAddr("192.0.2.1"), 60)
			_, _ = u.WriteToUDP(dnsTestResponse(req.data, 0, answer), req.addr)
		}
		for _, req := range got {
			requests <- req
		}
	}()
	c := &dnsChannel{servers: []dnsServer{{IP: netip.MustParseAddr("127.0.0.1"), Port: port}}, timeout: 1000, tries: 1,
		active: map[*dnsQuery]bool{}, queryIDs: map[uint16]bool{}}
	defer c.shutdown()
	first := startTestQuery(c, "a.x.test", 1)
	second := startTestQuery(c, "b.x.test", 1)
	for i, ch := range []<-chan int{first, second} {
		select {
		case st := <-ch:
			if st != aresOK {
				t.Fatalf("query %d status %d", i, st)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("query %d timed out", i)
		}
	}
	var ports []int
	for i := 0; i < 2; i++ {
		select {
		case req := <-requests:
			ports = append(ports, req.addr.Port)
		case <-time.After(time.Second):
			t.Fatal("server did not receive both queries")
		}
	}
	if len(ports) != 2 || ports[0] != ports[1] {
		t.Fatalf("concurrent queries did not share a UDP connection; source ports %v", ports)
	}
}

func dnsTestTruncatedResponse(query []byte) []byte {
	end := dnsTestQuestionEnd(query)
	out := append([]byte(nil), query[:end]...)
	out[2] = 0x83
	out[3] = 0
	out[6] = 0
	out[7] = 0
	return out
}

func TestDNSTCPFallbackAfterTruncatedUDP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	u, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	seen := make(chan string, 2)
	go func() {
		_ = u.SetDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 2048)
		n, from, err := u.ReadFromUDP(buf)
		if err != nil {
			return
		}
		seen <- "udp"
		_, _ = u.WriteToUDP(dnsTestTruncatedResponse(buf[:n]), from)
	}()
	go func() {
		_ = ln.(*net.TCPListener).SetDeadline(time.Now().Add(2 * time.Second))
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		var lb [2]byte
		if _, err := readFull(conn, lb[:]); err != nil {
			return
		}
		query := make([]byte, int(binary.BigEndian.Uint16(lb[:])))
		if _, err := readFull(conn, query); err != nil {
			return
		}
		seen <- "tcp"
		answer := dnsTestAAnswer(netip.MustParseAddr("192.0.2.1"), 123)
		out := dnsTestResponse(query, 0, answer)
		binary.BigEndian.PutUint16(lb[:], uint16(len(out)))
		_, _ = conn.Write(append(lb[:], out...))
	}()
	c := &dnsChannel{servers: []dnsServer{{IP: netip.MustParseAddr("127.0.0.1"), Port: port}}, timeout: 1000, tries: 1,
		active: map[*dnsQuery]bool{}, queryIDs: map[uint16]bool{}}
	defer c.shutdown()
	stch := startTestQuery(c, "a.x.test", 1)
	select {
	case st := <-stch:
		if st != aresOK {
			t.Fatalf("status %d", st)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("query timed out")
	}
	got := map[string]bool{}
	for i := 0; i < 2; i++ {
		select {
		case proto := <-seen:
			got[proto] = true
		case <-time.After(time.Second):
			t.Fatalf("missing protocol after %v", got)
		}
	}
	if !got["udp"] || !got["tcp"] {
		t.Fatalf(" UDP/TCP fallback did not use both protocols: %v", got)
	}
}

func TestParseResolvConfFixture(t *testing.T) {
	b, err := os.ReadFile("testdata/dns/resolvconf1.conf")
	if err != nil {
		t.Fatal(err)
	}
	c := parseResolvConfText(string(b))
	if len(c.Servers) != 4 {
		t.Fatalf("servers: %#v", c.Servers)
	}
	if c.Servers[1].Port != 5353 || c.Servers[3].Port != 5353 || c.Servers[2].IP.String() != "2001:db8::1" {
		t.Fatalf("server parsing: %#v", c.Servers)
	}
	if len(c.Domains) != 3 || c.Domains[0] != "example.com" || c.Domains[1] != "example.org" || c.Domains[2] != "example.net" {
		t.Fatalf("domains: %#v", c.Domains)
	}
	if c.NDots != 2 || c.Timeout != 3000 || c.Tries != 5 || !c.Rotate || !c.UseTCP {
		t.Fatalf("options: %#v", c)
	}
}

func TestParseDNSServerForms(t *testing.T) {
	for _, tc := range []struct {
		in   string
		ip   string
		port int
	}{
		{"192.0.2.1", "192.0.2.1", 53},
		{"192.0.2.1:5353", "192.0.2.1", 5353},
		{"[192.0.2.1]:5353", "192.0.2.1", 5353},
		{"2001:db8::1", "2001:db8::1", 53},
		{"[2001:db8::1]:5353", "2001:db8::1", 5353},
		{"[2001:db8::1]%notused", "2001:db8::1", 53},
	} {
		got, ok := parseDNSServer(tc.in)
		if !ok || got.IP.String() != tc.ip || got.Port != tc.port {
			t.Errorf("%s => %#v %v", tc.in, got, ok)
		}
	}
	for _, bad := range []string{"", "not-ip", "192.0.2.1:99999", "[2001:db8::1", "fec0::1", "[fe80::1]:53%ramune-no-such-interface"} {
		if got, ok := parseDNSServer(bad); ok {
			t.Errorf("%s unexpectedly parsed as %#v", bad, got)
		}
	}
	if interfaces, err := net.Interfaces(); err == nil {
		for _, iface := range interfaces {
			if iface.Flags&net.FlagUp == 0 {
				continue
			}
			zoned := "[fe80::1]:5353%" + iface.Name
			if got, ok := parseDNSServer(zoned); ok {
				if got.IP.Zone() != iface.Name || got.Port != 5353 {
					t.Errorf("%s => %#v", zoned, got)
				}
				return
			}
		}
		t.Log("no up interface accepted a link-local scope")
	}
}

func dnsTestNameBytes(name string) []byte {
	if name == "." {
		return []byte{0}
	}
	var out []byte
	for _, part := range strings.Split(name, ".") {
		out = append(out, byte(len(part)))
		out = append(out, part...)
	}
	return append(out, 0)
}

func catBytes(parts ...[]byte) []byte {
	var out []byte
	for _, part := range parts {
		out = append(out, part...)
	}
	return out
}

func dnsTestRR(typ uint16, rdata []byte, ttl uint32) []byte {
	out := []byte{0xc0, 0x0c, byte(typ >> 8), byte(typ), 0, 1, byte(ttl >> 24), byte(ttl >> 16), byte(ttl >> 8), byte(ttl), byte(len(rdata) >> 8), byte(len(rdata))}
	return append(out, rdata...)
}

func dnsTestWireAnswer(typ uint16, rdata []byte) []byte {
	query, st := packQuery("a.x.test", dnsmessageTypeAForTest(), 0x1234)
	if st != aresOK {
		panic("packQuery")
	}
	return dnsTestResponse(query, 0, dnsTestRR(typ, rdata, 123))
}

func dnsmessageTypeAForTest() dnsmessage.Type { return dnsmessage.TypeA }

func TestParseDNSAnswerRecordTypes(t *testing.T) {
	host := dnsTestNameBytes("host.x.test")
	tests := []struct {
		name string
		typ  uint16
		data []byte
		key  string
	}{
		{"A", 1, []byte{192, 0, 2, 1}, "address"},
		{"AAAA", 28, netip.MustParseAddr("2001:db8::1").AsSlice(), "address"},
		{"CNAME", 5, host, "value"},
		{"NS", 2, host, "value"},
		{"PTR", 12, host, "value"},
		{"MX", 15, append([]byte{0, 10}, host...), "exchange"},
		{"TXT", 16, []byte{5, 'h', 'e', 'l', 'l', 'o'}, "entries"},
		{"SRV", 33, append([]byte{0, 1, 0, 2, 1, 187}, host...), "name"},
		{"SOA", 6, catBytes(host, host, []byte{0, 0, 0, 7, 0, 0, 0, 8, 0, 0, 0, 9, 0, 0, 0, 10, 0, 0, 0, 11}), "nsname"},
		{"TLSA", 52, []byte{3, 1, 1, 1, 2, 3, 4}, "dataHex"},
		{"CAA", 257, catBytes([]byte{128, 5}, []byte("issue"), []byte("ca.test")), "property"},
		{"NAPTR", 35, catBytes([]byte{0, 100, 0, 50, 1, 'U', 3, 'E', '2', 'U', 0}, host), "replacement"},
	}
	for _, tc := range tests {
		wire := dnsTestWireAnswer(tc.typ, tc.data)
		st, records, _ := parseAnswer(wire, tc.typ)
		if st != aresOK || len(records) != 1 || records[0][tc.key] == nil {
			t.Errorf("%s: status %d records %#v", tc.name, st, records)
		}
	}
}

func TestParseDNSAnswerMalformed(t *testing.T) {
	for _, wire := range [][]byte{{}, {1, 2, 3}, append([]byte{0, 1, 0x84, 0, 0, 1, 0, 1, 0, 0, 0, 0}, 1, 'a', 0, 0, 1, 0, 1, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 1, 0, 4, 1)} {
		if st, _, _ := parseAnswer(wire, 1); st != aresBadResp {
			t.Errorf("malformed wire status %d", st)
		}
	}
}

func TestGetaddrinfoOrdering(t *testing.T) {
	status, verbatim := libcGetaddrinfo("localhost", 0, 0)
	if status != 0 || len(verbatim) == 0 {
		t.Skipf("localhost does not resolve here: status %d", status)
	}
	has4, has6 := false, false
	for _, ip := range verbatim {
		a, err := netip.ParseAddr(ip)
		if err == nil && a.Unmap().Is4() {
			has4 = true
		} else {
			has6 = true
		}
	}
	if !has4 || !has6 {
		t.Skipf("localhost has only one family here: %v", verbatim)
	}
	for _, tc := range []struct {
		order int
		want4 bool
	}{{1, true}, {2, false}} {
		got := systemGetaddrinfo("localhost", 0, 0, tc.order)
		if got.Status != 0 || len(got.Addresses) == 0 {
			t.Fatalf("order %d status %d", tc.order, got.Status)
		}
		a, err := netip.ParseAddr(got.Addresses[0])
		if err != nil || a.Unmap().Is4() != tc.want4 {
			t.Errorf("order %d first address %q", tc.order, got.Addresses[0])
		}
	}
}

func TestDNSChannelCancelReusable(t *testing.T) {
	u, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	port := u.LocalAddr().(*net.UDPAddr).Port
	firstSeen := make(chan struct{})
	var firstOnce sync.Once
	go func() {
		_ = u.SetDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 2048)
		count := 0
		for {
			n, from, err := u.ReadFromUDP(buf)
			if err != nil {
				return
			}
			count++
			firstOnce.Do(func() { close(firstSeen) })
			query := append([]byte(nil), buf[:n]...)
			if count == 2 {
				_, _ = u.WriteToUDP(dnsTestResponse(query, 0, dnsTestAAnswer(netip.MustParseAddr("192.0.2.1"), 1)), from)
			}
		}
	}()
	c := &dnsChannel{servers: []dnsServer{{IP: netip.MustParseAddr("127.0.0.1"), Port: port}}, timeout: 1000, tries: 1,
		active: map[*dnsQuery]bool{}, queryIDs: map[uint16]bool{}}
	defer c.shutdown()
	cancelled := startTestQuery(c, "a.x.test", 1)
	select {
	case <-firstSeen:
	case <-time.After(time.Second):
		t.Fatal("first query was not sent")
	}
	c.cancelAll()
	if st := <-cancelled; st != aresCancelled {
		t.Fatalf("cancelled status %d", st)
	}
	answered := startTestQuery(c, "b.x.test", 1)
	select {
	case st := <-answered:
		if st != aresOK {
			t.Fatalf("reused channel status %d", st)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("channel was not reusable after cancel")
	}
}

func TestRuntimeCloseWithDNSQueryInFlight(t *testing.T) {
	u, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	r, err := New(NodeCompat())
	if err != nil {
		t.Skip(err)
	}
	script := `
const dns = require('dns');
const resolver = new dns.promises.Resolver({ timeout: 5000, tries: 1 });
resolver.setServers(['127.0.0.1:` + strconv.Itoa(u.LocalAddr().(*net.UDPAddr).Port) + `']);
globalThis.__dnsCloseProbe = resolver.resolve4('silent.x.test').then(() => 'resolved', (e) => e.code);
`
	if err := r.Exec(script); err != nil {
		_ = r.Close()
		t.Fatal(err)
	}
	start := time.Now()
	if err := r.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("close took %v with a query in flight", elapsed)
	}
}
