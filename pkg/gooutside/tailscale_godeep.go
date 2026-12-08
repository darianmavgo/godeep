//go:build godeep

package gooutside

import (
	"context"
	"net/netip"
	"time"
)

// TailscaleSnapshot captures the local Tailscale daemon's self node and peers.
type TailscaleSnapshot struct {
	Running bool
	Self    TailscalePeer
	Peers   []TailscalePeer
	Updated time.Time
}

type tailscaleTracker struct{}

func newTailscaleTracker(_ bool) *tailscaleTracker { return &tailscaleTracker{} }

func (*tailscaleTracker) Snapshot(context.Context, bool) TailscaleSnapshot {
	return TailscaleSnapshot{Updated: time.Now()}
}

func (*tailscaleTracker) LookupIP(netip.Addr) (TailscalePeer, bool) {
	return TailscalePeer{}, false
}

func (*tailscaleTracker) ResolvePeer(string) (TailscalePeer, bool) {
	return TailscalePeer{}, false
}
