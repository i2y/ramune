package ramune

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/idna"
)

// c-ares 1.34's status codes (ares_status_t).
const (
	aresOK                   = 0
	aresNoData               = 1
	aresFormErr              = 2
	aresServFail             = 3
	aresNotFound             = 4
	aresNotImp               = 5
	aresRefused              = 6
	aresBadQuery             = 7
	aresBadName              = 8
	aresBadFamily            = 9
	aresBadResp              = 10
	aresConnRefused          = 11
	aresTimeout              = 12
	aresEOF                  = 13
	aresFile                 = 14
	aresNoMem                = 15
	aresDestruction          = 16
	aresBadStr               = 17
	aresBadFlags             = 18
	aresNoName               = 19
	aresBadHints             = 20
	aresNotInitialized       = 21
	aresLoadIPHLPAPI         = 22
	aresAddrGetNetworkParams = 23
	aresCancelled            = 24
	aresService              = 25
	aresNoServer             = 26
	dnsESetSrvPending        = -1000
)

var aresMessages = map[int]string{
	aresOK: "Successful completion", aresNoData: "DNS server returned answer with no data",
	aresFormErr: "DNS server claims query was misformatted", aresServFail: "DNS server returned general failure",
	aresNotFound: "Domain name not found", aresNotImp: "DNS server does not implement requested operation",
	aresRefused: "DNS server refused query", aresBadQuery: "Misformatted DNS query", aresBadName: "Misformatted domain name",
	aresBadFamily: "Unsupported address family", aresBadResp: "Misformatted DNS reply", aresConnRefused: "Could not contact DNS servers",
	aresTimeout: "Timeout while contacting DNS servers", aresEOF: "End of file", aresFile: "Error reading file",
	aresNoMem: "Out of memory", aresDestruction: "Channel is being destroyed", aresBadStr: "Misformatted string",
	aresBadFlags: "Illegal flags specified", aresNoName: "Given hostname is not numeric", aresBadHints: "Illegal hints flags specified",
	aresNotInitialized: "c-ares library initialization not yet performed", aresLoadIPHLPAPI: "Error loading iphlpapi.dll",
	aresAddrGetNetworkParams: "Could not find GetNetworkParams function", aresCancelled: "DNS query cancelled",
	aresService: "Text service name is not recognized", aresNoServer: "No DNS servers were configured",
	dnsESetSrvPending: "There are pending queries.",
}

var aresNames = map[int]string{
	aresNoData: "ENODATA", aresFormErr: "EFORMERR", aresServFail: "ESERVFAIL", aresNotFound: "ENOTFOUND",
	aresNotImp: "ENOTIMP", aresRefused: "EREFUSED", aresBadQuery: "EBADQUERY", aresBadName: "EBADNAME",
	aresBadFamily: "EBADFAMILY", aresBadResp: "EBADRESP", aresConnRefused: "ECONNREFUSED", aresTimeout: "ETIMEOUT",
	aresEOF: "EOF", aresFile: "EFILE", aresNoMem: "ENOMEM", aresDestruction: "EDESTRUCTION", aresBadStr: "EBADSTR",
	aresBadFlags: "EBADFLAGS", aresNoName: "ENONAME", aresBadHints: "EBADHINTS", aresNotInitialized: "ENOTINITIALIZED",
	aresLoadIPHLPAPI: "ELOADIPHLPAPI", aresAddrGetNetworkParams: "EADDRGETNETWORKPARAMS", aresCancelled: "ECANCELLED",
}

func aresName(code int) string {
	if s, ok := aresNames[code]; ok {
		return s
	}
	return "UNKNOWN_ARES_ERROR"
}

type dnsServer struct {
	IP   netip.Addr `json:"ip"`
	Port int        `json:"port"`

	// c-ares's per-server state. The sorted order is consecutive failures,
	// then the time of the oldest failure, then configuration order.
	idx            int
	consecFailures int
	nextRetry      time.Time
	metrics        [dnsMetricCount]dnsMetricBucket
	udpConns       []*dnsConn
	tcpConn        *dnsConn
}

func isBlacklistedDNSServer(ip netip.Addr) bool {
	// fec0::/10, the deprecated site-local range c-ares blacklists.
	if !ip.Is6() || ip.Is4In6() {
		return false
	}
	b := ip.As16()
	return b[0] == 0xfe && b[1]&0xc0 == 0xc0
}

const (
	dnsMetric1Minute = iota
	dnsMetric15Minutes
	dnsMetric1Hour
	dnsMetric1Day
	dnsMetricInception
	dnsMetricCount
)

// dnsMetricBucket is one of c-ares's latency buckets. The minimum and
// maximum are kept because ares_metrics.c does, although 1.34.9's timeout
// calculation uses only the mean.
type dnsMetricBucket struct {
	ts             int64
	prevTS         int64
	totalMS        uint64
	totalCount     uint64
	prevTotalMS    uint64
	prevTotalCount uint64
	latencyMinMS   uint64
	latencyMaxMS   uint64
}

type dnsResolverConfig struct {
	Servers []dnsServer
	Domains []string
	NDots   int
	Timeout int // milliseconds
	Tries   int
	Rotate  bool
	UseTCP  bool
}

func splitResolvList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
}

