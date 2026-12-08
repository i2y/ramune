package ramune

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"sync"
)

// dnsCompletion is one completed lookup, reverse lookup or resolver query.
type dnsCompletion struct {
	id      int
	payload string
}

type dnsManager struct {
	r          *Runtime
	mu         sync.Mutex
	pending    int
	closed     bool
	nextID     int
	channels   map[int]*dnsChannel
	queries    map[int]*dnsQuery
	works      map[int]*fsWork
	done       []dnsCompletion
	onComplete *JSFunc
	wg         sync.WaitGroup
}

func (m *dnsManager) complete(id int, v any) {
	b, _ := json.Marshal(v)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.done = append(m.done, dnsCompletion{id, string(b)})
	m.mu.Unlock()
	m.r.Wake()
}

func (m *dnsManager) finishDelivery() {
	m.mu.Lock()
	m.pending--
	m.mu.Unlock()
}

// finishRequest releases the goroutine/worker lifetime reference created by
// newRequest. It is independent of finishDelivery: Runtime.Close may discard
// the JavaScript completion while it still has to wait for the worker.
func (m *dnsManager) finishRequest() {
	m.wg.Done()
}

// abandonRequest balances a request whose native operation refused to start.
func (m *dnsManager) abandonRequest(id int) {
	m.mu.Lock()
	m.pending--
	delete(m.queries, id)
	m.mu.Unlock()
	m.wg.Done()
}

func (m *dnsManager) ProcessEvents(r *Runtime) {
	m.mu.Lock()
	done := m.done
	m.done = nil
	onComplete := m.onComplete
	m.mu.Unlock()
	for _, c := range done {
		if onComplete != nil {
			_, _ = onComplete.callLocked(float64(c.id), c.payload)
		}
		m.finishDelivery()
	}
}

func (m *dnsManager) HasActive() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pending > 0
}

func (m *dnsManager) Close() {
	m.mu.Lock()
	m.closed = true
	onComplete := m.onComplete
	m.onComplete = nil
	channels := m.channels
	m.channels = map[int]*dnsChannel{}
	works := m.works
	m.works = map[int]*fsWork{}
	m.done = nil
	m.mu.Unlock()
	for _, c := range channels {
		c.shutdown()
	}
	// uv_cancel can only remove work that has not started. Started libc
	// lookups run to completion, and wg below waits for them as Runtime.Close
	// is specified to do.
	for id, w := range works {
		if fsCancel(w) {
			m.mu.Lock()
			delete(m.works, id)
			m.mu.Unlock()
			m.wg.Done()
		}
	}
	m.wg.Wait()
	if onComplete != nil {
		_ = onComplete.Close()
	}
}

func (m *dnsManager) newRequest() int {
	m.mu.Lock()
	m.nextID++
	id := m.nextID
	m.pending++
	m.wg.Add(1)
	m.mu.Unlock()
	return id
}

func (m *dnsManager) channel(id int) *dnsChannel {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.channels[id]
}

type dnsLookupResult struct {
	Status    int      `json:"status"`
	Addresses []string `json:"addresses,omitempty"`
	Host      string   `json:"host,omitempty"`
	Service   string   `json:"service,omitempty"`
}

func systemGetaddrinfo(host string, family, hints, order int) dnsLookupResult {
	status, ips := libcGetaddrinfo(host, family, hints)
	if status != 0 {
		return dnsLookupResult{Status: status}
	}
	var v4, v6, both []string
	for _, ip := range ips {
		// The orders sort by ai_family, as AfterGetAddrInfo does: an AF_INET6
		// result stays IPv6 even when it is v4-mapped (::ffff:127.0.0.1), and
		// its text parses as a 16-byte address.
		if a, err := netip.ParseAddr(ip); err == nil && a.Is4() {
			v4 = append(v4, ip)
		} else {
			v6 = append(v6, ip)
		}
		both = append(both, ip)
	}
	var out []string
	switch order {
	case 1: // DNS_ORDER_IPV4_FIRST
		out = append(append([]string{}, v4...), v6...)
	case 2: // DNS_ORDER_IPV6_FIRST
		out = append(append([]string{}, v6...), v4...)
	default:
		out = both
	}
	if len(out) == 0 {
		return dnsLookupResult{Status: uvEAINodata}
	}
	return dnsLookupResult{Status: 0, Addresses: out}
}

func systemGetnameinfo(ip string, port int) dnsLookupResult {
	status, host, service := libcGetnameinfo(ip, port)
	return dnsLookupResult{Status: status, Host: host, Service: service}
}

