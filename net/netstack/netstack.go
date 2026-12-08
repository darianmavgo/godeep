// Package netstack runs gVisor's TCP/IP stack over one Ethernet device.
//
// The device is anything that sends and receives Ethernet frames (NIC):
// virtio-net on Parallels, USB Ethernet (CDC-ECM) on the Mac. Frames
// move between the device and gVisor through a channel endpoint; two pump
// loops (RunRX, RunTX) do the copying, and the caller runs them in its own
// Proc so they are accounted and killable.
//
// The Stack is a cap.Net: Listen and Dial return ordinary net.Listener and
// net.Conn values (gVisor's gonet adapters). Nothing here touches GOOS=godeep's
// global net.SocketFunc hook, so the network stays a capability.
package netstack

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/kernel/netdev"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/link/ethernet"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv6"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/icmp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
)

// NIC is the device the stack runs on.
type NIC = netdev.NIC

// Config is a static IPv6 setup (godeep.conf, a NIC's fallback address), or
// what the stack learned from router advertisements (SLAAC address,
// default router, RDNSS name servers).
type Config struct {
	Addr    netip.Prefix // e.g. fd00::10/64; invalid: none
	Gateway netip.Addr   // default router; invalid: none
	DNS     []netip.Addr // name servers
}

const nicID = 1

// linkLocalSubnet is fe80::/64, on the link whatever else is configured.
var linkLocalSubnet = tcpip.AddressWithPrefix{Address: tcpip.AddrFrom16([16]byte{0: 0xfe, 1: 0x80}), PrefixLen: 64}.Subnet()

// Stack is a TCP/IP stack on one NIC, IPv6 only.
type Stack struct {
	nic NIC
	s   *stack.Stack
	ch  *channel.Endpoint

	mu        sync.Mutex
	cfg       Config     // the static setup (Configure, Pin)
	source    string     // "static", "link-local", ...
	pinned    bool       // a static setup that must not be replaced (Pin)
	linkLocal netip.Addr // fe80:: from the MAC
	slaac     []netip.Prefix
	router    netip.Addr
	rdnss     []netip.Addr
	routed    chan struct{} // closed at the first SLAAC address
	routedOne sync.Once

	rxFrames, txFrames, rxBytes, txBytes, rxErrors, txErrors atomic.Uint64
}

// New builds the stack: IPv6 (NDP, SLAAC, MLD), TCP, UDP, ICMPv6 echo, one
// interface with its fe80:: link-local address, plus cfg's address if it
// has one. Start RunRX and RunTX to move frames; router advertisements then
// add a global address, the default route and name servers on their own.
func New(nic NIC, cfg Config) (*Stack, error) {
	if cfg.Addr.IsValid() && !is6(cfg.Addr.Addr()) {
		return nil, errors.New("netstack: need an IPv6 address (ipv6only build)")
	}
	st := &Stack{nic: nic, routed: make(chan struct{}), source: "link-local"}
	s := stack.New(stack.Options{
		NetworkProtocols: []stack.NetworkProtocolFactory{ipv6.NewProtocolWithOptions(ipv6.Options{
			NDPConfigs:       ipv6.DefaultNDPConfigurations(),
			AutoGenLinkLocal: true,
			NDPDisp:          ndpDispatcher{st},
			MLD:              ipv6.MLDOptions{Enabled: true},
			DADConfigs:       stack.DADConfigurations{DupAddrDetectTransmits: 1, RetransmitTimer: time.Second},
		})},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol, icmp.NewProtocol6},
	})
	st.s = s
	mac := nic.MAC()
	st.linkLocal = netip.AddrFrom16(header.LinkLocalAddr(tcpip.LinkAddress(mac[:])).As16())
	ch := channel.New(256, uint32(nic.MTU()), tcpip.LinkAddress(mac[:]))
	st.ch = ch
	if err := s.CreateNIC(nicID, ethernet.NewWithNetworkMTU(ch)); err != nil {
		s.Close()
		return nil, fmt.Errorf("netstack: create NIC: %s", err)
	}
	s.AddRoute(tcpip.Route{Destination: linkLocalSubnet, NIC: nicID})
	if cfg.Addr.IsValid() {
		if err := st.Configure(cfg, "static"); err != nil {
			s.Close()
			return nil, err
		}
	}
	return st, nil
}

// is6 is a real IPv6 address: not IPv4, and not IPv4 mapped into IPv6.
func is6(a netip.Addr) bool { return a.Is6() && !a.Is4In6() }

func addr6(a netip.Addr) tcpip.Address { return tcpip.AddrFrom16(a.WithZone("").As16()) }

