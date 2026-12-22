package applem1

import (
	"strings"
	"testing"
)

func TestIRQPolicy(t *testing.T) {
	died := "smp: stable\naic: exceptions on\n"
	for _, c := range []struct {
		args, prev string
		on         bool
		why        string
	}{
		{"", "", true, ""},
		{"", died + "aic: stable\n", true, ""},
		{"", died, false, "previous boot died"},
		{"godeep.aicirq", died, true, ""},
		{"godeep.aicpoll", "", false, "godeep.aicpoll"},
		{"godeep.aicpoll godeep.aicirq", "", false, "godeep.aicpoll"},
	} {
		on, why := irqPolicy(c.args, c.prev)
		if on != c.on || !strings.Contains(why, c.why) || (c.why == "") != (why == "") {
			t.Errorf("irqPolicy(%q, %q) = %v %q; want %v ~%q", c.args, c.prev, on, why, c.on, c.why)
		}
	}
}

func TestIPITarget(t *testing.T) {
	for _, c := range []struct {
		from, to, v uint64
		local       bool
	}{
		{0x0, 0x1, 1, true},
		{0x10100, 0x10103, 3, true},
		{0x0, 0x10102, 0x10002, false},
		{0x10100, 0x10201, 0x20001, false},
		{0x10203, 0x0, 0, false},
	} {
		if v, local := ipiTarget(c.from, c.to); v != c.v || local != c.local {
			t.Errorf("ipiTarget(%#x, %#x) = %#x %v; want %#x %v", c.from, c.to, v, local, c.v, c.local)
		}
	}
}