func parseIPCanonical(s string) string {
	ip, err := netip.ParseAddr(s)
	if err != nil {
		return ""
	}
	return ip.Unmap().String()
}

func dnsTypeCode(name string) uint16 {
	switch name {
	case "queryA":
		return 1
	case "queryAaaa":
		return 28
	case "queryAny":
		return 255
	case "queryCaa":
		return 257
	case "queryCname":
		return 5
	case "queryMx":
		return 15
	case "queryNaptr":
		return 35
	case "queryNs":
		return 2
	case "queryPtr":
		return 12
	case "querySoa":
		return 6
	case "querySrv":
		return 33
	case "queryTlsa":
		return 52
	case "queryTxt":
		return 16
	}
	return 0
}

func (m *dnsManager) native(args []any) (any, error) {
	op := goFuncStringArg(args, 0)
	switch op {
	case "newChannel":
		m.mu.Lock()
		m.nextID++
		id := m.nextID
		m.channels[id] = newDNSChannel(goFuncIntArg(args, 1), goFuncIntArg(args, 2), goFuncIntArg(args, 3))
		m.mu.Unlock()
		return float64(id), nil
	case "destroyChannel":
		id := goFuncIntArg(args, 1)
		m.mu.Lock()
		c := m.channels[id]
		delete(m.channels, id)
		m.mu.Unlock()
		if c != nil {
			c.shutdown()
		}
		return nil, nil
	case "onComplete":
		fn, _ := goFuncArg(args, 1).(*JSFunc)
		m.mu.Lock()
		old := m.onComplete
		m.onComplete = fn
		m.mu.Unlock()
		if old != nil {
			_ = old.Close()
		}
		return nil, nil
	case "strerror":
		code := goFuncIntArg(args, 1)
		if s, ok := aresMessages[code]; ok {
			return s, nil
		}
		return "Unknown error", nil
	case "canonicalizeIP":
		if s := parseIPCanonical(goFuncStringArg(args, 1)); s != "" {
			return s, nil
		}
		return nil, nil
	case "convertIpv6StringToBuffer":
		ip, err := netip.ParseAddr(goFuncStringArg(args, 1))
		if err != nil || !ip.Is6() {
			return nil, fmt.Errorf("Invalid IPv6 address")
		}
		b := ip.As16()
		return append([]byte(nil), b[:]...), nil
	case "getServers":
		c := m.channel(goFuncIntArg(args, 1))
		if c == nil {
			return "[]", nil
		}
		c.mu.Lock()
		rows := make([][]any, 0, len(c.servers))
		for _, s := range c.servers {
			rows = append(rows, []any{s.IP.String(), s.Port})
		}
		c.mu.Unlock()
		return jsonString(rows), nil
	case "setServers":
		c := m.channel(goFuncIntArg(args, 1))
		if c == nil {
			return float64(aresDestruction), nil
		}
		if c.activeCount() != 0 {
			return float64(dnsESetSrvPending), nil
		}
		var servers []dnsServer
		arr, _ := goFuncArg(args, 2).([]any)
		for _, rowv := range arr {
			row, _ := rowv.([]any)
			if len(row) < 3 {
				return float64(aresBadStr), nil
			}
			ip, err := netip.ParseAddr(fmt.Sprint(row[1]))
			if err != nil {
				return float64(aresBadStr), nil
			}
			port := 53
			if f, ok := row[2].(float64); ok {
				port = int(f)
			}
			servers = append(servers, dnsServer{IP: ip.Unmap(), Port: port})
		}
		reconcileServers(c, servers)
		return float64(aresOK), nil
	case "setLocalAddress":
		c := m.channel(goFuncIntArg(args, 1))
		if c == nil {
			return nil, nil
		}
		first, second := goFuncStringArg(args, 2), goFuncStringArg(args, 3)
		ip1, err := netip.ParseAddr(first)
		if err != nil {
			return nil, fmt.Errorf("Invalid IP address.")
		}
		var ip2 netip.Addr
		if second != "" {
			var err2 error
			ip2, err2 = netip.ParseAddr(second)
			if err2 != nil {
				return nil, fmt.Errorf("Invalid IP address.")
			}
		}
		c.mu.Lock()
		if ip1.Is4() {
			c.local4 = ip1
		} else {
			c.local6 = ip1
		}
		if second != "" {
			if ip2.Is4() == ip1.Is4() {
				c.mu.Unlock()
				return nil, fmt.Errorf("Cannot specify two IPv%d addresses.", map[bool]int{true: 4, false: 6}[ip1.Is4()])
			}
			if ip2.Is4() {
				c.local4 = ip2
			} else {
				c.local6 = ip2
			}
		} else if ip1.Is4() {
			c.local6 = netip.Addr{}
		} else {
			c.local4 = netip.Addr{}
		}
		c.mu.Unlock()
		return nil, nil
	case "cancel":
		if c := m.channel(goFuncIntArg(args, 1)); c != nil {
			c.cancelAll()
		}
		return nil, nil
	case "query":
		reqID := goFuncIntArg(args, 1)
		c := m.channel(goFuncIntArg(args, 2))
		method := goFuncStringArg(args, 3)
		name := goFuncStringArg(args, 4)
		if err := m.r.perms.CheckNet(name); err != nil {
			m.abandonRequest(reqID)
			return nil, err
		}
		if c == nil {
			m.abandonRequest(reqID)
			return float64(aresDestruction), nil
		}
		typ := dnsTypeCode(method)
		if method == "getHostByAddr" {
			var st int
			name, st = reverseName(name)
			if st != aresOK {
				m.abandonRequest(reqID)
				return float64(st), nil
			}
			typ = 12
		}
		q := &dnsQuery{cancel: make(chan struct{})}
		// Track synchronously. Otherwise Resolver.cancel can scan the channel
		// before the query goroutine has run and miss a query that is already
		// visible to JavaScript.
		if !c.track(q) {
			m.abandonRequest(reqID)
			return float64(aresDestruction), nil
		}
		m.mu.Lock()
		m.queries[reqID] = q
		m.mu.Unlock()
		go func() {
			defer m.finishRequest()
			st, records, ttls := c.runResolverQuery(q, name, typ)
			m.mu.Lock()
			delete(m.queries, reqID)
			m.mu.Unlock()
			status := any(aresName(st))
			if st == aresOK {
				status = float64(0)
			}
			m.complete(reqID, map[string]any{"kind": "query", "status": status, "records": records, "ttls": ttls, "reverse": method == "getHostByAddr"})
		}()
		return float64(aresOK), nil
	case "getaddrinfo":
		reqID := goFuncIntArg(args, 1)
		host := goFuncStringArg(args, 2)
		if err := m.r.perms.CheckNet(host); err != nil {
			m.abandonRequest(reqID)
			return nil, err
		}
		family, hints, order := goFuncIntArg(args, 3), goFuncIntArg(args, 4), goFuncIntArg(args, 5)
		w := &fsWork{id: reqID, run: func() (any, any) { return systemGetaddrinfo(host, family, hints, order), nil }}
		w.complete = func(w *fsWork, result, record any) {
			defer m.finishRequest()
			m.mu.Lock()
			delete(m.works, reqID)
			m.mu.Unlock()
			r := result.(dnsLookupResult)
			m.complete(reqID, map[string]any{"kind": "addrinfo", "status": r.Status, "addresses": r.Addresses})
		}
		m.mu.Lock()
		m.works[reqID] = w
		m.mu.Unlock()
		fsSubmit(w)
		return float64(0), nil
	case "getnameinfo":
		reqID := goFuncIntArg(args, 1)
		ip := goFuncStringArg(args, 2)
		if err := m.r.perms.CheckNet(ip); err != nil {
			m.abandonRequest(reqID)
			return nil, err
		}
		port := goFuncIntArg(args, 3)
		w := &fsWork{id: reqID, run: func() (any, any) { return systemGetnameinfo(ip, port), nil }}
		w.complete = func(w *fsWork, result, record any) {
			defer m.finishRequest()
			m.mu.Lock()
			delete(m.works, reqID)
			m.mu.Unlock()
			r := result.(dnsLookupResult)
			m.complete(reqID, map[string]any{"kind": "nameinfo", "status": r.Status, "host": r.Host, "service": r.Service})
		}
		m.mu.Lock()
		m.works[reqID] = w
		m.mu.Unlock()
		fsSubmit(w)
		return float64(0), nil
	case "request":
		return float64(m.newRequest()), nil
	}
	return nil, fmt.Errorf("unknown dns native op %q", op)
}

// installDNSNodeLocked registers the native of nodebinding/cares_wrap.js.
func (r *Runtime) installDNSNodeLocked() error {
	m := &dnsManager{r: r, channels: map[int]*dnsChannel{}, queries: map[int]*dnsQuery{}, works: map[int]*fsWork{}}
	r.customTickMgrs = append(r.customTickMgrs, m)
	return r.registerFuncLocked("__go_dns", m.native)
}
