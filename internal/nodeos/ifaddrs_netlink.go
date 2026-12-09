package nodeos

import (
	"encoding/binary"
	"errors"
	"net"
	"strings"
)

// Linux netlink constants. They are written here rather than taken from
// syscall so this parser and its fixtures compile on every test host.
const (
	nlmsgDone     = 3
	rtmNewLink    = 16
	rtmNewAddr    = 20
	iflaAddress   = 1
	iflaIfName    = 3
	ifaAddress    = 1
	ifaLocal      = 2
	ifaLabel      = 3
	afInet        = 2
	afInet6       = 10
	nlIFFUp       = 0x1
	nlIFFLoopback = 0x8
	nlIFFRunning  = 0x40
	nlaTypeMask   = 0x3fff
	nlmsgHdrLen   = 16
	ifInfomsgLen  = 16
	ifAddrmsgLen  = 8
)

var errInvalidNetlink = errors.New("invalid netlink message")

type netlinkAttr struct {
	typ   uint16
	value []byte
}

type netlinkMessage struct {
	typ   uint16
	data  []byte
	attrs []netlinkAttr
}

func netlinkAlign(n int) int {
	return (n + 3) &^ 3
}

func netlinkAttrPayloadOffset(typ uint16) int {
	switch typ {
	case rtmNewLink:
		return ifInfomsgLen
	case rtmNewAddr:
		return ifAddrmsgLen
	default:
		return 0
	}
}

func parseNetlinkAttrs(b []byte) ([]netlinkAttr, error) {
	var out []netlinkAttr
	for len(b) >= 4 {
		alen := int(binary.NativeEndian.Uint16(b))
		if alen < 4 || alen > len(b) {
			return nil, errInvalidNetlink
		}
		typ := binary.NativeEndian.Uint16(b[2:]) & nlaTypeMask
		out = append(out, netlinkAttr{typ: typ, value: b[4:alen]})
		b = b[netlinkAlign(alen):]
	}
	return out, nil
}

// parseNetlinkMessageBytes parses one RTM_GETLINK or RTM_GETADDR dump. It
// mirrors syscall.ParseNetlinkMessage and ParseNetlinkRouteAttr, neither of
// which compiles into the macOS test binary.
func parseNetlinkMessageBytes(raw []byte) ([]netlinkMessage, error) {
	var out []netlinkMessage
	for len(raw) >= nlmsgHdrLen {
		ln := int(binary.NativeEndian.Uint32(raw))
		if ln < nlmsgHdrLen || netlinkAlign(ln) > len(raw) {
			return nil, errInvalidNetlink
		}
		typ := binary.NativeEndian.Uint16(raw[4:])
		data := raw[nlmsgHdrLen:ln]
		m := netlinkMessage{typ: typ, data: data}
		if off := netlinkAttrPayloadOffset(typ); off != 0 {
			if len(data) < off {
				return nil, errInvalidNetlink
			}
			attrs, err := parseNetlinkAttrs(data[off:])
			if err != nil {
				return nil, err
			}
			m.attrs = attrs
		}
		out = append(out, m)
		raw = raw[netlinkAlign(ln):]
	}
	return out, nil
}

type netlinkLink struct {
	index int
	flags uint32
	name  string
	mac   []byte
}

type netlinkAddr struct {
	index     int
	family    int
	prefixlen int
	label     string
	hasLabel  bool
	local     []byte
	address   []byte
}

func netlinkCString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

func netlinkAttrValue(attrs []netlinkAttr, typ uint16) ([]byte, bool) {
	for _, attr := range attrs {
		if attr.typ == typ {
			return attr.value, true
		}
	}
	return nil, false
}

func netlinkLinks(messages []netlinkMessage) []netlinkLink {
	var out []netlinkLink
	for _, m := range messages {
		if m.typ != rtmNewLink || len(m.data) < ifInfomsgLen {
			continue
		}
		link := netlinkLink{
			index: int(int32(binary.NativeEndian.Uint32(m.data[4:]))),
		}
		link.flags = binary.NativeEndian.Uint32(m.data[8:])
		if v, ok := netlinkAttrValue(m.attrs, iflaIfName); ok {
			link.name = netlinkCString(v)
		}
		if v, ok := netlinkAttrValue(m.attrs, iflaAddress); ok {
			link.mac = append([]byte(nil), v...)
		}
		out = append(out, link)
	}
	return out
}

