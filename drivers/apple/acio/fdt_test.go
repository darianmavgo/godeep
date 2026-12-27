package acio

import (
	"os"
	"testing"

	"godeep/kernel/fdt"
)

// testdata/j316s-linux.dtb is this Mac's device tree as Linux saw it on
// 2026-12-02 (testdata/linuxref/20261202-215842-boot/devicetree.dts,
// compiled with dtc -f): m1n1's additions (tunables, DROM) included.
func TestConfigThisMac(t *testing.T) {
	b, err := os.ReadFile("testdata/j316s-linux.dtb")
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	var nodes []*fdt.Node
	root.Walk(func(n *fdt.Node) {
		if n.Compatible(Compatible) {
			nodes = append(nodes, n)
		}
	})
	if len(nodes) != 3 {
		t.Fatalf("%d ACIO nodes, want 3", len(nodes))
	}
	hpms := map[string]bool{}
	for _, n := range nodes {
		c, err := ConfigFromFDT(n)
		if err != nil {
			t.Fatalf("%s: %v", n.Path, err)
		}
		if n.Path == "/soc/cio@701ac0000" {
			// reg = <7 0x1ac0000 0 0xc000  7 0x1080000 0 0x20000>; children
			// through ranges <0 7 0x1000000 0x1000000>
			if c.RC != 0x701ac0000 || c.SRAM != 0x701080000 || c.SRAMSize != 0x20000 {
				t.Errorf("rc %#x sram %#x+%#x", c.RC, c.SRAM, c.SRAMSize)
			}
			if c.NHI != 0x701f00000 || c.PDF != 0x701db0000 || c.DART != 0x701a80000 {
				t.Errorf("nhi %#x pdf %#x dart %#x", c.NHI, c.PDF, c.DART)
			}
			if c.Mailbox != 0x701100000 || c.ResetID != 0 {
				t.Errorf("mailbox %#x reset %d", c.Mailbox, c.ResetID)
			}
		}
		if c.ResetCtl != 0x28e080000+0x1a034 {
			t.Errorf("%s: reset register %#x", n.Path, c.ResetCtl)
		}
		if c.Rings != 12 || len(c.Streams) != 2 || c.Streams[0] != 1 || c.Streams[1] != 2 {
			t.Errorf("%s: %d rings, streams %v", n.Path, c.Rings, c.Streams)
		}
		if len(c.RCTunables) == 0 || len(c.Listed) < 3 || len(c.Power) < len(c.Listed) {
			t.Errorf("%s: %d rc tunables, %d/%d domains", n.Path, len(c.RCTunables), len(c.Listed), len(c.Power))
		}
		if c.HPM == "" || hpms[c.HPM] {
			t.Errorf("%s: port controller %q", n.Path, c.HPM)
		}
		hpms[c.HPM] = true
	}
}

func TestPCIeTunnelConfigThisMac(t *testing.T) {
	b, err := os.ReadFile("testdata/j316s-linux.dtb")
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	root.Walk(func(n *fdt.Node) {
		if !n.Compatible(CompatiblePCIeTunnel) {
			return
		}
		if st := n.Strings("status"); len(st) > 0 && st[0] != "okay" && st[0] != "ok" {
			return
		}
		c, err := PCIeTunnelConfigFromFDT(n)
		if err != nil {
			t.Fatalf("%s: %v", n.Path, err)
		}
		if c.ConfigBase == 0 || c.RC == 0 || c.DART == 0 || len(c.Power) == 0 || c.MSICount == 0 {
			t.Errorf("%s: incomplete config %+v", n.Path, c)
		}
		if c.BusEnd != 127 {
			t.Errorf("%s: bus-range %d..%d", n.Path, c.BusStart, c.BusEnd)
		}
		count++
	})
	if count < 3 {
		t.Fatalf("%d enabled pciec nodes, want at least 3", count)
	}
}
