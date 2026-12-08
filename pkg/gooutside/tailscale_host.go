//go:build !godeep

package gooutside

import (
	"context"
	"encoding/json"
	"net/netip"
	"os/exec"
	"strings"
	"sync"
	"time"

	"tailscale.com/client/local"
)

// TailscaleSnapshot captures the local Tailscale daemon's self node and peers.
type TailscaleSnapshot struct {
	Running bool
	Self    TailscalePeer
	Peers   []TailscalePeer
	Updated time.Time
}

type tailscaleTracker struct {
	disabled bool
	mu       sync.RWMutex
	snap     TailscaleSnapshot
}

func newTailscaleTracker(disabled bool) *tailscaleTracker {
	return &tailscaleTracker{disabled: disabled}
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
	fresh := queryTailscale(ctx)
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

func queryTailscale(ctx context.Context) TailscaleSnapshot {
	qctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	var lc local.Client
	if st, err := lc.Status(qctx); err == nil && st != nil {
		out := TailscaleSnapshot{
			Running: st.BackendState == "Running",
			Updated: time.Now(),
		}
		if st.Self != nil {
			out.Self = TailscalePeer{
				NodeID:   string(st.Self.ID),
				HostName: st.Self.HostName,
				DNSName:  strings.TrimSuffix(st.Self.DNSName, "."),
				IP:       firstIPv4(st.Self.TailscaleIPs),
				OS:       st.Self.OS,
				UserID:   int64(st.Self.UserID),
				SameUser: true,
				Online:   st.Self.Online,
			}
		}
		for _, p := range st.Peer {
			if p == nil {
				continue
			}
			ip4 := firstIPv4(p.TailscaleIPs)
			if ip4 == "" {
				continue
			}
			out.Peers = append(out.Peers, TailscalePeer{
				NodeID:   string(p.ID),
				HostName: p.HostName,
				DNSName:  strings.TrimSuffix(p.DNSName, "."),
				IP:       ip4,
				OS:       p.OS,
				UserID:   int64(p.UserID),
				SameUser: out.Self.UserID != 0 && int64(p.UserID) == out.Self.UserID,
				Online:   p.Online,
			})
		}
		return out
	}

	// Fallback to the tailscale CLI (handles non-admin Windows pipe permissions cleanly).
	if _, err := exec.LookPath("tailscale"); err != nil {
		return TailscaleSnapshot{Updated: time.Now()}
	}
	raw, err := exec.CommandContext(qctx, "tailscale", "status", "--json").Output()
	if err != nil {
		return TailscaleSnapshot{Updated: time.Now()}
	}
	var doc struct {
		BackendState string `json:"BackendState"`
		Self         *struct {
			ID           string       `json:"ID"`
			HostName     string       `json:"HostName"`
			DNSName      string       `json:"DNSName"`
			OS           string       `json:"OS"`
			UserID       int64        `json:"UserID"`
			TailscaleIPs []netip.Addr `json:"TailscaleIPs"`
			Online       bool         `json:"Online"`
		} `json:"Self"`
		Peer map[string]struct {
			ID           string       `json:"ID"`
			HostName     string       `json:"HostName"`
			DNSName      string       `json:"DNSName"`
			OS           string       `json:"OS"`
			UserID       int64        `json:"UserID"`
			TailscaleIPs []netip.Addr `json:"TailscaleIPs"`
			Online       bool         `json:"Online"`
		} `json:"Peer"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return TailscaleSnapshot{Updated: time.Now()}
	}
	out := TailscaleSnapshot{
		Running: doc.BackendState == "Running",
		Updated: time.Now(),
	}
	if doc.Self != nil {
		out.Self = TailscalePeer{
			NodeID:   doc.Self.ID,
			HostName: doc.Self.HostName,
			DNSName:  strings.TrimSuffix(doc.Self.DNSName, "."),
			IP:       firstIPv4(doc.Self.TailscaleIPs),
			OS:       doc.Self.OS,
			UserID:   doc.Self.UserID,
			SameUser: true,
			Online:   doc.Self.Online,
		}
	}
	for _, p := range doc.Peer {
		ip4 := firstIPv4(p.TailscaleIPs)
		if ip4 == "" {
			continue
		}
		out.Peers = append(out.Peers, TailscalePeer{
			NodeID:   p.ID,
			HostName: p.HostName,
			DNSName:  strings.TrimSuffix(p.DNSName, "."),
			IP:       ip4,
			OS:       p.OS,
			UserID:   p.UserID,
			SameUser: out.Self.UserID != 0 && p.UserID == out.Self.UserID,
			Online:   p.Online,
		})
	}
	return out
}

func firstIPv4(ips []netip.Addr) string {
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
