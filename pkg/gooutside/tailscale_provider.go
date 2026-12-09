package gooutside

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"godeep/net/tailscale"
)

// TailscaleSnapshot captures the local Tailscale node and its peers.
type TailscaleSnapshot struct {
	Running bool
	Self    TailscalePeer
	Peers   []TailscalePeer
	Updated time.Time
}

// TailscaleProvider abstracts host tailscaled vs godeep's embedded net/tailscale Service.
type TailscaleProvider interface {
	Snapshot(ctx context.Context) TailscaleSnapshot
	UsesEmbeddedStack() bool
	WaitUp(ctx context.Context) error
	Running() bool
	Dial(ctx context.Context, network, addr string) (net.Conn, error)
	Listen(ctx context.Context, network, addr string) (net.Listener, error)
	ListenPacket(ctx context.Context, network, addr string) (net.PacketConn, error)
	Ping(ctx context.Context, target string) (time.Duration, bool, string, error)
	WhoIs(ctx context.Context, remoteAddr string) (TailscalePeer, bool)
}

type embeddedTailscaleProvider struct {
	ts *tailscale.Service
}

// NewEmbeddedTailscaleProvider adapts a godeep net/tailscale Service as a TailscaleProvider.
func NewEmbeddedTailscaleProvider(ts *tailscale.Service) TailscaleProvider {
	if ts == nil {
		return nil
	}
	return &embeddedTailscaleProvider{ts: ts}
}

func (e *embeddedTailscaleProvider) UsesEmbeddedStack() bool { return true }
func (e *embeddedTailscaleProvider) Running() bool           { return e.ts.Running() }
func (e *embeddedTailscaleProvider) WaitUp(ctx context.Context) error {
	return e.ts.WaitUp(ctx)
}
func (e *embeddedTailscaleProvider) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	return e.ts.Dial(ctx, network, addr)
}
func (e *embeddedTailscaleProvider) Listen(ctx context.Context, network, addr string) (net.Listener, error) {
	return e.ts.Listen(ctx, network, addr)
}
func (e *embeddedTailscaleProvider) ListenPacket(ctx context.Context, network, addr string) (net.PacketConn, error) {
	return e.ts.ListenPacket(ctx, network, addr)
}

func (e *embeddedTailscaleProvider) Ping(ctx context.Context, target string) (time.Duration, bool, string, error) {
	res, err := e.ts.Ping(ctx, target)
	if err != nil {
		return 0, false, "", err
	}
	return res.Latency, res.Direct, res.DERP, nil
}

func (e *embeddedTailscaleProvider) WhoIs(ctx context.Context, remoteAddr string) (TailscalePeer, bool) {
	info, err := e.ts.WhoIs(ctx, remoteAddr)
	if err != nil {
		return TailscalePeer{}, false
	}
	var ip string
	for _, p := range info.Addresses {
		a := p.Addr().Unmap()
		if a.Is4() {
			ip = a.String()
			break
		}
	}
	if ip == "" && len(info.Addresses) > 0 {
		ip = info.Addresses[0].Addr().String()
	}
	return TailscalePeer{
		HostName: info.NodeName,
		DNSName:  strings.TrimSuffix(info.DNSName, "."),
		IP:       ip,
		UserID:   info.UserID,
		SameUser: info.SameUser,
		Online:   true,
	}, true
}

func (e *embeddedTailscaleProvider) Snapshot(ctx context.Context) TailscaleSnapshot {
	if !e.ts.Running() {
		return TailscaleSnapshot{Updated: time.Now()}
	}
	st, err := e.ts.Status(ctx)
	if err != nil {
		return TailscaleSnapshot{Updated: time.Now()}
	}
	convert := func(p tailscale.Peer) TailscalePeer {
		return TailscalePeer{
			HostName: p.HostName,
			DNSName:  strings.TrimSuffix(p.DNSName, "."),
			IP:       firstTailscaleIPv4(p.IPs),
			OS:       p.OS,
			UserID:   p.UserID,
			SameUser: p.SameUser,
			Online:   p.Online,
		}
	}
	out := TailscaleSnapshot{
		Running: true,
		Self:    convert(st.Self),
		Updated: time.Now(),
	}
	for _, p := range st.Peers {
		tp := convert(p)
		if tp.IP == "" {
			continue
		}
		out.Peers = append(out.Peers, tp)
	}
	return out
}

func firstTailscaleIPv4(ips []netip.Addr) string {
	for _, a := range ips {
		a = a.Unmap()
		if a.Is4() {
			return a.String()
		}
	}
	if len(ips) > 0 {
		return ips[0].String()
	}
	return ""
}

type tailscaleTracker struct {
	disabled bool
	prov     TailscaleProvider
	mu       sync.RWMutex
	snap     TailscaleSnapshot
}

func newTailscaleTracker(disabled bool, prov TailscaleProvider) *tailscaleTracker {
	return &tailscaleTracker{disabled: disabled, prov: prov}
}

func (t *tailscaleTracker) Snapshot(ctx context.Context, force bool) TailscaleSnapshot {
	if t.disabled {
		return TailscaleSnapshot{}
	}
	t.mu.RLock()
	cached := t.snap
	t.mu.RUnlock()
	if !force && !cached.Updated.IsZero() && time.Since(cached.Updated) < 5*time.Second {
		return cached
	}
	var fresh TailscaleSnapshot
	if t.prov != nil && (t.prov.UsesEmbeddedStack() || t.prov.Running()) {
		fresh = t.prov.Snapshot(ctx)
	} else {
		fresh = queryHostTailscale(ctx)
	}
	t.mu.Lock()
	t.snap = fresh
	t.mu.Unlock()
	return fresh
}

func (t *tailscaleTracker) LookupIP(ip netip.Addr) (TailscalePeer, bool) {
	if t.disabled || !ip.IsValid() {
		return TailscalePeer{}, false
	}
	ip = ip.Unmap()
	snap := t.Snapshot(context.Background(), false)
	if !snap.Running {
		return TailscalePeer{}, false
	}
	if snap.Self.IP == ip.String() {
		return snap.Self, true
	}
	for _, p := range snap.Peers {
		if p.IP == ip.String() {
			return p, true
		}
	}
	if t.prov != nil && t.prov.Running() && isTailscaleAddr(ip) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		tp, ok := t.prov.WhoIs(ctx, ip.String())
		cancel()
		if ok {
			return tp, true
		}
	}
	return TailscalePeer{}, false
}

func (t *tailscaleTracker) ResolvePeer(name string) (TailscalePeer, bool) {
	if t.disabled {
		return TailscalePeer{}, false
	}
	want := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	if want == "" {
		return TailscalePeer{}, false
	}
	snap := t.Snapshot(context.Background(), false)
	if !snap.Running {
		return TailscalePeer{}, false
	}
	for _, p := range snap.Peers {
		dns := strings.TrimSuffix(strings.ToLower(p.DNSName), ".")
		short := strings.ToLower(p.HostName)
		firstLabel, _, _ := strings.Cut(dns, ".")
		if p.IP == want || short == want || dns == want || (firstLabel != "" && firstLabel == want) {
			return p, true
		}
	}
	return TailscalePeer{}, false
}