func parseResolvConfText(text string) dnsResolverConfig {
	cfg := dnsResolverConfig{NDots: 1, Timeout: 2000, Tries: 3}
	for _, line := range strings.Split(text, "\n") {
		if i := strings.IndexAny(line, "#;"); i >= 0 {
			line = line[:i]
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		value := strings.TrimSpace(strings.TrimPrefix(line, f[0]))
		switch f[0] {
		case "nameserver":
			for _, token := range splitResolvList(value) {
				if s, ok := parseDNSServer(token); ok {
					cfg.Servers = append(cfg.Servers, s)
				}
			}
		case "search":
			cfg.Domains = splitResolvList(value)
		case "domain":
			if len(cfg.Domains) == 0 {
				if domains := splitResolvList(value); len(domains) != 0 {
					cfg.Domains = domains[:1]
				}
			}
		case "options":
			for _, o := range f[1:] {
				parts := strings.SplitN(o, ":", 2)
				key := parts[0]
				n, valid := 0, false
				if len(parts) == 2 {
					if v, err := strconv.Atoi(parts[1]); err == nil && v >= 0 {
						n, valid = v, true
					}
				}
				switch key {
				case "rotate":
					cfg.Rotate = true
				case "use-vc", "usevc":
					cfg.UseTCP = true
				case "ndots":
					if valid {
						cfg.NDots = n
					}
				case "timeout", "retrans":
					if valid && n > 0 {
						cfg.Timeout = n * 1000
					}
				case "attempts", "retry":
					if valid && n > 0 && n <= 255 {
						cfg.Tries = n
					}
				}
			}
		}
	}
	return cfg
}

func systemResolverConfig() dnsResolverConfig {
	cfg := dnsResolverConfig{NDots: 1, Timeout: 2000, Tries: 3}
	if c, ok := darwinResolverConfig(); ok {
		cfg = c
	} else if b, err := os.ReadFile("/etc/resolv.conf"); err == nil {
		cfg = parseResolvConfText(string(b))
	}
	if len(cfg.Servers) == 0 {
		cfg.Servers = []dnsServer{{IP: netip.MustParseAddr("127.0.0.1"), Port: 53}}
	}
	for i := range cfg.Servers {
		if cfg.Servers[i].Port == 0 {
			cfg.Servers[i].Port = 53
		}
	}
	return cfg
}

func parseDNSServer(s string) (dnsServer, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return dnsServer{}, false
	}
	host, rest, port, zone := s, "", 53, ""
	if strings.HasPrefix(s, "[") {
		i := strings.IndexByte(s, ']')
		if i < 0 {
			return dnsServer{}, false
		}
		host, rest = s[1:i], s[i+1:]
	} else {
		rest = s
		if i := strings.IndexByte(rest, '%'); i >= 0 {
			host, zone = rest[:i], rest[i+1:]
		} else {
			host = rest
		}
		// A port is unbracketed only for IPv4. IPv6 colons are address syntax.
		if strings.Count(host, ":") == 1 && strings.Contains(host, ".") {
			j := strings.IndexByte(host, ':')
			rest, host = host[j:], host[:j]
		} else {
			rest = ""
		}
	}
	if strings.HasPrefix(s, "[") {
		if strings.HasPrefix(rest, "%") {
			zone, rest = rest[1:], ""
		}
		if strings.HasPrefix(rest, ":") {
			j := 1
			for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
				j++
			}
			if j == 1 || j-1 > 5 {
				return dnsServer{}, false
			}
			n, err := strconv.Atoi(rest[1:j])
			if err != nil || n > 65535 {
				return dnsServer{}, false
			}
			port, rest = n, rest[j:]
			if strings.HasPrefix(rest, "%") {
				zone, rest = rest[1:], ""
			}
		}
	} else if rest != "" {
		// rest is the colon and port split out of an IPv4 token above.
		if !strings.HasPrefix(rest, ":") {
			return dnsServer{}, false
		}
		pstr := rest[1:]
		if pstr == "" || len(pstr) > 5 {
			return dnsServer{}, false
		}
		n, err := strconv.Atoi(pstr)
		if err != nil || n > 65535 {
			return dnsServer{}, false
		}
		port = n
		rest = ""
	}
	if rest != "" {
		return dnsServer{}, false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return dnsServer{}, false
	}
	if ip.Is4In6() {
		ip = ip.Unmap()
	}
	if zone != "" {
		if !ip.Is6() {
			return dnsServer{}, false
		}
		// c-ares uses an interface only for a link-local server. On other
		// addresses the modifier is ignored.
		if isLinkLocalIPv6(ip) {
			if !validDNSInterface(zone) {
				return dnsServer{}, false
			}
			ip = ip.WithZone(zone)
		}
	}
	if isBlacklistedDNSServer(ip) {
		return dnsServer{}, false
	}
	return dnsServer{IP: ip, Port: port}, true
}

func isLinkLocalIPv6(ip netip.Addr) bool {
	if !ip.Is6() || ip.Is4In6() {
		return false
	}
	b := ip.As16()
	return b[0] == 0xfe && b[1]&0xc0 == 0x80
}

func validDNSInterface(zone string) bool {
	if zone == "" {
		return false
	}
	if n, err := strconv.Atoi(zone); err == nil {
		if n <= 0 {
			return false
		}
		_, err = net.InterfaceByIndex(n)
		return err == nil
	}
	_, err := net.InterfaceByName(zone)
	return err == nil
}

func sameDNSServerAddress(a, b dnsServer) bool {
	// c-ares's ares_addr_match compares the address bytes, not a link-local
	// interface. The interface is ancillary configuration of the same server.
	return a.IP.WithZone("") == b.IP.WithZone("") && a.Port == b.Port
}

