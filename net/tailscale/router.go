package tailscale

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"time"

	"godeep/kernel/cap"
)

// Router wraps a base cap.Net and transparently routes Tailscale traffic
// (100.64.0.0/10, fd7a:115c:a1e0::/48, *.ts.net, and known MagicDNS peers)
// through Service when Tailscale is up. All other traffic goes to Base.
type Router struct {
	Base cap.Net
	TS   *Service
}

// NewRouter returns a cap.Net that routes tailnet traffic through ts and
// everything else through base.
func NewRouter(base cap.Net, ts *Service) *Router {
	return &Router{Base: base, TS: ts}
}

// Unwrap returns the underlying base network (for cap.Underlying / ifconfig).
func (r *Router) Unwrap() cap.Net { return r.Base }

func (r *Router) Listen(ctx context.Context, network, addr string) (net.Listener, error) {
	if r.Base == nil {
		return nil, cap.ErrNoNetwork
	}
	return r.Base.Listen(ctx, network, addr)
}

func (r *Router) ListenPacket(ctx context.Context, network, addr string) (net.PacketConn, error) {
	if r.Base == nil {
		return nil, cap.ErrNoNetwork
	}
	return cap.ListenPacket(ctx, r.Base, network, addr)
}

func (r *Router) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if r.TS != nil && r.TS.Running() {
		host, _, err := net.SplitHostPort(addr)
		if err == nil && r.TS.IsTailnetHost(host) {
			return r.TS.Dial(ctx, network, addr)
		}
	}
	if r.Base == nil {
		return nil, cap.ErrNoNetwork
	}
	return r.Base.Dial(ctx, network, addr)
}

func (r *Router) LookupHost(ctx context.Context, name string) ([]netip.Addr, error) {
	if r.TS != nil && r.TS.Running() && r.TS.IsTailnetHost(name) {
		if ip, err := netip.ParseAddr(name); err == nil {
			return []netip.Addr{ip}, nil
		}
		if ip, ok := r.TS.LookupPeer(name); ok {
			return []netip.Addr{ip}, nil
		}
		// Refresh status once in case a new peer joined.
		if _, err := r.TS.Status(ctx); err == nil {
			if ip, ok := r.TS.LookupPeer(name); ok {
				return []netip.Addr{ip}, nil
			}
		}
	}
	if r.Base == nil {
		return nil, cap.ErrNoNetwork
	}
	n, err := cap.Ready(ctx, r.Base)
	if err != nil {
		return nil, err
	}
	res, ok := n.(cap.Resolver)
	if !ok {
		return nil, errors.New("this network doesn't resolve names")
	}
	return res.LookupHost(ctx, name)
}

func (r *Router) Ping(ctx context.Context, host string, seq uint16, size int) (netip.Addr, time.Duration, error) {
	if r.TS != nil && r.TS.Running() && r.TS.IsTailnetHost(host) {
		res, err := r.TS.Ping(ctx, host)
		if err != nil {
			return netip.Addr{}, 0, err
		}
		return res.IP, res.Latency, nil
	}
	if r.Base == nil {
		return netip.Addr{}, 0, cap.ErrNoNetwork
	}
	n, err := cap.Ready(ctx, r.Base)
	if err != nil {
		return netip.Addr{}, 0, err
	}
	p, ok := n.(cap.Pinger)
	if !ok {
		return netip.Addr{}, 0, errors.New("this network can't ping")
	}
	return p.Ping(ctx, host, seq, size)
}
