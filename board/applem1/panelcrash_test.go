package applem1

import "testing"

func TestPanelCrash(t *testing.T) {
	for m, want := range map[string]bool{
		"pcc firmware: mprintf_pcc2d_ltm.c:370 isr_inbox0_not_empty() --": true,
		"pcc firmware.......":      false, // half written
		"":                         false,
		"pcc firmware: other.c:12": false,
	} {
		if isPanelCrash(m) != want {
			t.Errorf("%q: %v", m, !want)
		}
	}
	for args, off := range map[string]bool{
		"":                           false,
		"godeep.verbose":             false,
		"godeep.noselfrestart":       true,
		"godeep.verbose godeep.safe": true,
		"godeep.hwtest=TestDCP":      true,
		"godeep.selftest":            true,
	} {
		if got := selfRestartOff(args); (got != "") != off {
			t.Errorf("%q: %q", args, got)
		}
	}
}
