package netstack

import (
	"net/netip"
	"testing"
)

func TestSetupCheck(t *testing.T) {
	p, a := netip.MustParsePrefix, netip.MustParseAddr
	for _, c := range []struct {
		s  Setup
		ok bool
	}{
		{Setup{}, true},
		{Setup{DNS: []netip.Addr{a("1.1.1.1")}}, true},
		{Setup{Addr: p("192.168.1.20/24"), Gateway: a("192.168.1.1")}, true},
		{Setup{Addr: p("192.168.1.20/24")}, true},
		{Setup{Addr: p("192.168.1.0/24")}, false},
		{Setup{Addr: p("192.168.1.20/32")}, false},
		{Setup{Addr: p("192.168.1.20/24"), Gateway: a("192.168.2.1")}, false},
		{Setup{Addr: p("192.168.1.20/24"), Gateway: a("192.168.1.20")}, false},
		{Setup{Gateway: a("192.168.2.1")}, false},
		{Setup{Addr: p("fe80::1/64")}, false},
		{Setup{Addr: p("127.0.0.1/8")}, false},
		{Setup{DNS: []netip.Addr{a("::1")}}, false},
	} {
		if err := c.s.Check(); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c.s, err)
		}
	}
	x := Setup{DNS: []netip.Addr{a("1.1.1.1")}}
	if !x.equal(Setup{DNS: []netip.Addr{a("1.1.1.1")}}) || x.equal(Setup{}) || x.equal(Setup{DNS: []netip.Addr{a("8.8.8.8")}}) {
		t.Error("equal")
	}
}
