//go:build linux && netgo

package nodeos

import (
	"os"
	"syscall"
)

func netlinkMessagesLinux(raw []byte) ([]netlinkMessage, error) {
	messages, err := syscall.ParseNetlinkMessage(raw)
	if err != nil {
		return nil, err
	}
	out := make([]netlinkMessage, 0, len(messages))
	for i := range messages {
		m := netlinkMessage{typ: messages[i].Header.Type, data: messages[i].Data}
		if m.typ == rtmNewLink || m.typ == rtmNewAddr {
			if len(m.data) < netlinkAttrPayloadOffset(m.typ) {
				return nil, syscall.EINVAL
			}
			attrs, err := syscall.ParseNetlinkRouteAttr(&messages[i])
			if err != nil {
				return nil, err
			}
			m.attrs = make([]netlinkAttr, 0, len(attrs))
			for _, attr := range attrs {
				m.attrs = append(m.attrs, netlinkAttr{typ: attr.Attr.Type & nlaTypeMask, value: attr.Value})
			}
		}
		out = append(out, m)
	}
	return out, nil
}

// InterfaceAddresses is uv_interface_addresses over the same two netlink
// dumps glibc uses for getifaddrs. Address entries stay in RTM_GETADDR order;
// their labels, flags, local addresses, netmasks, MACs and IPv6 scope IDs are
// derived as glibc and libuv derive them.
func InterfaceAddresses() ([]InterfaceAddress, error) {
	linkRaw, err := syscall.NetlinkRIB(syscall.RTM_GETLINK, syscall.AF_UNSPEC)
	if err != nil {
		return nil, os.NewSyscallError("netlinkrib", err)
	}
	addrRaw, err := syscall.NetlinkRIB(syscall.RTM_GETADDR, syscall.AF_UNSPEC)
	if err != nil {
		return nil, os.NewSyscallError("netlinkrib", err)
	}
	linkMessages, err := netlinkMessagesLinux(linkRaw)
	if err != nil {
		return nil, err
	}
	addrMessages, err := netlinkMessagesLinux(addrRaw)
	if err != nil {
		return nil, err
	}
	return interfaceAddressesFromMessages(linkMessages, addrMessages), nil
}
