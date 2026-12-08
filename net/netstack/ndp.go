package netstack

import (
	"net/netip"
	"slices"
	"time"

	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv6"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
)

// ndpDispatcher takes what router advertisements say (SLAAC addresses,
// routes, RDNSS name servers) into the Stack. gVisor calls it with its NDP
// state locked: the address and DNS callbacks only record, the route
// callbacks change the route table (which has its own lock).
type ndpDispatcher struct{ st *Stack }

var _ ipv6.NDPDispatcher = ndpDispatcher{}

func toAddr(a tcpip.Address) netip.Addr { return netip.AddrFrom16(a.As16()) }

func toPrefix(a tcpip.AddressWithPrefix) netip.Prefix {
	return netip.PrefixFrom(toAddr(a.Address), a.PrefixLen)
}

func (d ndpDispatcher) OnDuplicateAddressDetectionResult(tcpip.NICID, tcpip.Address, stack.DADResult) {
}

func (d ndpDispatcher) OnOffLinkRouteUpdated(_ tcpip.NICID, dest tcpip.Subnet, router tcpip.Address, _ header.NDPRoutePreference) {
	st := d.st
	st.s.RemoveRoutes(func(r tcpip.Route) bool { return r.Destination == dest && r.Gateway == router })
	st.s.AddRoute(tcpip.Route{Destination: dest, Gateway: router, NIC: nicID})
	if dest.Prefix() == 0 {
		st.mu.Lock()
		st.router = toAddr(router)
		st.mu.Unlock()
	}
}

func (d ndpDispatcher) OnOffLinkRouteInvalidated(_ tcpip.NICID, dest tcpip.Subnet, router tcpip.Address) {
	st := d.st
	st.s.RemoveRoutes(func(r tcpip.Route) bool { return r.Destination == dest && r.Gateway == router })
	st.mu.Lock()
	if st.router == toAddr(router) && dest.Prefix() == 0 {
		st.router = netip.Addr{}
	}
	st.mu.Unlock()
}

func (d ndpDispatcher) OnOnLinkPrefixDiscovered(_ tcpip.NICID, prefix tcpip.Subnet) {
	d.st.s.AddRoute(tcpip.Route{Destination: prefix, NIC: nicID})
}

func (d ndpDispatcher) OnOnLinkPrefixInvalidated(_ tcpip.NICID, prefix tcpip.Subnet) {
	d.st.s.RemoveRoutes(func(r tcpip.Route) bool { return r.Destination == prefix && r.Gateway.BitLen() == 0 })
}

func (d ndpDispatcher) OnAutoGenAddress(_ tcpip.NICID, a tcpip.AddressWithPrefix) stack.AddressDispatcher {
	st := d.st
	p := toPrefix(a)
	if p.Addr().IsLinkLocalUnicast() {
		return nil
	}
	st.mu.Lock()
	if !slices.Contains(st.slaac, p) {
		st.slaac = append(st.slaac, p)
	}
	st.mu.Unlock()
	st.routedOne.Do(func() { close(st.routed) })
	return nil
}

func (d ndpDispatcher) OnAutoGenAddressDeprecated(tcpip.NICID, tcpip.AddressWithPrefix) {}

func (d ndpDispatcher) OnAutoGenAddressInvalidated(_ tcpip.NICID, a tcpip.AddressWithPrefix) {
	st := d.st
	p := toPrefix(a)
	st.mu.Lock()
	st.slaac = slices.DeleteFunc(st.slaac, func(q netip.Prefix) bool { return q == p })
	st.mu.Unlock()
}

func (d ndpDispatcher) OnRecursiveDNSServerOption(_ tcpip.NICID, addrs []tcpip.Address, life time.Duration) {
	st := d.st
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, a := range addrs {
		ip := toAddr(a)
		st.rdnss = slices.DeleteFunc(st.rdnss, func(x netip.Addr) bool { return x == ip })
		if life > 0 {
			st.rdnss = append(st.rdnss, ip)
		}
	}
}

func (d ndpDispatcher) OnDNSSearchListOption(tcpip.NICID, []string, time.Duration) {}

func (d ndpDispatcher) OnDHCPv6Configuration(tcpip.NICID, ipv6.DHCPv6ConfigurationFromNDPRA) {}
