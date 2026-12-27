package usb4

import "testing"

func TestRouteHelpers(t *testing.T) {
	var root Route
	if root.Depth() != 0 || root.String() != "0" {
		t.Fatalf("root depth=%d str=%q", root.Depth(), root.String())
	}
	c1 := root.Child(3)
	if c1.Depth() != 1 || c1 != 0x03 || c1.String() != "3" {
		t.Fatalf("c1=%#x depth=%d str=%q", c1, c1.Depth(), c1.String())
	}
	c2 := c1.Child(5)
	if c2.Depth() != 2 || c2 != 0x0503 {
		t.Fatalf("c2=%#x depth=%d", c2, c2.Depth())
	}
	p, port := c2.Parent()
	if p != c1 || port != 5 {
		t.Fatalf("c2.Parent()=(%#x, %d), want (%#x, 5)", p, port, c1)
	}
	p, port = c1.Parent()
	if p != 0 || port != 3 {
		t.Fatalf("c1.Parent()=(%#x, %d), want (0, 3)", p, port)
	}
}

func TestPathEntryRoundTrip(t *testing.T) {
	in := PathEntry{
		OutPort:                7,
		NextHop:                11,
		Valid:                  true,
		Priority:               3,
		Weight:                 5,
		IngressSharedBuffering: true,
		EgressFlowControl:      true,
		EgressSharedBuffering:  false,
		Credits:                16,
	}
	w := in.Encode()
	got := DecodePathEntry(w[0], w[1])
	if got != in {
		t.Fatalf("round-trip mismatch:\ngot  %+v\nwant %+v", got, in)
	}
}

func TestCMHopAllocationAndDPStatus(t *testing.T) {
	cm := NewCM(nil)
	h1, err := cm.AllocHop(0, 3)
	if err != nil || h1 != FirstHopID {
		t.Fatalf("first hop=%d err=%v", h1, err)
	}
	h2, err := cm.AllocHop(0, 3)
	if err != nil || h2 != FirstHopID+1 {
		t.Fatalf("second hop=%d err=%v", h2, err)
	}
	cm.FreeHop(0, 3, h1)
	h3, err := cm.AllocHop(0, 3)
	if err != nil || h3 != FirstHopID {
		t.Fatalf("reused hop=%d err=%v", h3, err)
	}

	if conn, _, _ := DPStatus(0); conn {
		t.Fatal("DPStatus(0) must be disconnected")
	}
	ds := uint32(dsDataConnection | dsDPConnection | dsDPHPD | (1 << dsDPPinAssignShift))
	conn, hpd, pin := DPStatus(ds)
	if !conn || !hpd || pin != 1 {
		t.Fatalf("DPStatus = (%v, %v, %d), want (true, true, 1)", conn, hpd, pin)
	}
}
