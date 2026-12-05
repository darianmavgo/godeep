package bluetooth

import "testing"

func TestSnapshotCopiesConns(t *testing.T) {
	h := NewHost(Config{Name: "hci"})
	h.state = "ready"
	c := newConn(h, 7)
	c.Peer = Addr{B: [6]byte{1, 2, 3, 4, 5, 6}}
	c.battery = 40
	h.conns[c.Handle] = c
	h.bonds[c.Peer] = &Bond{Name: "Mouse", Addr: c.Peer.String()}
	s := h.Snapshot()
	if s.State != "ready" || len(s.Bonds) != 1 || s.Bonds[0] != "Mouse" {
		t.Fatalf("snap %+v", s)
	}
	if len(s.Conns) != 1 || s.Conns[0].Name != "Mouse" || s.Conns[0].Battery != 40 {
		t.Fatalf("conns %+v", s.Conns)
	}
	h.state = "later"
	if s.State != "ready" {
		t.Fatal("snapshot kept a live string")
	}
}
