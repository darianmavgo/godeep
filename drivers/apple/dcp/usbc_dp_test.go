package dcp

import (
	"os"
	"testing"

	"godeep/kernel/fdt"
)

func TestUSBCDPConfigThisMac(t *testing.T) {
	b, err := os.ReadFile("../acio/testdata/j316s-linux.dtb")
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	var found []USBCDPConfig
	root.Walk(func(n *fdt.Node) {
		if IsUSBCDP(n) {
			c, err := USBCDPConfigFromFDT(n)
			if err != nil {
				t.Fatalf("%s: %v", n.Path, err)
			}
			found = append(found, c)
		}
	})
	if len(found) != 1 {
		t.Fatalf("%d USB-C DP dcpext nodes, want 1", len(found))
	}
	c := found[0]
	if !c.External || c.CPU != 0x28cc00000 || c.Index != 2 {
		t.Fatalf("unexpected dcpext1 header: %+v", c)
	}
	if len(c.Ports) != 3 {
		t.Fatalf("%d Type-C ports, want 3", len(c.Ports))
	}
	for i, wantName := range []string{"typec0", "typec1", "typec2"} {
		p := c.Ports[i]
		if p.Name != wantName || p.ATC != uint32(i) || p.Pipe != 2 || p.Crossbar == 0 || p.PHY.Core == 0 || len(p.XBPower) == 0 {
			t.Errorf("port %d: %+v", i, p)
		}
	}
	if p, ok := c.PortByATC(1); !ok || p.Name != "typec1" {
		t.Errorf("PortByATC(1) = %+v, %v", p, ok)
	}
	if _, ok := c.PortByATC(9); ok {
		t.Error("PortByATC(9) unexpectedly matched")
	}
	if c.BWScratch != 0x28e3d0998 {
		t.Errorf("BWScratch = %#x, want 0x28e3d0998", c.BWScratch)
	}
}
