package tailscale

import (
	"errors"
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

func TestExtractAuthURL(t *testing.T) {
	cases := []struct {
		msg  string
		want string
	}{
		{"To authenticate, visit: https://login.tailscale.com/a/12345abc.", "https://login.tailscale.com/a/12345abc"},
		{"AuthURL: https://login.tailscale.com/a/xyz)", "https://login.tailscale.com/a/xyz"},
		{"Please visit: http://headscale.local/register/token,", "http://headscale.local/register/token"},
		{"To start this tsnet server, restart with TS_AUTHKEY set, or go to: https://headscale.example/a/1", "https://headscale.example/a/1"},
		{"connected to https://example.com unrelated log", ""},
		{"ordinary status line", ""},
	}
	for _, tc := range cases {
		if got := ExtractAuthURL(tc.msg); got != tc.want {
			t.Errorf("ExtractAuthURL(%q) = %q, want %q", tc.msg, got, tc.want)
		}
	}
}

func TestServiceSnapshotDownLogout(t *testing.T) {
	svc := NewService(nil, nil)
	snap := svc.Snapshot()
	if snap.Running || snap.Starting || snap.AuthURL != "" {
		t.Fatalf("unexpected initial snapshot: %+v", snap)
	}
	if err := svc.Down(); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("Down when stopped = %v, want ErrNotRunning", err)
	}

	st := newVFSStore(nil)
	if err := st.Write("profile", []byte("secret")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if !st.HasSavedState() {
		t.Fatal("expected saved state after Write")
	}
	if got, err := st.Read("profile"); err != nil || string(got) != "secret" {
		t.Fatalf("Read = %q, %v", got, err)
	}
	if err := st.ClearState(); err != nil {
		t.Fatalf("ClearState: %v", err)
	}
	if st.HasSavedState() {
		t.Fatal("expected no saved state after ClearState")
	}
	if _, err := st.Read("profile"); !errors.Is(err, ErrStateNotFound) {
		t.Fatalf("Read after ClearState = %v, want ErrStateNotFound", err)
	}

	// Logout on stopped service clears state without returning ErrNotRunning.
	if err := svc.Logout(); err != nil {
		t.Fatalf("Logout when stopped: %v", err)
	}
}
