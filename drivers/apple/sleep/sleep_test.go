package sleep

import (
	"context"
	"os"
	"testing"

	"godeep/kernel/fdt"
)

func TestSequencesAndWakeMask(t *testing.T) {
	pll := PLLOffSequence()
	if len(pll) != 3 || pll[0].Value != 3<<3 || pll[1].Value != PLLOffOK || pll[2].Value != 0 {
		t.Fatalf("unexpected PLL off sequence: %+v", pll)
	}
	park, off := CLKGENParkSequence()
	if len(park) != 5 || len(off) != 4 {
		t.Fatalf("unexpected CLKGEN sequence lens: park=%d off=%d", len(park), len(off))
	}
	if enter := DCSStepSequence(true); len(enter) != 2 || enter[0] != 7 || enter[1] != 5 {
		t.Fatalf("DCS enter=%v", enter)
	}
	if exit := DCSStepSequence(false); len(exit) != 2 || exit[0] != 5 || exit[1] != 7 {
		t.Fatalf("DCS exit=%v", exit)
	}
	mask := WakeMaskFromSources([]int{-1, 0, 31, 32, 204, 205, 999})
	if mask[0] != (1|1<<31) || mask[1] != 1 || mask[6] != (1<<12) {
		t.Fatalf("wake mask = %#x", mask)
	}
}

func TestConfigFromFDTThisMacAndSafetyRefusal(t *testing.T) {
	b, err := os.ReadFile("../acio/testdata/j316s-linux.dtb")
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ConfigFromFDT(root, false)
	if err != nil {
		t.Fatal(err)
	}
	if c.PMGR == 0 || c.PMGREast == 0 || c.PMGRMini == 0 || c.WDT == 0 || c.AIC == 0 || c.SMC == 0 {
		t.Fatalf("missing core sleep blocks: %+v", c)
	}
	if c.MCC == 0 {
		foundMCCMissing := false
		for _, m := range c.Missing {
			if m == "mcc" {
				foundMCCMissing = true
			}
		}
		if !foundMCCMissing {
			t.Fatalf("MCC=0 not reported in Missing: %+v", c.Missing)
		}
	}
	for i, acc := range c.ACCs {
		if acc == 0 {
			t.Fatalf("acc%d not found in j316s DTB", i)
		}
	}
	ctrl := &Controller{cfg: c}
	r := ctrl.Preflight()
	if r.Enabled || r.Warning == "" {
		t.Fatalf("unexpected preflight: %+v", r)
	}
	if err := ctrl.EnterDeepSleep(context.Background(), false); err == nil {
		t.Fatal("expected refusal when godeep.s2r is disabled")
	}
	if err := ctrl.EnterDeepSleep(context.Background(), true); err == nil {
		t.Fatal("expected refusal when explicit sleep register block is missing")
	}
}