// reconcileServers is ares_servers_update. Servers present in the new list
// keep their failure and latency state; additions and removals are the only
// entries whose state is new or discarded. Duplicates in the input are
// skipped, as ares_server_isdup does.
func reconcileServers(c *dnsChannel, input []dnsServer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]dnsServer, 0, len(input))
	for _, candidate := range input {
		duplicate := false
		for _, existing := range out {
			if sameDNSServerAddress(existing, candidate) {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		idx := len(out)
		kept := false
		for _, old := range c.servers {
			if sameDNSServerAddress(old, candidate) {
				old.IP = candidate.IP
				old.idx = idx
				out = append(out, old)
				kept = true
				break
			}
		}
		if !kept {
			candidate.idx = idx
			out = append(out, candidate)
		}
	}
	c.servers = out
}

type dnsChannel struct {
	mu             sync.Mutex
	servers        []dnsServer
	domains        []string
	ndots          int
	timeout        int
	tries          int
	maxTimeout     int
	rotate         bool
	useTCP         bool
	local4, local6 netip.Addr
	active         map[*dnsQuery]bool
	queryIDs       map[uint16]bool
	connMu         sync.Mutex
	next           int
	closed         bool
}

type dnsQuery struct {
	cancel chan struct{}
	once   sync.Once
}

func newDNSChannel(timeout, tries, maxTimeout int) *dnsChannel {
	cfg := systemResolverConfig()
	if timeout > 0 {
		cfg.Timeout = timeout
	}
	if tries > 0 {
		cfg.Tries = tries
	}
	for i := range cfg.Servers {
		cfg.Servers[i].idx = i
	}
	return &dnsChannel{servers: cfg.Servers, domains: cfg.Domains, ndots: cfg.NDots,
		timeout: cfg.Timeout, tries: cfg.Tries, maxTimeout: maxTimeout, rotate: cfg.Rotate,
		useTCP: cfg.UseTCP, active: map[*dnsQuery]bool{}, queryIDs: map[uint16]bool{}}
}

func (c *dnsChannel) cancelAll() {
	c.mu.Lock()
	queries := make([]*dnsQuery, 0, len(c.active))
	for q := range c.active {
		queries = append(queries, q)
	}
	c.mu.Unlock()
	for _, q := range queries {
		q.stop()
	}
}

func (c *dnsChannel) serverConnectionsLocked() []*dnsConn {
	seen := map[*dnsConn]bool{}
	var out []*dnsConn
	for i := range c.servers {
		for _, conn := range c.servers[i].udpConns {
			if conn != nil && !seen[conn] {
				seen[conn] = true
				out = append(out, conn)
			}
		}
		if conn := c.servers[i].tcpConn; conn != nil && !seen[conn] {
			seen[conn] = true
			out = append(out, conn)
		}
	}
	return out
}

// shutdown is ares_destroy: no new queries, all current queries cancelled,
// and the server's sockets closed. cancelAll alone is Resolver.cancel, which
// leaves the channel usable for later queries.
func (c *dnsChannel) shutdown() {
	c.mu.Lock()
	c.closed = true
	queries := make([]*dnsQuery, 0, len(c.active))
	for q := range c.active {
		queries = append(queries, q)
	}
	conns := c.serverConnectionsLocked()
	for i := range c.servers {
		c.servers[i].udpConns = nil
		c.servers[i].tcpConn = nil
	}
	c.mu.Unlock()
	for _, q := range queries {
		q.stop()
	}
	for _, conn := range conns {
		conn.close()
	}
}

func (q *dnsQuery) stop() { q.once.Do(func() { close(q.cancel) }) }

func (c *dnsChannel) track(q *dnsQuery) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return false
	}
	c.active[q] = true
	return true
}
func (c *dnsChannel) untrack(q *dnsQuery) { c.mu.Lock(); delete(c.active, q); c.mu.Unlock() }
func (c *dnsChannel) activeCount() int    { c.mu.Lock(); defer c.mu.Unlock(); return len(c.active) }

func packQuery(name string, typ dnsmessage.Type, id uint16) ([]byte, int) {
	if strings.IndexByte(name, 0) >= 0 {
		return nil, aresBadName
	}
	ascii, err := idna.Lookup.ToASCII(name)
	if err != nil || len(ascii) == 0 || len(ascii) > 255 {
		return nil, aresBadName
	}
	if !strings.HasSuffix(ascii, ".") {
		ascii += "."
	}
	n, err := dnsmessage.NewName(ascii)
	if err != nil {
		return nil, aresBadName
	}
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: id, RecursionDesired: true})
	if err := b.StartQuestions(); err != nil {
		return nil, aresBadQuery
	}
	if err := b.Question(dnsmessage.Question{Name: n, Type: typ, Class: dnsmessage.ClassINET}); err != nil {
		return nil, aresBadQuery
	}
	out, err := b.Finish()
	if err != nil {
		return nil, aresBadQuery
	}
	return out, aresOK
}

func serverAddress(s dnsServer) string {
	host := s.IP.String()
	return net.JoinHostPort(host, strconv.Itoa(s.Port))
}

func localUDPAddr(c *dnsChannel, ip netip.Addr) *net.UDPAddr {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ip.Is4() && c.local4.IsValid() && !c.local4.IsUnspecified() {
		return &net.UDPAddr{IP: net.IP(c.local4.AsSlice())}
	}
	if ip.Is6() && c.local6.IsValid() && !c.local6.IsUnspecified() {
		return &net.UDPAddr{IP: net.IP(c.local6.AsSlice())}
	}
	return nil
}

type dnsTimeoutError struct{}

func (dnsTimeoutError) Error() string   { return "i/o timeout" }
func (dnsTimeoutError) Timeout() bool   { return true }
func (dnsTimeoutError) Temporary() bool { return true }

var errDNSQueryCanceled = errors.New("dns query canceled")

type dnsConnResponse struct {
	data []byte
	err  error
}

