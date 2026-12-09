//go:build !godeep

package gooutside

import (
	"context"
	"encoding/json"
	"net/netip"
	"os/exec"
	"strings"
	"time"

	"tailscale.com/client/local"
)

func queryHostTailscale(ctx context.Context) TailscaleSnapshot {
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
				IP:       firstTailscaleIPv4(st.Self.TailscaleIPs),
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
			ip4 := firstTailscaleIPv4(p.TailscaleIPs)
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
			IP:       firstTailscaleIPv4(doc.Self.TailscaleIPs),
			OS:       doc.Self.OS,
			UserID:   doc.Self.UserID,
			SameUser: true,
			Online:   doc.Self.Online,
		}
	}
	for _, p := range doc.Peer {
		ip4 := firstTailscaleIPv4(p.TailscaleIPs)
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