// Configure adds a static address, and its default router and name
// servers, beside the link-local and SLAAC ones; a previous static
// address and router are removed.
func (st *Stack) Configure(cfg Config, source string) error {
	if !is6(cfg.Addr.Addr()) {
		return errors.New("netstack: need an IPv6 address (ipv6only build)")
	}
	if cfg.Gateway.IsValid() && !is6(cfg.Gateway) {
		return errors.New("netstack: need an IPv6 gateway (ipv6only build)")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	pa := tcpip.ProtocolAddress{
		Protocol:          ipv6.ProtocolNumber,
		AddressWithPrefix: tcpip.AddressWithPrefix{Address: addr6(cfg.Addr.Addr()), PrefixLen: cfg.Addr.Bits()},
	}
	old := st.cfg
	if cfg.Addr != old.Addr {
		if old.Addr.IsValid() {
			st.s.RemoveAddress(nicID, addr6(old.Addr.Addr()))
		}
		if err := st.s.AddProtocolAddress(nicID, pa, stack.AddressProperties{}); err != nil {
			return fmt.Errorf("netstack: add address: %s", err)
		}
	}
	st.s.RemoveRoutes(func(r tcpip.Route) bool {
		return (old.Addr.IsValid() && r.Destination == oldSubnet(old.Addr) && r.Gateway.BitLen() == 0) ||
			(old.Gateway.IsValid() && r.Gateway == addr6(old.Gateway))
	})
	st.s.AddRoute(tcpip.Route{Destination: pa.AddressWithPrefix.Subnet(), NIC: nicID})
	if cfg.Gateway.IsValid() {
		st.s.AddRoute(tcpip.Route{Destination: header.IPv6EmptySubnet, Gateway: addr6(cfg.Gateway), NIC: nicID})
	}
	st.cfg, st.source = cfg, source
	return nil
}

func oldSubnet(p netip.Prefix) tcpip.Subnet {
	return tcpip.AddressWithPrefix{Address: addr6(p.Addr()), PrefixLen: p.Bits()}.Subnet()
}

// WaitRouted waits until a router advertisement has given the interface a
// routable (SLAAC) address, or ctx is done.
func (st *Stack) WaitRouted(ctx context.Context) error {
	select {
	case <-st.routed:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Pin configures cfg and keeps it as the interface's main setup.
func (st *Stack) Pin(cfg Config, source string) error {
	if err := st.Configure(cfg, source); err != nil {
		return err
	}
	st.mu.Lock()
	st.pinned = true
	st.mu.Unlock()
	return nil
}

func (st *Stack) isPinned() bool { st.mu.Lock(); defer st.mu.Unlock(); return st.pinned }

// Config is the interface's setup: the static one if there is one, else
// what router advertisements gave it, else just the link-local address.
func (st *Stack) Config() Config {
	st.mu.Lock()
	defer st.mu.Unlock()
	c := st.cfg
	if !c.Addr.IsValid() {
		c.Addr = netip.PrefixFrom(st.linkLocal, 64)
		if len(st.slaac) > 0 {
			c.Addr = st.slaac[0]
		}
	}
	if !c.Gateway.IsValid() {
		c.Gateway = st.router
	}
	if len(c.DNS) == 0 {
		c.DNS = append([]netip.Addr(nil), st.rdnss...)
	}
	return c
}

// RunRX delivers received frames to the stack until ctx is done.
func (st *Stack) RunRX(ctx context.Context) error {
	for {
		frame, err := st.nic.Recv(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if len(frame) < header.EthernetMinimumSize {
			st.rxErrors.Add(1)
			continue
		}
		st.rxFrames.Add(1)
		st.rxBytes.Add(uint64(len(frame)))
		pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(frame)})
		st.ch.InjectInbound(0, pkt) // the ethernet endpoint reads the type
		pkt.DecRef()
	}
}

// RunTX sends the stack's outgoing frames until ctx is done.
func (st *Stack) RunTX(ctx context.Context) error {
	var frame []byte
	for {
		pkt := st.ch.ReadContext(ctx)
		if pkt == nil {
			return nil // ctx done
		}
		frame = frame[:0]
		for _, s := range pkt.AsSlices() {
			frame = append(frame, s...)
		}
		pkt.DecRef()
		if err := st.nic.Send(ctx, frame); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			st.txErrors.Add(1)
			continue
		}
		st.txFrames.Add(1)
		st.txBytes.Add(uint64(len(frame)))
	}
}

// Close tears the stack down: open connections are reset.
func (st *Stack) Close() {
	st.ch.Close()
	st.s.Close()
}

// Devices is the stack's lsdev view.
func (st *Stack) Devices() []string {
	mac := st.nic.MAC()
	cfg := st.Config()
	st.mu.Lock()
	source := st.source
	if len(st.slaac) > 0 && !st.cfg.Addr.IsValid() {
		source = "slaac"
	}
	others := []string{netip.PrefixFrom(st.linkLocal, 64).String()}
	for _, p := range st.slaac {
		others = append(others, p.String())
	}
	st.mu.Unlock()
	source += ", also " + strings.Join(others, " ")
	gw, addr := "none", "no address"
	if cfg.Gateway.IsValid() {
		gw = cfg.Gateway.String()
	}
	if cfg.Addr.IsValid() {
		addr = cfg.Addr.String()
	}
	dns := "none"
	if len(cfg.DNS) > 0 {
		var ds []string
		for _, d := range cfg.DNS {
			ds = append(ds, d.String())
		}
		dns = strings.Join(ds, ",")
	}
	return []string{fmt.Sprintf("%s (%s, %s), gateway %s, dns %s, mtu %d: rx %d frames %d B (%d bad), tx %d frames %d B (%d errors)",
		addr, net.HardwareAddr(mac[:]), source, gw, dns, st.nic.MTU(),
		st.rxFrames.Load(), st.rxBytes.Load(), st.rxErrors.Load(),
		st.txFrames.Load(), st.txBytes.Load(), st.txErrors.Load())}
}

// Addr is the interface's address.
func (st *Stack) Addr() netip.Prefix { return st.Config().Addr }

func (st *Stack) fullAddr(ctx context.Context, addr string, listen bool) (tcpip.FullAddress, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return tcpip.FullAddress{}, err
	}
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return tcpip.FullAddress{}, fmt.Errorf("bad port %q", port)
	}
	fa := tcpip.FullAddress{NIC: nicID, Port: uint16(p)}
	if host == "" {
		if !listen {
			return fa, errors.New("dial: missing host")
		}
		return fa, nil
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		if listen {
			return fa, fmt.Errorf("%q: listen on an IPv6 address", host)
		}
		addrs, err := st.LookupHost(ctx, host)
		if err != nil {
			return fa, err
		}
		ip = addrs[0]
	}
	if !is6(ip) {
		if listen && ip.IsUnspecified() {
			return fa, nil // "0.0.0.0": any, which here means any IPv6 address
		}
		return fa, fmt.Errorf("%q: IPv4 address in an IPv6-only stack", host)
	}
	if !ip.IsUnspecified() {
		fa.Addr = addr6(ip)
	}
	return fa, nil
}