// dnsConn is one shared UDP or TCP connection to a resolver. c-ares
// multiplexes concurrent queries on it by query id. Node does not set
// ARES_FLAG_STAYOPEN, so it closes as soon as it has no pending query.
type dnsConn struct {
	conn         net.Conn
	tcp          bool
	writeMu      sync.Mutex
	pendingMu    sync.Mutex
	pending      map[uint16]chan dnsConnResponse
	closed       atomic.Bool
	noNew        atomic.Bool
	totalQueries atomic.Int64
	closeOnce    sync.Once
}

func newDNSConn(conn net.Conn, tcp bool) *dnsConn {
	return &dnsConn{conn: conn, tcp: tcp, pending: map[uint16]chan dnsConnResponse{}}
}

func (cn *dnsConn) close() {
	cn.closeOnce.Do(func() {
		cn.closed.Store(true)
		_ = cn.conn.Close()
	})
}

func (cn *dnsConn) dispatch(buf []byte) {
	if len(buf) < 2 {
		return
	}
	id := binary.BigEndian.Uint16(buf[:2])
	cn.pendingMu.Lock()
	ch := cn.pending[id]
	cn.pendingMu.Unlock()
	if ch == nil {
		return
	}
	resp := dnsConnResponse{data: append([]byte(nil), buf...)}
	select {
	case ch <- resp:
	default:
	}
}

func (cn *dnsConn) failAll(err error) {
	cn.close()
	cn.pendingMu.Lock()
	pending := cn.pending
	cn.pending = map[uint16]chan dnsConnResponse{}
	cn.pendingMu.Unlock()
	for _, ch := range pending {
		select {
		case ch <- dnsConnResponse{err: err}:
		default:
		}
	}
}

func (cn *dnsConn) readUDP() {
	buf := make([]byte, 65535)
	for {
		n, err := cn.conn.Read(buf)
		if err != nil {
			cn.failAll(err)
			return
		}
		cn.dispatch(buf[:n])
	}
}

func (cn *dnsConn) readTCP() {
	for {
		var lb [2]byte
		if _, err := readFull(cn.conn, lb[:]); err != nil {
			cn.failAll(err)
			return
		}
		n := int(binary.BigEndian.Uint16(lb[:]))
		if n == 0 {
			cn.failAll(errors.New("bad tcp dns length"))
			return
		}
		buf := make([]byte, n)
		if _, err := readFull(cn.conn, buf); err != nil {
			cn.failAll(err)
			return
		}
		cn.dispatch(buf)
	}
}

func (cn *dnsConn) readLoop() {
	if cn.tcp {
		cn.readTCP()
	} else {
		cn.readUDP()
	}
}

func (cn *dnsConn) register(id uint16) (chan dnsConnResponse, bool) {
	cn.pendingMu.Lock()
	defer cn.pendingMu.Unlock()
	if cn.closed.Load() || cn.pending[id] != nil {
		return nil, false
	}
	ch := make(chan dnsConnResponse, 8)
	cn.pending[id] = ch
	return ch, true
}

func (cn *dnsConn) unregister(id uint16) {
	cn.pendingMu.Lock()
	delete(cn.pending, id)
	idle := len(cn.pending) == 0
	cn.pendingMu.Unlock()
	if idle {
		// Node does not set ARES_FLAG_STAYOPEN. c-ares therefore closes a
		// connection once its last query leaves it; reuse is for overlap, not
		// for sequential queries.
		cn.close()
	}
}

func (cn *dnsConn) write(packet []byte) error {
	cn.writeMu.Lock()
	defer cn.writeMu.Unlock()
	if cn.closed.Load() {
		return net.ErrClosed
	}
	var err error
	if cn.tcp {
		out := make([]byte, len(packet)+2)
		binary.BigEndian.PutUint16(out[:2], uint16(len(packet)))
		copy(out[2:], packet)
		_, err = cn.conn.Write(out)
	} else {
		_, err = cn.conn.Write(packet)
	}
	return err
}

func (cn *dnsConn) roundTrip(packet []byte, timeout time.Duration, q *dnsQuery) ([]byte, error) {
	id := binary.BigEndian.Uint16(packet[:2])
	ch, ok := cn.register(id)
	if !ok {
		return nil, net.ErrClosed
	}
	cn.totalQueries.Add(1)
	if err := cn.write(packet); err != nil {
		cn.unregister(id)
		return nil, err
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case resp := <-ch:
			if resp.err != nil {
				cn.unregister(id)
				return nil, resp.err
			}
			// c-ares drops an answer with the wrong question and keeps waiting
			// for the real answer on the same connection.
			if !responseMatches(resp.data, packet) {
				continue
			}
			cn.unregister(id)
			return resp.data, nil
		case <-timer.C:
			// A timeout retires a UDP connection for new queries while its other
			// in-flight queries drain (ARES_CONN_FLAG_NONEW).
			cn.noNew.Store(true)
			cn.unregister(id)
			return nil, dnsTimeoutError{}
		case <-q.cancel:
			cn.unregister(id)
			return nil, errDNSQueryCanceled
		}
	}
}

func localTCPAddr(c *dnsChannel, ip netip.Addr) *net.TCPAddr {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ip.Is4() && c.local4.IsValid() && !c.local4.IsUnspecified() {
		return &net.TCPAddr{IP: net.IP(c.local4.AsSlice())}
	}
	if ip.Is6() && c.local6.IsValid() && !c.local6.IsUnspecified() {
		return &net.TCPAddr{IP: net.IP(c.local6.AsSlice())}
	}
	return nil
}

