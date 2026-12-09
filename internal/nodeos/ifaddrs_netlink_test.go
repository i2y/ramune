package nodeos

import (
	"encoding/binary"
	"net"
	"reflect"
	"testing"
)

func fixtureAttr(typ uint16, value []byte) []byte {
	ln := 4 + len(value)
	out := make([]byte, 4, netlinkAlign(ln))
	binary.NativeEndian.PutUint16(out, uint16(ln))
	binary.NativeEndian.PutUint16(out[2:], typ)
	out = append(out, value...)
	for len(out) < netlinkAlign(ln) {
		out = append(out, 0)
	}
	return out
}

func fixtureMessage(typ uint16, payload []byte) []byte {
	ln := nlmsgHdrLen + len(payload)
	out := make([]byte, nlmsgHdrLen, netlinkAlign(ln))
	binary.NativeEndian.PutUint32(out, uint32(ln))
	binary.NativeEndian.PutUint16(out[4:], typ)
	out = append(out, payload...)
	for len(out) < netlinkAlign(ln) {
		out = append(out, 0)
	}
	return out
}

func fixtureLink(index int, flags uint32, name string, mac []byte) []byte {
	payload := make([]byte, ifInfomsgLen)
	binary.NativeEndian.PutUint16(payload[2:], 1)
	binary.NativeEndian.PutUint32(payload[4:], uint32(index))
	binary.NativeEndian.PutUint32(payload[8:], flags)
	payload = append(payload, fixtureAttr(iflaIfName, append([]byte(name), 0))...)
	if mac != nil {
		payload = append(payload, fixtureAttr(iflaAddress, mac)...)
	}
	return fixtureMessage(rtmNewLink, payload)
}

func fixtureAddr(family, prefixlen, index int, label string, local, address []byte) []byte {
	payload := make([]byte, ifAddrmsgLen)
	payload[0] = byte(family)
	payload[1] = byte(prefixlen)
	binary.NativeEndian.PutUint32(payload[4:], uint32(index))
	if address != nil {
		payload = append(payload, fixtureAttr(ifaAddress, address)...)
	}
	if local != nil {
		payload = append(payload, fixtureAttr(ifaLocal, local)...)
	}
	if label != "" {
		payload = append(payload, fixtureAttr(ifaLabel, append([]byte(label), 0))...)
	}
	return fixtureMessage(rtmNewAddr, payload)
}

func fixtureDone() []byte { return fixtureMessage(nlmsgDone, nil) }

func ip4(a, b, c, d byte) []byte { return []byte{a, b, c, d} }

func ip6(s string) []byte { return net.ParseIP(s).To16() }

