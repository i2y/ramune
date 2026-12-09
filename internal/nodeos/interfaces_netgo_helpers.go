package nodeos

import (
	"fmt"
	"net"
)

func hardwareMACString(addr net.HardwareAddr) string {
	var mac [6]byte
	copy(mac[:], addr)
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", mac[0], mac[1], mac[2], mac[3], mac[4], mac[5])
}

func ipv6ScopeID(index int, ip net.IP) uint32 {
	if ip.To4() != nil {
		return 0
	}
	b := ip.To16()
	if b == nil {
		return 0
	}
	fe80 := b[0] == 0xfe && b[1]&0xc0 == 0x80
	multicastLinkLocal := b[0] == 0xff && b[1]&0x0f == 0x02
	if fe80 || multicastLinkLocal {
		return uint32(index)
	}
	return 0
}
