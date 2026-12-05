package applem1

import (
	"strings"
	"testing"
)

func TestSMPPolicy(t *testing.T) {
	died := "smp: start\nsmp: releasing\nsmp: core 0x10100 release at 0x8000\nsmp: core 0x10100 step 2 (MMU on)\n"
	ok := died + "smp: GOMAXPROCS 10\nsmp: stable\n"
	for _, c := range []struct {
		args, prev string
		start      bool
		limit      int
		why        string
	}{
		{"", "", false, 0, "off by default"},
		{"", ok, false, 0, "off by default"},
		{"", died, false, 0, "previous boot died in SMP (last: smp: core 0x10100 step 2 (MMU on))"},
		{"godeep.smp", died, true, 0, ""},
		{"godeep.smp=2", died, true, 2, ""},
		{"godeep.smp=1", "", false, 1, ""},
		{"godeep.smp=x", "", false, 0, "bad godeep.smp=x"},
		{"godeep.nosmp", "", false, 0, "godeep.nosmp"},
		{"godeep.nosmp godeep.smp", "", false, 0, "godeep.nosmp"},
		{"godeep.smp.hold", died, true, 0, ""},
		{"godeep.smp.hold godeep.smp=2", "", true, 2, ""},
		{"godeep.nosmp godeep.smp.hold", "", false, 0, "godeep.nosmp"},
		{"", "smp: start\nsmp: 1 of 10 cores\n", false, 0, "off by default"}, // a one-core boot released nothing
	} {
		start, limit, why := smpPolicy(c.args, c.prev)
		if start != c.start || limit != c.limit || !strings.Contains(why, c.why) || (c.why == "" && why != "") {
			t.Errorf("smpPolicy(%q, %q) = %v %d %q; want %v %d ~%q", c.args, c.prev, start, limit, why, c.start, c.limit, c.why)
		}
	}
}

func TestSMPStepName(t *testing.T) {
	if smpStepName(2) != "MMU on" || smpStepName(9) != "step 9" {
		t.Error(smpStepName(2), smpStepName(9))
	}
}