func TestInterfaceAddressesFromNetlink(t *testing.T) {
	const upRunning = nlIFFUp | nlIFFRunning
	linkDump := append([]byte{},
		fixtureLink(1, upRunning|nlIFFLoopback, "lo", nil)...)
	linkDump = append(linkDump, fixtureLink(2, upRunning, "eth0", []byte{2, 3, 4, 5, 6, 7})...)
	linkDump = append(linkDump, fixtureLink(3, 0, "ethdown", []byte{8, 8, 8, 8, 8, 8})...)
	linkDump = append(linkDump, fixtureLink(4, upRunning, "peer0", nil)...)
	linkDump = append(linkDump, fixtureLink(5, upRunning, "nolab0", []byte{16, 17, 18, 19, 20, 21})...)
	linkDump = append(linkDump, fixtureDone()...)

	addrDump := append([]byte{},
		fixtureAddr(afInet, 8, 1, "lo", nil, ip4(127, 0, 0, 1))...)
	addrDump = append(addrDump, fixtureAddr(afInet, 24, 2, "eth0", nil, ip4(192, 0, 2, 1))...)
	addrDump = append(addrDump, fixtureAddr(afInet, 24, 2, "eth0:1", nil, ip4(192, 0, 2, 2))...)
	// A label that only starts with the link's name is not an alias, and
	// an alias of a link that is down gets no address from it.
	addrDump = append(addrDump, fixtureAddr(afInet, 24, 2, "eth0x", nil, ip4(192, 0, 2, 3))...)
	addrDump = append(addrDump, fixtureAddr(afInet, 24, 2, "ethdown:0", nil, ip4(192, 0, 2, 4))...)
	// getifaddrs caps a prefix length longer than the family's.
	addrDump = append(addrDump, fixtureAddr(afInet, 40, 5, "", nil, ip4(192, 0, 2, 6))...)
	addrDump = append(addrDump, fixtureAddr(afInet, 32, 4, "peer0", ip4(198, 51, 100, 1), ip4(198, 51, 100, 2))...)
	addrDump = append(addrDump, fixtureAddr(afInet, 24, 5, "", nil, ip4(192, 0, 2, 5))...)
	addrDump = append(addrDump, fixtureAddr(afInet, 24, 3, "ethdown", nil, ip4(203, 0, 113, 1))...)
	addrDump = append(addrDump, fixtureAddr(afInet6, 128, 1, "lo", nil, ip6("::1"))...)
	addrDump = append(addrDump, fixtureAddr(afInet6, 64, 2, "eth0", nil, ip6("2001:db8::1"))...)
	addrDump = append(addrDump, fixtureAddr(afInet6, 64, 2, "eth0", nil, ip6("fe80::1"))...)
	addrDump = append(addrDump, fixtureAddr(afInet6, 128, 2, "eth0", nil, ip6("ff02::1"))...)
	addrDump = append(addrDump, fixtureDone()...)

	got, err := interfaceAddressesFromNetlink(linkDump, addrDump)
	if err != nil {
		t.Fatal(err)
	}
	want := []InterfaceAddress{
		{Name: "lo", Address: "127.0.0.1", Netmask: "255.0.0.0", Family: "IPv4", MAC: "00:00:00:00:00:00", Internal: true},
		{Name: "eth0", Address: "192.0.2.1", Netmask: "255.255.255.0", Family: "IPv4", MAC: "02:03:04:05:06:07"},
		{Name: "eth0:1", Address: "192.0.2.2", Netmask: "255.255.255.0", Family: "IPv4", MAC: "02:03:04:05:06:07"},
		{Name: "eth0x", Address: "192.0.2.3", Netmask: "255.255.255.0", Family: "IPv4", MAC: "00:00:00:00:00:00"},
		{Name: "ethdown:0", Address: "192.0.2.4", Netmask: "255.255.255.0", Family: "IPv4", MAC: "00:00:00:00:00:00"},
		{Name: "nolab0", Address: "192.0.2.6", Netmask: "255.255.255.255", Family: "IPv4", MAC: "10:11:12:13:14:15"},
		{Name: "peer0", Address: "198.51.100.1", Netmask: "255.255.255.255", Family: "IPv4", MAC: "00:00:00:00:00:00"},
		{Name: "nolab0", Address: "192.0.2.5", Netmask: "255.255.255.0", Family: "IPv4", MAC: "10:11:12:13:14:15"},
		{Name: "lo", Address: "::1", Netmask: "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff", Family: "IPv6", MAC: "00:00:00:00:00:00", Internal: true, ScopeID: 0, HasScope: true},
		{Name: "eth0", Address: "2001:db8::1", Netmask: "ffff:ffff:ffff:ffff::", Family: "IPv6", MAC: "02:03:04:05:06:07", ScopeID: 0, HasScope: true},
		{Name: "eth0", Address: "fe80::1", Netmask: "ffff:ffff:ffff:ffff::", Family: "IPv6", MAC: "02:03:04:05:06:07", ScopeID: 2, HasScope: true},
		{Name: "eth0", Address: "ff02::1", Netmask: "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff", Family: "IPv6", MAC: "02:03:04:05:06:07", ScopeID: 2, HasScope: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("entries\n got: %#v\nwant: %#v", got, want)
	}
}

func TestParseNetlinkMessageBytesRejectsTruncation(t *testing.T) {
	good := fixtureLink(1, nlIFFUp|nlIFFRunning, "lo", nil)
	if _, err := parseNetlinkMessageBytes(good[:len(good)-1]); err == nil {
		t.Fatal("truncated message parsed")
	}
}