func netlinkAddrs(messages []netlinkMessage) []netlinkAddr {
	var out []netlinkAddr
	for _, m := range messages {
		if m.typ != rtmNewAddr || len(m.data) < ifAddrmsgLen {
			continue
		}
		addr := netlinkAddr{
			family: int(m.data[0]), prefixlen: int(m.data[1]),
			index: int(int32(binary.NativeEndian.Uint32(m.data[4:]))),
		}
		if v, ok := netlinkAttrValue(m.attrs, ifaLocal); ok {
			addr.local = append([]byte(nil), v...)
		}
		if v, ok := netlinkAttrValue(m.attrs, ifaAddress); ok {
			addr.address = append([]byte(nil), v...)
		}
		if v, ok := netlinkAttrValue(m.attrs, ifaLabel); ok {
			addr.label = netlinkCString(v)
			addr.hasLabel = true
		}
		out = append(out, addr)
	}
	return out
}

func netlinkNetmask(prefixlen, bits int) net.IPMask {
	mask := make([]byte, bits/8)
	for i := 0; i < prefixlen && i/8 < len(mask); i++ {
		mask[i/8] |= 1 << uint(7-i%8)
	}
	return net.IPMask(mask)
}

func interfaceAddressesFromMessages(messagesLink, messagesAddr []netlinkMessage) []InterfaceAddress {
	links := netlinkLinks(messagesLink)
	addrs := netlinkAddrs(messagesAddr)
	byIndex := make(map[int]netlinkLink, len(links))
	for _, link := range links {
		byIndex[link.index] = link
	}
	var out []InterfaceAddress
	for _, addr := range addrs {
		link, ok := byIndex[addr.index]
		if !ok || link.flags&nlIFFUp == 0 || link.flags&nlIFFRunning == 0 {
			continue
		}
		ip := addr.local
		if len(ip) == 0 {
			ip = addr.address
		}
		wantLen := 0
		family := ""
		switch addr.family {
		case afInet:
			wantLen, family = 4, "IPv4"
		case afInet6:
			wantLen, family = 16, "IPv6"
		default:
			continue
		}
		if len(ip) != wantLen {
			continue
		}
		// glibc's getifaddrs caps the prefix length at the family's.
		prefixlen := min(addr.prefixlen, wantLen*8)
		name := link.name
		if addr.hasLabel {
			name = addr.label
		}
		entry := InterfaceAddress{
			Name: name, Address: net.IP(ip).String(),
			Netmask: net.IP(netlinkNetmask(prefixlen, wantLen*8)).String(),
			Family:  family, MAC: "00:00:00:00:00:00", Internal: link.flags&nlIFFLoopback != 0,
		}
		if family == "IPv6" {
			entry.HasScope = true
			entry.ScopeID = ipv6ScopeID(addr.index, net.IP(ip))
		}
		out = append(out, entry)
	}
	// uv_interface_addresses then takes the physical addresses from the
	// AF_PACKET entries, which getifaddrs makes of the links with an
	// IFLA_ADDRESS, in link order: an up and running link gives its first
	// six bytes to every address whose name is the link's, or the link's
	// followed by a colon (alias interfaces share their link's address).
	for _, link := range links {
		if link.flags&nlIFFUp == 0 || link.flags&nlIFFRunning == 0 || link.mac == nil {
			continue
		}
		mac := hardwareMACString(link.mac)
		for i := range out {
			name := out[i].Name
			if strings.HasPrefix(name, link.name) && (len(name) == len(link.name) || name[len(link.name)] == ':') {
				out[i].MAC = mac
			}
		}
	}
	return out
}

// interfaceAddressesFromNetlink parses the two raw dumps in the order glibc
// gets them and applies uv_interface_addresses's filtering.
func interfaceAddressesFromNetlink(linkRaw, addrRaw []byte) ([]InterfaceAddress, error) {
	linkMessages, err := parseNetlinkMessageBytes(linkRaw)
	if err != nil {
		return nil, err
	}
	addrMessages, err := parseNetlinkMessageBytes(addrRaw)
	if err != nil {
		return nil, err
	}
	return interfaceAddressesFromMessages(linkMessages, addrMessages), nil
}