// Listen implements cap.Net ("tcp" or "tcp6"). The listener closes when ctx
// is done, so a blocked Accept returns and its Proc can exit.
func (st *Stack) Listen(ctx context.Context, network, addr string) (net.Listener, error) {
	if network != "tcp" && network != "tcp6" {
		return nil, fmt.Errorf("listen %s: unsupported network", network)
	}
	fa, err := st.fullAddr(ctx, addr, true)
	if err != nil {
		return nil, err
	}
	l, err := gonet.ListenTCP(st.s, fa, ipv6.ProtocolNumber)
	if err != nil {
		return nil, err
	}
	return closeOnDone(ctx, l), nil
}

// Dial implements cap.Net ("tcp", "tcp6", "udp" or "udp6": a UDP socket
// connected to addr).
func (st *Stack) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	switch network {
	case "tcp", "tcp6", "udp", "udp6":
	default:
		return nil, fmt.Errorf("dial %s: unsupported network", network)
	}
	fa, err := st.fullAddr(ctx, addr, false)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(network, "udp") {
		c, err := gonet.DialUDP(st.s, nil, &fa, ipv6.ProtocolNumber)
		if err != nil {
			return nil, err
		}
		return c, nil
	}
	return gonet.DialContextTCP(ctx, st.s, fa, ipv6.ProtocolNumber)
}

// ListenPacket implements cap.PacketNet ("udp" or "udp6"): a UDP port that
// receives from anyone. It closes when ctx is done.
func (st *Stack) ListenPacket(ctx context.Context, network, addr string) (net.PacketConn, error) {
	if network != "udp" && network != "udp6" {
		return nil, fmt.Errorf("listen %s: unsupported network", network)
	}
	fa, err := st.fullAddr(ctx, addr, true)
	if err != nil {
		return nil, err
	}
	c, err := gonet.DialUDP(st.s, &fa, nil, ipv6.ProtocolNumber)
	if err != nil {
		return nil, err
	}
	context.AfterFunc(ctx, func() { c.Close() })
	return c, nil
}

// listener closes the wrapped listener when ctx is done. The watcher is
// started with context.AfterFunc, which needs no goroutine until ctx ends.
type listener struct {
	net.Listener
	stop func() bool
}

func closeOnDone(ctx context.Context, l net.Listener) net.Listener {
	return &listener{Listener: l, stop: context.AfterFunc(ctx, func() { l.Close() })}
}

func (l *listener) Close() error {
	l.stop()
	return l.Listener.Close()
}
