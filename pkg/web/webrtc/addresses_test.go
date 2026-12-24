package webrtc

import (
	"encoding/json"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestHideAddress(t *testing.T) {
	named := func(a netip.Addr) string { return "<" + a.String() + ">" }
	for in, want := range map[string]string{
		"": "",
		"candidate:1 1 udp 2130706431 192.168.1.5 5000 typ host":                                            "candidate:1 1 udp 2130706431 <192.168.1.5> 5000 typ host",
		"candidate:1 1 udp 2130706431 fd00::5 5000 typ host":                                                "candidate:1 1 udp 2130706431 <fd00::5> 5000 typ host",
		"candidate:1 1 udp 2130706431 6f0c.local 5000 typ host":                                             "candidate:1 1 udp 2130706431 6f0c.local 5000 typ host",
		"candidate:2 1 udp 1694498815 203.0.113.7 6000 typ srflx raddr 192.168.1.5 rport 5000 generation 0": "candidate:2 1 udp 1694498815 203.0.113.7 6000 typ srflx raddr 0.0.0.0 rport 0 generation 0",
		"candidate:2 1 udp 1694498815 2606::7 6000 typ relay raddr fd00::5 rport 5000":                      "candidate:2 1 udp 1694498815 2606::7 6000 typ relay raddr :: rport 0",
	} {
		if got := hideAddress(in, named); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	const sdp = "v=0\r\na=candidate:1 1 udp 1 10.0.0.1 5 typ host\r\na=candidate:1 1 udp 1 x.local 5 typ host\r\na=end-of-candidates\r\n"
	if got := hideAddresses(sdp, named); got != "v=0\r\na=candidate:1 1 udp 1 <10.0.0.1> 5 typ host\r\na=candidate:1 1 udp 1 x.local 5 typ host\r\na=end-of-candidates\r\n" {
		t.Errorf("%q", got)
	}
}

// Nothing that a page gets has one of this machine's addresses in it.
func TestNoAddresses(t *testing.T) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	has := func(s string) bool {
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && strings.Contains(s, " "+n.IP.String()+" ") {
				return true
			}
		}
		return false
	}
	got := make(chan string, 64)
	m := NewManager(Callbacks{OnICECandidate: func(_ int, c string) { got <- c }})
	id, err := m.NewPeer("{}")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateDataChannel(id, "x"); err != nil {
		t.Fatal(err)
	}
	kind, sdp, err := m.CreateOffer(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetLocalDescription(id, kind, sdp); err != nil {
		t.Fatal(err)
	}
	for late := time.After(20 * time.Second); ; {
		select {
		case c := <-got:
			if c == "" {
				_, again, err := m.CreateOffer(id)
				if err != nil {
					t.Fatal(err)
				}
				if has(again) {
					t.Error("an address in the offer")
				}
				return
			}
			var s struct{ Candidate string }
			if err := json.Unmarshal([]byte(c), &s); err != nil || has(s.Candidate) || !strings.Contains(s.Candidate, ".local ") {
				t.Errorf("%v %v", c, err)
			}
		case <-late:
			t.Fatal("gathering didn't end")
		}
	}
}

// The connection gets the description back that it made.
func TestWholeDescription(t *testing.T) {
	m := NewManager(Callbacks{})
	id, err := m.NewPeer("")
	if err != nil {
		t.Fatal(err)
	}
	defer m.ClosePeer(id)
	const sdp = "v=0\r\na=candidate:1 1 udp 1 10.0.0.1 5 typ host\r\n"
	said := m.hide(id, sdp)
	if strings.Contains(said, "10.0.0.1") || !strings.Contains(said, ".local 5 typ host\r\n") || revealAll(said) != sdp || m.whole(id, said) != sdp || m.whole(id, "v=1\r\n") != "v=1\r\n" {
		t.Errorf("%q %q", said, m.whole(id, said))
	}
}