func openDNSConn(c *dnsChannel, s *dnsServer, tcp bool, timeout time.Duration) (*dnsConn, error) {
	if tcp {
		d := net.Dialer{Timeout: timeout}
		if local := localTCPAddr(c, s.IP); local != nil {
			d.LocalAddr = local
		}
		conn, err := d.Dial("tcp", serverAddress(*s))
		if err != nil {
			return nil, err
		}
		return newDNSConn(conn, true), nil
	}
	raddr, err := net.ResolveUDPAddr("udp", serverAddress(*s))
	if err != nil {
		return nil, err
	}
	local := localUDPAddr(c, s.IP)
	conn, err := net.DialUDP("udp", local, raddr)
	if err != nil {
		return nil, err
	}
	return newDNSConn(conn, false), nil
}

func usableDNSConn(conn *dnsConn) bool {
	return conn != nil && !conn.closed.Load()
}

// acquireConn is ares_fetch_connection plus ares_open_connection. connMu
// serializes creation so concurrent queries do not open duplicate sockets.
func (c *dnsChannel) acquireConn(s *dnsServer, tcp bool, timeout time.Duration) (*dnsConn, error) {
	c.connMu.Lock()
	defer c.connMu.Unlock()
	c.mu.Lock()
	if tcp {
		if usableDNSConn(s.tcpConn) {
			conn := s.tcpConn
			c.mu.Unlock()
			return conn, nil
		}
	} else {
		kept := s.udpConns[:0]
		for _, conn := range s.udpConns {
			if usableDNSConn(conn) {
				kept = append(kept, conn)
			}
		}
		s.udpConns = kept
		for _, conn := range kept {
			if !conn.noNew.Load() {
				c.mu.Unlock()
				return conn, nil
			}
		}
	}
	c.mu.Unlock()
	conn, err := openDNSConn(c, s, tcp, timeout)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if tcp {
		if usableDNSConn(s.tcpConn) {
			other := s.tcpConn
			c.mu.Unlock()
			conn.close()
			return other, nil
		}
		s.tcpConn = conn
	} else {
		kept := s.udpConns[:0]
		var other *dnsConn
		for _, old := range s.udpConns {
			if usableDNSConn(old) {
				kept = append(kept, old)
				if other == nil && !old.noNew.Load() {
					other = old
				}
			}
		}
		if other != nil {
			s.udpConns = kept
			c.mu.Unlock()
			conn.close()
			return other, nil
		}
		s.udpConns = append([]*dnsConn{conn}, kept...)
	}
	c.mu.Unlock()
	go conn.readLoop()
	return conn, nil
}

func exchangeUDP(c *dnsChannel, s *dnsServer, packet []byte, timeout time.Duration, q *dnsQuery) ([]byte, error) {
	conn, err := c.acquireConn(s, false, timeout)
	if err != nil {
		return nil, err
	}
	return conn.roundTrip(packet, timeout, q)
}

func exchangeTCP(c *dnsChannel, s *dnsServer, packet []byte, timeout time.Duration, q *dnsQuery) ([]byte, error) {
	conn, err := c.acquireConn(s, true, timeout)
	if err != nil {
		return nil, err
	}
	return conn.roundTrip(packet, timeout, q)
}

