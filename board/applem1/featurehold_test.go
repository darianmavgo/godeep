package applem1

import "testing"

func TestFeatureHeld(t *testing.T) {
	cases := []struct {
		args, name, onBoot string
		defaultOn          bool
		held               bool
	}{
		{"", "agx", "godeep.agx", false, true},                        // make native default
		{"godeep.smp", "agx", "godeep.agx", false, true},              // other args don't enable
		{"godeep.agx", "agx", "godeep.agx", false, false},             // opt-in
		{"godeep.agx godeep.noagx", "agx", "godeep.agx", false, true}, // no* wins
		{"godeep.noagx", "agx", "godeep.agx", false, true},
		{"godeep.dcp", "dcp", "godeep.dcp", false, false},
		{"godeep.dcp", "agx", "godeep.agx", false, true}, // one feature ≠ another
		{"godeep.pcie godeep.acio godeep.isp godeep.ane", "pcie", "godeep.pcie", false, false},
		{"", "dcp", "godeep.dcp", true, false},            // on by default, as Linux
		{"godeep.nodcp", "dcp", "godeep.dcp", true, true}, // no* still wins
		{"godeep.smp", "dcp", "godeep.dcp", true, false},  // unrelated args don't matter
	}
	for _, c := range cases {
		if g := featureHeld(c.args, c.name, c.onBoot, c.defaultOn); g != c.held {
			t.Errorf("featureHeld(%q, %q, %q) = %v, want %v", c.args, c.name, c.onBoot, g, c.held)
		}
	}
}

func TestFeatureHeldSafeMode(t *testing.T) {
	if !featureHeldSafe(safeArg, "dcp", "godeep.dcp", false, true) {
		t.Error("safe mode started dcp, on by default only in a normal boot")
	}
	if featureHeldSafe(safeArg, "pcie", "godeep.pcie", true, true) {
		t.Error("safe mode held pcie, which it needs")
	}
	if featureHeldSafe("", "dcp", "godeep.dcp", false, true) {
		t.Error("a normal boot held dcp, on by default")
	}
}
