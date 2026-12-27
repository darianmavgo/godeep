package sh

import (
	"net/netip"
	"strings"
	"testing"

	"godeep/net/tailscale"
)

func TestFormatTailscaleIfconfigState(t *testing.T) {
	v4 := netip.MustParseAddr("100.64.1.2")
	v6 := netip.MustParseAddr("fd7a:115c:a1e0::1")
	up := formatTailscaleIfconfigState(tailscale.ServiceState{
		Running:  true,
		Hostname: "godeep",
		Status: tailscale.Status{
			BackendState: "Running",
			TailnetName:  "example.ts.net",
			Self: tailscale.Peer{
				DNSName: "godeep.example.ts.net.",
				IPs:     []netip.Addr{v4, v6},
			},
			Peers: []tailscale.Peer{
				{HostName: "mac", Online: true},
				{HostName: "phone", Online: false},
			},
		},
	}, v4, v6)
	for _, want := range []string{"100.64.1.2/32", "fd7a:115c:a1e0::1/128", "tailscale, up", "dns godeep.example.ts.net", "tailnet example.ts.net", "peers 2 (1 online)"} {
		if !strings.Contains(up, want) {
			t.Errorf("up line %q missing %q", up, want)
		}
	}

	down := formatTailscaleIfconfigState(tailscale.ServiceState{
		Running:   false,
		Hostname:  "godeep",
		LastError: "not logged in",
	}, netip.Addr{}, netip.Addr{})
	for _, want := range []string{"no address", "tailscale, down", "host godeep", "err not logged in"} {
		if !strings.Contains(down, want) {
			t.Errorf("down line %q missing %q", down, want)
		}
	}
}
