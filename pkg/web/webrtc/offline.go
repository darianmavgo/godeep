package webrtc

import (
	"errors"
	"net"

	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"
)

// SetOffline has connections go nowhere while off says so, which the developer tools want:
// new ones find no address to be reached at, and what those that are there send and get is
// lost (P2PSocketManager and ThrottlingP2PNetworkInterceptor in Chromium).
func (m *Manager) SetOffline(off func() bool) { m.offline = off }

// network is what the sockets of a peer connection come from; nil for pion's own.
func (m *Manager) network() transport.Net {
	if m.offline == nil {
		return nil
	}
	n, err := stdnet.NewNet()
	if err != nil {
		return nil // pion says that itself
	}
	return &cutNet{n, m.offline}
}

var errOffline = errors.New("webrtc: offline")

const mdnsPort = 5353

type cutNet struct {
	*stdnet.Net
	off func() bool
}

// Interfaces are those of now: pion looks for new ones only with a Net of its own.
func (n *cutNet) Interfaces() ([]*transport.Interface, error) {
	_ = n.UpdateInterfaces()
	return n.Net.Interfaces()
}

func (n *cutNet) ListenPacket(network, address string) (net.PacketConn, error) {
	if n.off() {
		return nil, errOffline
	}
	c, err := n.Net.ListenPacket(network, address)
	if u, ok := c.(*net.UDPConn); ok && err == nil {
		return &cutConn{u, n.off}, nil
	}
	return c, err
}

func (n *cutNet) ListenUDP(network string, at *net.UDPAddr) (transport.UDPConn, error) {
	if n.off() {
		return nil, errOffline
	}
	c, err := n.Net.ListenUDP(network, at)
	if u, ok := c.(*net.UDPConn); ok && err == nil && (at == nil || at.Port != mdnsPort) {
		return &cutConn{u, n.off}, nil
	}
	return c, err
}

func (n *cutNet) Dial(network, address string) (net.Conn, error) {
	if n.off() {
		return nil, errOffline
	}
	return n.Net.Dial(network, address)
}

func (n *cutNet) DialUDP(network string, from, to *net.UDPAddr) (transport.UDPConn, error) {
	if n.off() {
		return nil, errOffline
	}
	c, err := n.Net.DialUDP(network, from, to)
	if u, ok := c.(*net.UDPConn); ok && err == nil {
		return &cutConn{u, n.off}, nil
	}
	return c, err
}

func (n *cutNet) DialTCP(network string, from, to *net.TCPAddr) (transport.TCPConn, error) {
	if n.off() {
		return nil, errOffline
	}
	return n.Net.DialTCP(network, from, to)
}

// ResolveUDPAddr asks for no name while offline.
func (n *cutNet) ResolveUDPAddr(network, address string) (*net.UDPAddr, error) {
	if n.asks(address) {
		return nil, errOffline
	}
	return n.Net.ResolveUDPAddr(network, address)
}

func (n *cutNet) ResolveTCPAddr(network, address string) (*net.TCPAddr, error) {
	if n.asks(address) {
		return nil, errOffline
	}
	return n.Net.ResolveTCPAddr(network, address)
}

func (n *cutNet) asks(address string) bool {
	host, _, err := net.SplitHostPort(address)
	return n.off() && err == nil && host != "" && net.ParseIP(host) == nil
}

// cutConn is a socket whose packets are lost while off says so. Who sends hears nothing of it.
type cutConn struct {
	*net.UDPConn
	off func() bool
}

func (c *cutConn) Read(b []byte) (int, error) {
	for {
		if n, err := c.UDPConn.Read(b); err != nil || !c.off() {
			return n, err
		}
	}
}

func (c *cutConn) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		if n, from, err := c.UDPConn.ReadFrom(b); err != nil || !c.off() {
			return n, from, err
		}
	}
}

func (c *cutConn) ReadFromUDP(b []byte) (int, *net.UDPAddr, error) {
	for {
		if n, from, err := c.UDPConn.ReadFromUDP(b); err != nil || !c.off() {
			return n, from, err
		}
	}
}

func (c *cutConn) Write(b []byte) (int, error) {
	if c.off() {
		return len(b), nil
	}
	return c.UDPConn.Write(b)
}

func (c *cutConn) WriteTo(b []byte, to net.Addr) (int, error) {
	if c.off() {
		return len(b), nil
	}
	return c.UDPConn.WriteTo(b, to)
}

func (c *cutConn) WriteToUDP(b []byte, to *net.UDPAddr) (int, error) {
	if c.off() {
		return len(b), nil
	}
	return c.UDPConn.WriteToUDP(b, to)
}
