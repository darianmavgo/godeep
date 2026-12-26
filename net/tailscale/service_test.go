package tailscale

import (
	"net/netip"
	"strings"
	"testing"
)

func TestConfirmTailnet(t *testing.T) {
	okStatus := Status{
		BackendState: "Running",
		TailnetName:  "darianmavgo.github",
		Self: Peer{
			HostName: "godeep-mac",
			DNSName:  "godeep-mac.tail123.ts.net.",
			IPs:      []netip.Addr{netip.MustParseAddr("100.64.0.42")},
		},
		Peers: []Peer{{HostName: "darianpc", Online: true}},
	}
	note, err := ConfirmTailnet(okStatus, "darianmavgo.github")
	if err != nil {
		t.Fatalf("expected match, got %v", err)
	}
	for _, want := range []string{"tailnet=darianmavgo.github", "state=Running", "self=godeep-mac (100.64.0.42)", "peers=1"} {
		if !strings.Contains(note, want) {
			t.Errorf("note %q missing %q", note, want)
		}
	}
	if _, err := ConfirmTailnet(okStatus, "DarianMavgo.GitHub"); err != nil {
		t.Errorf("expected case-insensitive match, got %v", err)
	}
	if _, err := ConfirmTailnet(okStatus, "other.github"); err == nil || !strings.Contains(err.Error(), "other.github") {
		t.Errorf("wrong tailnet: got %v", err)
	}
	if _, err := ConfirmTailnet(Status{BackendState: "NeedsLogin", AuthURL: "https://login.tailscale.com/a/123"}, "darianmavgo.github"); err == nil || !strings.Contains(err.Error(), "NeedsLogin") || !strings.Contains(err.Error(), "https://login.tailscale.com/a/123") {
		t.Errorf("needs login: got %v", err)
	}
	noIP := okStatus
	noIP.Self.IPs = nil
	if _, err := ConfirmTailnet(noIP, "darianmavgo.github"); err == nil || !strings.Contains(err.Error(), "no tailnet IP") {
		t.Errorf("missing IP: got %v", err)
	}
}

func TestFormatStatusTailnet(t *testing.T) {
	out := FormatStatus(Status{
		BackendState: "Running",
		TailnetName:  "darianmavgo.github",
		Self: Peer{
			HostName: "godeep-mac",
			DNSName:  "godeep-mac.tail123.ts.net.",
			IPs:      []netip.Addr{netip.MustParseAddr("100.64.0.42")},
		},
	})
	if !strings.Contains(out, "Tailnet: darianmavgo.github\n") {
		t.Fatalf("FormatStatus missing Tailnet line:\n%s", out)
	}
}
