// Package hostnet is cap.Net for the hosted build: the host's own sockets.
//
// TCP listens, and UDP listens that do not name an explicit unicast host,
// are confined to the loopback interface. Privileged ports (below 1024)
// move up by PortOffset, so godeep's sshd on ":22" listens on
// 127.0.0.1:2222: the default local SSH port for hosted godeep. An explicit
// unicast UDP host is bound as given, so GoOutside can listen on a tailnet
// address.
package hostnet

import (
	"context"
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
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(p)), nil
}

// Listen listens on the loopback interface; the listener closes when ctx is
// done.
func (Net) Listen(ctx context.Context, network, addr string) (net.Listener, error) {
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
// QUIC client such as `target` can reach USB-C (169.254.15.15) or the LAN.
func (Net) ListenPacket(ctx context.Context, network, addr string) (net.PacketConn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 0 || p > 65535 {
		return nil, fmt.Errorf("bad port %q", port)
	}
	if p > 0 && p < 1024 {
		p += PortOffset
	}
	bindHost := "127.0.0.1"
	switch {
	case explicitUnicast(host):
		bindHost = host
	case p == 0 && (host == "" || host == "0.0.0.0" || host == "::"):
		bindHost = host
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
	return (&net.Dialer{}).DialContext(ctx, network, addr)
}

// LookupHost resolves with the host's resolver.
func (Net) LookupHost(ctx context.Context, name string) ([]netip.Addr, error) {
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", name)
	return ips, err
}

// Devices is the lsdev/ifconfig view.
func (Net) Devices() []string {
	return []string{fmt.Sprintf("host network: listens on 127.0.0.1, ports below 1024 + %d", PortOffset)}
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
