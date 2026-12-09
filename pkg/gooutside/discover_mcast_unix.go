//go:build !windows && !godeep

package gooutside

import (
	"net"

	"golang.org/x/sys/unix"
)

func joinDiscoveryGroup(pc net.PacketConn) {
	controlUDP(pc, func(fd uintptr) {
		_ = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_MULTICAST_LOOP, 1)
		var multi [4]byte
		copy(multi[:], discoveryGroup)
		for _, ip := range ipv4IfaceAddrs() {
			var iface [4]byte
			copy(iface[:], ip)
			_ = unix.SetsockoptIPMreq(int(fd), unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP, &unix.IPMreq{
				Multiaddr: multi,
				Interface: iface,
			})
		}
	})
}

func sendMulticast(pc net.PacketConn, port int, raw []byte) {
	dst := &net.UDPAddr{IP: append(net.IP(nil), discoveryGroup...), Port: port}
	for _, ip := range ipv4IfaceAddrs() {
		var iface [4]byte
		copy(iface[:], ip)
		controlUDP(pc, func(fd uintptr) {
			_ = unix.SetsockoptInet4Addr(int(fd), unix.IPPROTO_IP, unix.IP_MULTICAST_IF, iface)
		})
		_, _ = pc.WriteTo(raw, dst)
	}
}

func controlUDP(pc net.PacketConn, fn func(uintptr)) {
	uc, ok := pc.(*net.UDPConn)
	if !ok {
		return
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return
	}
	_ = raw.Control(fn)
}
