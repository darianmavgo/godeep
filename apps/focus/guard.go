package focus

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"

	"godeep/kernel/cap"
)

// ErrBlocked is returned for a dial, lookup, or ping of a blocked site.
var ErrBlocked = errors.New("blocked by focus")

// Guard is a cap.Net that refuses blocked sites and forwards everything else.
// A failure to read the policy allows the dial: the hosts file, when the
// hosted build could write it, is the copy that does not depend on this read.
type Guard struct {
	base cap.Net
	load func(context.Context) (Policy, error)
}

// Wrap returns base, refusing hosts the policy blocks. A nil base or a nil
// load is returned unchanged (nil load means there is nothing to ask).
func Wrap(base cap.Net, load func(context.Context) (Policy, error)) cap.Net {
	if base == nil || load == nil {
		return base
	}
	return &Guard{base: base, load: load}
}

// Unwrap is the network underneath, for ifconfig and cap.Underlying.
func (g *Guard) Unwrap() cap.Net { return g.base }

func (g *Guard) refuse(ctx context.Context, host string) error {
	if g.load == nil || host == "" {
		return nil
	}
	p, err := g.load(ctx)
	if err != nil || !p.Blocks(host) {
		return nil
	}
	return fmt.Errorf("%s: %w until %s", host, ErrBlocked, p.End.Local().Format("2006-01-02 15:04"))
}

func (g *Guard) Listen(ctx context.Context, network, addr string) (net.Listener, error) {
	return g.base.Listen(ctx, network, addr)
}

func (g *Guard) ListenPacket(ctx context.Context, network, addr string) (net.PacketConn, error) {
	return cap.ListenPacket(ctx, g.base, network, addr)
}

func (g *Guard) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if err := g.refuse(ctx, hostOf(addr)); err != nil {
		return nil, err
	}
	return g.base.Dial(ctx, network, addr)
}

func (g *Guard) LookupHost(ctx context.Context, name string) ([]netip.Addr, error) {
	if err := g.refuse(ctx, name); err != nil {
		return nil, err
	}
	n, err := cap.Ready(ctx, g.base)
	if err != nil {
		return nil, err
	}
	res, ok := n.(cap.Resolver)
	if !ok {
		return nil, errors.New("this network doesn't resolve names")
	}
	return res.LookupHost(ctx, name)
}

func (g *Guard) Ping(ctx context.Context, host string, seq uint16, size int) (netip.Addr, time.Duration, error) {
	if err := g.refuse(ctx, host); err != nil {
		return netip.Addr{}, 0, err
	}
	n, err := cap.Ready(ctx, g.base)
	if err != nil {
		return netip.Addr{}, 0, err
	}
	p, ok := n.(cap.Pinger)
	if !ok {
		return netip.Addr{}, 0, errors.New("this network can't ping")
	}
	return p.Ping(ctx, host, seq, size)
}

func hostOf(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}
