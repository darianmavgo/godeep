// Package hostnet is cap.Net for the hosted build: the host's own sockets,
// IPv6 only (the ipv6only branch): tcp6/udp6 sockets, AAAA lookups, and an
// IPv4 address anywhere is an error.
//
// TCP listens, and UDP listens that do not name an explicit unicast host,
// are confined to the loopback interface (::1). Privileged ports (below
// 1024) move up by PortOffset, so godeep's sshd on ":22" listens on
// [::1]:2222: the default local SSH port for hosted godeep. An explicit
// unicast UDP host is bound as given, so GoOutside can listen on a tailnet
// address.
package hostnet

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"

	"godeep/kernel/cap"
)

// PortOffset is added to ports below 1024.
const PortOffset = 2200

// Net is the host network.
type Net struct{}

// HostAddr is where Listen(addr) really listens.
func HostAddr(addr string) (string, error) {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 0 || p > 65535 {
		return "", fmt.Errorf("bad port %q", port)
	}
	if p > 0 && p < 1024 {
		p += PortOffset
	}
	return net.JoinHostPort("::1", strconv.Itoa(p)), nil
}

// ErrIPv4 is returned for an IPv4 address or network in the IPv6-only build.
var ErrIPv4 = errors.New("IPv4 is off (ipv6only build)")

// net6 maps "tcp"/"udp" to their IPv6-only networks; IPv4 networks fail.
func net6(network string) (string, error) {
	switch network {
	case "tcp", "tcp6":
		return "tcp6", nil
	case "udp", "udp6":
		return "udp6", nil
	case "tcp4", "udp4":
		return "", fmt.Errorf("%s: %w", network, ErrIPv4)
	}
	return "", fmt.Errorf("unsupported network %q", network)
}

// check6 refuses an IPv4 literal host ("0.0.0.0" counts as the wildcard).
func check6(host string) error {
	if a, err := netip.ParseAddr(host); err == nil && (a.Is4() || a.Is4In6()) && !a.IsUnspecified() {
		return fmt.Errorf("%s: %w", host, ErrIPv4)
	}
	return nil
}

// Listen listens on the loopback interface; the listener closes when ctx is
// done.
func (Net) Listen(ctx context.Context, network, addr string) (net.Listener, error) {
	network, err := net6(network)
	if err != nil {
		return nil, err
	}
	if h, _, err := net.SplitHostPort(addr); err == nil {
		if err := check6(h); err != nil {
			return nil, err
		}
	}
	a, err := HostAddr(addr)
	if err != nil {
		return nil, err
	}
	l, err := (&net.ListenConfig{}).Listen(ctx, network, a)
	if err != nil {
		return nil, wrapListenErr(err)
	}
	stop := context.AfterFunc(ctx, func() { l.Close() })
	return &listener{l, stop}, nil
}

// ListenPacket opens a UDP port. An explicit unicast host is bound as given
// (a tailnet address stays on that address). Any other fixed port is confined
// to loopback, and ports below 1024 move up by PortOffset. An ephemeral
// wildcard (":0", "0.0.0.0:0", "[::]:0") binds all interfaces so an outbound
// QUIC client such as `target` can reach USB-C (fe80::15:15) or the LAN.
func (Net) ListenPacket(ctx context.Context, network, addr string) (net.PacketConn, error) {
	network, err := net6(network)
	if err != nil {
		return nil, err
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if err := check6(host); err != nil {
		return nil, err
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 0 || p > 65535 {
		return nil, fmt.Errorf("bad port %q", port)
	}
	if p > 0 && p < 1024 {
		p += PortOffset
	}
	bindHost := "::1"
	switch {
	case explicitUnicast(host):
		bindHost = host
	case p == 0 && (host == "" || host == "0.0.0.0" || host == "::"):
		bindHost = "::"
	}
	c, err := (&net.ListenConfig{}).ListenPacket(ctx, network, net.JoinHostPort(bindHost, strconv.Itoa(p)))
	if err != nil {
		return nil, wrapListenErr(err)
	}
	context.AfterFunc(ctx, func() { c.Close() })
	return c, nil
}

// explicitUnicast reports whether host is one address, not a wildcard.
func explicitUnicast(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && !ip.IsUnspecified()
}

func (Net) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	network, err := net6(network)
	if err != nil {
		return nil, err
	}
	if h, _, err := net.SplitHostPort(addr); err == nil {
		if err := check6(h); err != nil {
			return nil, err
		}
	}
	return (&net.Dialer{}).DialContext(ctx, network, addr)
}

// LookupHost resolves AAAA records with the host's resolver.
func (Net) LookupHost(ctx context.Context, name string) ([]netip.Addr, error) {
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip6", name)
	return ips, err
}

// Devices is the lsdev/ifconfig view.
func (Net) Devices() []string {
	return []string{fmt.Sprintf("host network, IPv6 only: listens on ::1, ports below 1024 + %d", PortOffset)}
}

type listener struct {
	net.Listener
	stop func() bool
}

func (l *listener) Close() error { l.stop(); return l.Listener.Close() }

type addrInUseError struct{ err error }

func (e addrInUseError) Error() string   { return e.err.Error() }
func (e addrInUseError) Unwrap() []error { return []error{cap.ErrAddrInUse, e.err} }

func wrapListenErr(err error) error {
	if err != nil && isAddrInUse(err) {
		return addrInUseError{err: err}
	}
	return err
}