func readFull(conn net.Conn, b []byte) (int, error) {
	n := 0
	for n < len(b) {
		m, err := conn.Read(b[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

func rcodeStatus(rc dnsmessage.RCode, answers int) int {
	switch rc {
	case dnsmessage.RCodeSuccess:
		if answers == 0 {
			return aresNoData
		}
		return aresOK
	case dnsmessage.RCodeFormatError:
		return aresFormErr
	case dnsmessage.RCodeServerFailure:
		return aresServFail
	case dnsmessage.RCodeNameError:
		return aresNotFound
	case dnsmessage.RCodeNotImplemented:
		return aresNotImp
	case dnsmessage.RCodeRefused:
		return aresRefused
	}
	return aresBadResp
}

func trimDNSName(n dnsmessage.Name) string { return strings.TrimSuffix(n.String(), ".") }
func dnsTypeOf(t uint16) dnsmessage.Type {
	if t == 255 {
		return dnsmessage.TypeALL
	}
	return dnsmessage.Type(t)
}

func parseAnswer(buf []byte, typ uint16) (int, []map[string]any, []uint32) {
	var p dnsmessage.Parser
	h, err := p.Start(buf)
	if err != nil {
		return aresBadResp, nil, nil
	}
	if err := p.SkipAllQuestions(); err != nil {
		return aresBadResp, nil, nil
	}
	type rr struct {
		h    dnsmessage.ResourceHeader
		body any
		raw  []byte
	}
	var list []rr
	count := 0
	for {
		ah, err := p.AnswerHeader()
		if err == dnsmessage.ErrSectionDone {
			break
		}
		if err != nil {
			return aresBadResp, nil, nil
		}
		count++
		var body any
		var raw []byte
		switch ah.Type {
		case dnsmessage.TypeA:
			x, e := p.AResource()
			err = e
			body = x
		case dnsmessage.TypeAAAA:
			x, e := p.AAAAResource()
			err = e
			body = x
		case dnsmessage.TypeCNAME:
			x, e := p.CNAMEResource()
			err = e
			body = x
		case dnsmessage.TypeNS:
			x, e := p.NSResource()
			err = e
			body = x
		case dnsmessage.TypePTR:
			x, e := p.PTRResource()
			err = e
			body = x
		case dnsmessage.TypeMX:
			x, e := p.MXResource()
			err = e
			body = x
		case dnsmessage.TypeTXT:
			x, e := p.TXTResource()
			err = e
			body = x
		case dnsmessage.TypeSRV:
			x, e := p.SRVResource()
			err = e
			body = x
		case dnsmessage.TypeSOA:
			x, e := p.SOAResource()
			err = e
			body = x
		default:
			x, e := p.UnknownResource()
			err = e
			raw = x.Data
			body = x
		}
		if err != nil {
			return aresBadResp, nil, nil
		}
		list = append(list, rr{ah, body, raw})
	}
	if st := rcodeStatus(h.RCode, count); st != aresOK {
		return st, nil, nil
	}
	var records []map[string]any
	var ttls []uint32
	put := func(m map[string]any) { records = append(records, m) }
	anyMode := typ == 255
	want := dnsTypeOf(typ)
	matched := 0
	for _, it := range list {
		if !anyMode && it.h.Type != want {
			continue
		}
		matched++
		switch b := it.body.(type) {
		case dnsmessage.AResource:
			ip := netip.AddrFrom4(b.A).String()
			if anyMode {
				put(map[string]any{"address": ip, "ttl": it.h.TTL, "type": "A"})
			} else {
				put(map[string]any{"address": ip})
				ttls = append(ttls, it.h.TTL)
			}
		case dnsmessage.AAAAResource:
			ip := netip.AddrFrom16(b.AAAA).String()
			if anyMode {
				put(map[string]any{"address": ip, "ttl": it.h.TTL, "type": "AAAA"})
			} else {
				put(map[string]any{"address": ip})
				ttls = append(ttls, it.h.TTL)
			}
		case dnsmessage.CNAMEResource:
			if anyMode {
				put(map[string]any{"value": trimDNSName(b.CNAME), "type": "CNAME"})
			} else {
				put(map[string]any{"value": trimDNSName(b.CNAME)})
			}
		case dnsmessage.NSResource:
			if anyMode {
				put(map[string]any{"value": trimDNSName(b.NS), "type": "NS"})
			} else {
				put(map[string]any{"value": trimDNSName(b.NS)})
			}
		case dnsmessage.PTRResource:
			if anyMode {
				put(map[string]any{"value": trimDNSName(b.PTR), "type": "PTR"})
			} else {
				put(map[string]any{"value": trimDNSName(b.PTR)})
			}
		case dnsmessage.MXResource:
			m := map[string]any{"exchange": trimDNSName(b.MX), "priority": int(b.Pref), "type": "MX"}
			put(m)
		case dnsmessage.TXTResource:
			m := map[string]any{"entries": append([]string(nil), b.TXT...)}
			if anyMode {
				m["type"] = "TXT"
			}
			put(m)
		case dnsmessage.SRVResource:
			m := map[string]any{"name": trimDNSName(b.Target), "port": int(b.Port), "priority": int(b.Priority), "weight": int(b.Weight), "type": "SRV"}
			put(m)
		case dnsmessage.SOAResource:
			m := map[string]any{"nsname": trimDNSName(b.NS), "hostmaster": trimDNSName(b.MBox), "serial": b.Serial, "refresh": int32(b.Refresh), "retry": int32(b.Retry), "expire": int32(b.Expire), "minttl": b.MinTTL}
			if anyMode {
				m["type"] = "SOA"
			}
			put(m)
		case dnsmessage.UnknownResource:
			if m, ok := parseUnknownRR(it.raw, uint16(it.h.Type), anyMode); ok {
				put(m)
			} else {
				matched--
			}
		}
	}
	if len(records) == 0 {
		if typ == 255 {
			return aresNoData, nil, nil
		}
		return aresNoData, nil, nil
	}
	return aresOK, records, ttls
}

func parseUnknownRR(b []byte, typ uint16, anyMode bool) (map[string]any, bool) {
	switch typ {
	case 52: // TLSA
		if len(b) < 3 {
			return nil, false
		}
		m := map[string]any{"certUsage": int(b[0]), "selector": int(b[1]), "match": int(b[2]), "dataHex": fmt.Sprintf("%x", b[3:])}
		if anyMode {
			m["type"] = "TLSA"
		}
		return m, true
	case 257: // CAA
		if len(b) < 2 || int(b[1])+2 > len(b) {
			return nil, false
		}
		pl := int(b[1])
		m := map[string]any{"critical": int(b[0]), "property": string(b[2 : 2+pl]), "value": string(b[2+pl:]), "type": "CAA"}
		if anyMode {
			m["type"] = "CAA"
		}
		return m, true
	case 35: // NAPTR; the test servers write the replacement uncompressed.
		if len(b) < 5 {
			return nil, false
		}
		order, pref := int(binary.BigEndian.Uint16(b[:2])), int(binary.BigEndian.Uint16(b[2:4]))
		pos := 4
		parts := make([]string, 3)
		for i := 0; i < 3; i++ {
			if pos >= len(b) {
				return nil, false
			}
			l := int(b[pos])
			pos++
			if pos+l > len(b) {
				return nil, false
			}
			parts[i] = string(b[pos : pos+l])
			pos += l
		}
		var repl []string
		for pos < len(b) {
			l := int(b[pos])
			pos++
			if l == 0 {
				break
			}
			if l&0xc0 != 0 || pos+l > len(b) {
				return nil, false
			}
			repl = append(repl, string(b[pos:pos+l]))
			pos += l
		}
		m := map[string]any{"flags": parts[0], "service": parts[1], "regexp": parts[2], "replacement": strings.Join(repl, "."), "order": order, "preference": pref}
		if anyMode {
			m["type"] = "NAPTR"
		}
		return m, true
	}
	return nil, false
}

func (c *dnsChannel) reserveQueryID() uint16 {
	for {
		var idb [2]byte
		_, _ = rand.Read(idb[:])
		id := binary.BigEndian.Uint16(idb[:])
		c.mu.Lock()
		used := c.queryIDs[id]
		if !used {
			c.queryIDs[id] = true
		}
		c.mu.Unlock()
		if !used {
			return id
		}
	}
}

func (c *dnsChannel) releaseQueryID(id uint16) {
	c.mu.Lock()
	delete(c.queryIDs, id)
	c.mu.Unlock()
}

func reverseName(ip string) (string, int) {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return "", aresBadName
	}
	if a = a.Unmap(); a.Is4() {
		b := a.As4()
		return fmt.Sprintf("%d.%d.%d.%d.in-addr.arpa", b[3], b[2], b[1], b[0]), aresOK
	}
	if a.Is6() {
		b := a.As16()
		var s strings.Builder
		for i := 15; i >= 0; i-- {
			fmt.Fprintf(&s, "%x.%x.", b[i]&15, b[i]>>4)
		}
		return s.String() + "ip6.arpa", aresOK
	}
	return "", aresBadFamily
}

// serverLessFailed orders servers as ares_init.c's server_sort_cb does:
// consecutive failures, then the time at which the next probe is allowed,
// then configuration order.
func serverLessFailed(a, b *dnsServer) bool {
	if a.consecFailures != b.consecFailures {
		return a.consecFailures < b.consecFailures
	}
	if !a.nextRetry.Equal(b.nextRetry) {
		return a.nextRetry.Before(b.nextRetry)
	}
	return a.idx < b.idx
}

func (c *dnsChannel) selectServer(requested *dnsServer) *dnsServer {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.servers) == 0 {
		return nil
	}
	if requested != nil {
		return requested
	}
	ordered := make([]*dnsServer, 0, len(c.servers))
	for i := range c.servers {
		ordered = append(ordered, &c.servers[i])
	}
	sort.SliceStable(ordered, func(i, j int) bool { return serverLessFailed(ordered[i], ordered[j]) })
	if c.rotate {
		best := 0
		for best < len(ordered) && ordered[best].consecFailures == ordered[0].consecFailures {
			best++
		}
		var rb [1]byte
		_, _ = rand.Read(rb[:])
		return ordered[int(rb[0])%best]
	}
	return ordered[0]
}

func (c *dnsChannel) markServerFailure(s *dnsServer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s.consecFailures < 16 {
		s.consecFailures++
	}
	s.nextRetry = time.Now().Add(5 * time.Second)
}

func dnsMetricTimestamp(bucket int, now time.Time, previous bool) int64 {
	if bucket == dnsMetricInception {
		if previous {
			return 0
		}
		return 1
	}
	divisors := [...]int64{60, 15 * 60, 60 * 60, 24 * 60 * 60}
	divisor := divisors[bucket]
	sec := now.Unix()
	if previous {
		if divisor >= sec {
			return 0
		}
		return (sec - divisor) / divisor
	}
	return sec / divisor
}

func dnsMetricsRecord(s *dnsServer, latency time.Duration) {
	ms := uint64(latency.Milliseconds())
	if ms == 0 {
		ms = 1
	}
	now := time.Now()
	for i := 0; i < dnsMetricCount; i++ {
		m := &s.metrics[i]
		ts := dnsMetricTimestamp(i, now, false)
		if ts != m.ts {
			m.prevTS = m.ts
			m.prevTotalMS = m.totalMS
			m.prevTotalCount = m.totalCount
			m.ts = ts
			m.latencyMinMS = 0
			m.latencyMaxMS = 0
			m.totalMS = 0
			m.totalCount = 0
		}
		if m.latencyMinMS == 0 || m.latencyMinMS > ms {
			m.latencyMinMS = ms
		}
		if ms > m.latencyMaxMS {
			m.latencyMaxMS = ms
		}
		m.totalCount++
		m.totalMS += ms
	}
}

func (c *dnsChannel) markServerGood(s *dnsServer, latency time.Duration, countable bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s.consecFailures = 0
	s.nextRetry = time.Time{}
	if countable {
		dnsMetricsRecord(s, latency)
	}
}

// metricsServerTimeout is ares_metrics_server_timeout: scan the one-minute,
// fifteen-minute, one-hour, one-day and inception buckets, using the previous
// period when the current one has rolled over or has fewer than three
// measurements. The mean latency is multiplied by five and clamped to
// [250ms, maxtimeout or 5000ms]. The caller must hold c.mu.
func (c *dnsChannel) metricsServerTimeout(s *dnsServer, now time.Time) uint64 {
	var timeout uint64
	for i := 0; i < dnsMetricCount; i++ {
		m := &s.metrics[i]
		ts := dnsMetricTimestamp(i, now, false)
		if ts != m.ts || m.totalCount < 3 {
			prevTS := dnsMetricTimestamp(i, now, true)
			if prevTS != m.prevTS || m.prevTotalCount < 3 {
				continue
			}
			timeout = m.prevTotalMS / m.prevTotalCount
		} else {
			timeout = m.totalMS / m.totalCount
		}
		timeout *= 5
		break
	}
	if timeout == 0 {
		timeout = uint64(c.timeout)
	}
	if timeout < 250 {
		timeout = 250
	}
	maxTimeout := uint64(5000)
	if c.maxTimeout > 0 {
		maxTimeout = uint64(c.maxTimeout)
	}
	if timeout > maxTimeout {
		timeout = maxTimeout
	}
	return timeout
}

// queryTimeout is ares_calc_query_timeout. Each trip through the whole
// server list doubles the metric-derived timeout. Rounds after the first get
// downward jitter in [0.5, 1] of the doubled value, but never below the
// original metric-derived timeout. Without an explicit maxtimeout c-ares
// caps only the metric-derived timeout, not the doubled retry timeout.
func (c *dnsChannel) queryTimeout(s *dnsServer, tryCount, serverCount int) time.Duration {
	now := time.Now()
	c.mu.Lock()
	timeout := c.metricsServerTimeout(s, now)
	maxTimeout := uint64(c.maxTimeout)
	c.mu.Unlock()
	if serverCount <= 0 {
		return 0
	}
	timeplus := timeout
	rounds := uint64(uint64(tryCount) / uint64(serverCount))
	if rounds > 0 {
		if rounds >= 64 || timeplus > (^uint64(0))>>rounds {
			timeplus = ^uint64(0)
		} else {
			timeplus <<= rounds
		}
	}
	if maxTimeout != 0 && timeplus > maxTimeout {
		timeplus = maxTimeout
	}
	if rounds > 0 {
		var rb [2]byte
		_, _ = rand.Read(rb[:])
		delta := float64(binary.BigEndian.Uint16(rb[:])) / float64(0xffff) * 0.5
		timeplus -= uint64(float64(timeplus) * delta)
	}
	if timeplus < timeout {
		timeplus = timeout
	}
	const maxDurationMS = uint64(1<<63-1) / uint64(time.Millisecond)
	if timeplus > maxDurationMS {
		return time.Duration(1<<63 - 1)
	}
	return time.Duration(timeplus) * time.Millisecond
}

func responseMatches(resp, packet []byte) bool {
	if len(resp) < 12 || len(packet) < 12 || resp[0] != packet[0] || resp[1] != packet[1] {
		return false
	}
	var qp, rp dnsmessage.Parser
	qh, err := qp.Start(packet)
	if err != nil || qh.Response {
		return false
	}
	rh, err := rp.Start(resp)
	if err != nil || !rh.Response {
		return false
	}
	q, err := qp.Question()
	if err != nil {
		return false
	}
	r, err := rp.Question()
	if err != nil {
		return false
	}
	return q.Type == r.Type && q.Class == r.Class && strings.EqualFold(q.Name.String(), r.Name.String())
}

// runResolverQuery performs one c-ares query. It is synchronous; the caller
// runs it on a goroutine and completion reaches JavaScript through dnsManager.
// Its UDP and TCP exchanges share per-server connections with overlapping
// queries through acquireConn; the retry, failover, timeout and TCP-upgrade
// rules follow ares_process.c.
func (c *dnsChannel) runResolverQuery(q *dnsQuery, name string, typ uint16) (int, []map[string]any, []uint32) {
	defer c.untrack(q)
	select {
	case <-q.cancel:
		return aresCancelled, nil, nil
	default:
	}
	qid := c.reserveQueryID()
	defer c.releaseQueryID(qid)
	packet, st := packQuery(name, dnsTypeOf(typ), qid)
	if st != aresOK {
		return st, nil, nil
	}
	c.mu.Lock()
	serverCount := len(c.servers)
	tries := c.tries
	useTCP := c.useTCP
	c.mu.Unlock()
	if serverCount == 0 {
		return aresNoServer, nil, nil
	}
	if tries < 1 {
		tries = 1
	}
	maxTries := serverCount * tries
	last := aresTimeout
	usingTCP := useTCP
	for tryCount := 0; tryCount < maxTries; {
		server := c.selectServer(nil)
		if server == nil {
			return aresNoServer, nil, nil
		}
		wait := c.queryTimeout(server, tryCount, serverCount)
		started := time.Now()
		var resp []byte
		var err error
		if usingTCP {
			resp, err = exchangeTCP(c, server, packet, wait, q)
		} else {
			resp, err = exchangeUDP(c, server, packet, wait, q)
		}
		select {
		case <-q.cancel:
			return aresCancelled, nil, nil
		default:
		}
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				last = aresTimeout
			} else {
				last = aresConnRefused
			}
			c.markServerFailure(server)
			tryCount++
			continue
		}
		if !responseMatches(resp, packet) {
			// c-ares drops an unmatched or late answer and waits for the real
			// one. A single datagram socket cannot wait again here, so account
			// it as a timeout of this try.
			last = aresTimeout
			c.markServerFailure(server)
			tryCount++
			continue
		}
		var p dnsmessage.Parser
		h, herr := p.Start(resp)
		if herr != nil {
			return aresBadResp, nil, nil
		}
		if h.Truncated && !usingTCP {
			// A truncated UDP answer is requeued over TCP without consuming one
			// of the query's tries. Once c-ares switches a query to TCP, later
			// retries of that query stay on TCP (ares_process.c).
			usingTCP = true
			resp, err = exchangeTCP(c, server, packet, wait, q)
			select {
			case <-q.cancel:
				return aresCancelled, nil, nil
			default:
			}
			if err != nil {
				last = aresConnRefused
				c.markServerFailure(server)
				tryCount++
				continue
			}
			if !responseMatches(resp, packet) {
				last = aresBadResp
				c.markServerFailure(server)
				tryCount++
				continue
			}
		}
		latency := time.Since(started)
		// The response reached the right query. Node sets ARES_FLAG_NOCHECKRESP,
		// so SERVFAIL/REFUSED are final parser results rather than failover
		// reasons; the server is nevertheless good because it answered.
		st, recs, ttls := parseAnswer(resp, typ)
		countable := h.RCode == dnsmessage.RCodeSuccess || h.RCode == dnsmessage.RCodeNameError
		c.markServerGood(server, latency, countable)
		return st, recs, ttls
	}
	return last, nil, nil
}

func jsonString(v any) string { b, _ := json.Marshal(v); return string(b) }
