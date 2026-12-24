package webrtc

import (
	"strings"
	"testing"
	"time"

	"github.com/pion/ice/v4"
)

// Where the network has no mDNS, two connections of this machine still find
// each other, and still no candidate has an address.
func TestNamesWithoutMulticast(t *testing.T) {
	open := make(chan int, 4)
	full := make(chan int, 4)
	m := NewManager(Callbacks{
		OnDataChannelOpen: func(id int) { open <- id },
		OnStateChange: func(pc int, _, _, gather, _ string) {
			if gather == "complete" {
				select {
				case full <- pc:
				default:
				}
			}
		},
	})
	m.mdns = ice.MulticastDNSModeDisabled
	defer m.Close()
	wait := func(c chan int, what string) {
		t.Helper()
		select {
		case <-c:
		case <-time.After(20 * time.Second):
			t.Fatal("no", what)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	a, err := m.NewPeer("")
	must(err)
	b, err := m.NewPeer("")
	must(err)
	_, err = m.CreateDataChannel(a, "x")
	must(err)
	// whole is pc's description with all that it gathered, as a page has it.
	whole := func(pc int) string {
		m.mu.Lock()
		defer m.mu.Unlock()
		said := hideAddresses(m.peers[pc].pc.LocalDescription().SDP, m.peers[pc].nameFor)
		if n := strings.Count(said, "a=candidate:"); n == 0 || strings.Count(said, ".local ") != n {
			t.Errorf("candidates: %s", said)
		}
		return said
	}
	kind, sdp, err := m.CreateOffer(a)
	must(err)
	must(m.SetLocalDescription(a, kind, sdp))
	wait(full, "candidates of a")
	must(m.SetRemoteDescription(b, kind, whole(a)))
	kind, sdp, err = m.CreateAnswer(b)
	must(err)
	must(m.SetLocalDescription(b, kind, sdp))
	wait(full, "candidates of b")
	must(m.SetRemoteDescription(a, kind, whole(b)))
	wait(open, "connection")
	peers := []*peerEntry{m.peers[a], m.peers[b]}
	m.Close()
	names.Lock()
	defer names.Unlock()
	for n, x := range names.of {
		if x.peer == peers[0] || x.peer == peers[1] {
			t.Errorf("%s is left after the close", n)
		}
	}
}
