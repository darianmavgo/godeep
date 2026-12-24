package netstack

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"

	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/loopback"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv6"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
)

// loopbackID is the interface for 127.0.0.0/8 and ::1. What is sent there comes
// back and never gets to a device, and gVisor drops what a device brings from or
// for such an address (AllowExternalLoopbackTraffic is off).
const loopbackID = 2

func addLoopback(s *stack.Stack) error {
	if err := s.CreateNICWithOptions(loopbackID, loopback.New(), stack.NICOptions{Name: "lo"}); err != nil {
		return fmt.Errorf("netstack: create loopback: %s", err)
	}
	for _, a := range []tcpip.ProtocolAddress{
		{Protocol: ipv4.ProtocolNumber, AddressWithPrefix: tcpip.AddressWithPrefix{Address: header.IPv4Loopback, PrefixLen: 8}},
		{Protocol: ipv6.ProtocolNumber, AddressWithPrefix: header.IPv6Loopback.WithPrefix()},
	} {
		if err := s.AddProtocolAddress(loopbackID, a, stack.AddressProperties{}); err != nil {
			return fmt.Errorf("netstack: loopback address: %s", err)
		}
	}
	s.SetRouteTable(loopbackRoutes())
	return nil
}

func loopbackRoutes() []tcpip.Route {
	return []tcpip.Route{
		{Destination: header.IPv4LoopbackSubnet, NIC: loopbackID},
		{Destination: header.IPv6Loopback.WithPrefix().Subnet(), NIC: loopbackID},
	}
}

// isLocalhost reports whether name is this machine, whatever name servers say
// (RFC 6761).
func isLocalhost(name string) bool {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	return name == "localhost" || strings.HasSuffix(name, ".localhost")
}

var localhost = []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1}), netip.IPv6Loopback()}

// Local is st for this machine only: it works without a network.
type Local struct{ st *Stack }

// Local returns the part of st that never leaves the machine.
func (st *Stack) Local() Local { return Local{st} }

// Has reports whether addr, host:port, is one of this machine's own.
func (Local) Has(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback() || err != nil && isLocalhost(host)
}

func (l Local) Listen(ctx context.Context, network, addr string) (net.Listener, error) {
	return l.st.Listen(ctx, network, addr)
}

func (l Local) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	return l.st.Dial(ctx, network, addr)
}

func (l Local) ListenPacket(ctx context.Context, network, addr string) (net.PacketConn, error) {
	return l.st.ListenPacket(ctx, network, addr)
}
