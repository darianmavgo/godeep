package applem1

import "testing"

func TestFeatureHeld(t *testing.T) {
	cases := []struct {
		args, name, onBoot string
		held               bool
	}{
		{"", "agx", "godeep.agx", true},                         // make native default
		{"godeep.smp", "agx", "godeep.agx", true},                // other args don't enable
		{"godeep.agx", "agx", "godeep.agx", false},               // opt-in
		{"godeep.agx godeep.noagx", "agx", "godeep.agx", true},   // no* wins
		{"godeep.noagx", "agx", "godeep.agx", true},
		{"godeep.dcp", "dcp", "godeep.dcp", false},
		{"godeep.dcp", "agx", "godeep.agx", true}, // one feature ≠ another
		{"godeep.pcie godeep.acio godeep.isp godeep.ane", "pcie", "godeep.pcie", false},
	}
	for _, c := range cases {
		if g := featureHeld(c.args, c.name, c.onBoot); g != c.held {
			t.Errorf("featureHeld(%q, %q, %q) = %v, want %v", c.args, c.name, c.onBoot, g, c.held)
		}
	}
}
