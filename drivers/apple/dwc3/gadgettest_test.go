package dwc3

import (
	"net/netip"
	"testing"
)

func TestPeer(t *testing.T) {
	us, them := [6]byte{2, 0x60, 0xd, 1, 2, 4}, [6]byte{2, 0x60, 0xd, 1, 2, 5}
	ip := netip.MustParseAddr("169.254.7.9")
	f := arpRequest(us, ip)
	if len(f) != 60 || [4]byte(f[28:32]) != GadgetAddr.Addr().As4() || [4]byte(f[38:42]) != ip.As4() {
		t.Fatalf("% x", f)
	}
	var p peer
	probe := arpRequest(them, ip) // from 0.0.0.0: "is this address free?"
	copy(probe[28:32], []byte{0, 0, 0, 0})
	p.saw(probe, us)
	if p.ip != ip || p.mac != them || p.replies != 0 {
		t.Fatalf("after a probe: %v %v %d", p.ip, p.mac, p.replies)
	}
	reply := arpRequest(them, GadgetAddr.Addr())
	a := ip.As4()
	copy(reply, us[:])
	reply[21] = 2
	copy(reply[28:], a[:])
	p.saw(reply, us)
	if p.ip != ip || p.replies != 1 || p.frames != 2 {
		t.Fatalf("after a reply: %v %d %d", p.ip, p.replies, p.frames)
	}
	p.saw(reply, them) // not for us
	p.saw([]byte{1}, us)
	if p.replies != 1 {
		t.Fatal("counted a reply to someone else")
	}
}
