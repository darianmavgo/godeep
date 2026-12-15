package kernel

import (
	"slices"
	"strings"
	"testing"
)

func TestHWTestAutorun(t *testing.T) {
	for _, args := range []string{"", "godeep.smp", "godeep.hwtest=", "godeep.hwtest=halt", "godeep.hwtest=Test;halt", "godeep.hwtest.id=3"} {
		if c, note := HWTestAutorun(args); c != nil || note != "" {
			t.Errorf("%q: got %v, %q; want a normal boot", args, c, note)
		}
	}
	c, note := HWTestAutorun("a godeep.hwtest=TestAIC,bad|x,TestRTKit godeep.hwtest.id=aic-3 godeep.hwtest.limit=45")
	if len(c) != 2 || !slices.Contains(c[0], "selftest TestAIC TestRTKit") {
		t.Fatalf("chains %v", c)
	}
	for _, chain := range c {
		if chain[len(chain)-1] != "reboot" {
			t.Errorf("chain %v doesn't end in reboot", chain)
		}
	}
	if c[1][0] != "sleep 45" || !strings.Contains(note, "id=aic-3 ") {
		t.Errorf("limit %q, note %q", c[1][0], note)
	}
	for in, want := range map[string]string{"": "sleep 120", "-4": "sleep 120", "x": "sleep 120", "99999": "sleep 1800"} {
		c, _ := HWTestAutorun("godeep.hwtest=TestAIC godeep.hwtest.limit=" + in)
		if c[1][0] != want {
			t.Errorf("limit %q: %q, want %q", in, c[1][0], want)
		}
	}
}
