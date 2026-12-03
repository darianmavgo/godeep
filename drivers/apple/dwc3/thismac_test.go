package dwc3

import (
	"os"
	"testing"

	"godeep/drivers/apple/acio"
	"godeep/kernel/fdt"
)

// The real device tree (drivers/apple/acio/testdata): every USB-C port
// that has a host router must have the PHY's USB4 lane tunables, and its
// port controller must be the one the router names, or the board can't
// pair them and the port never starts Thunderbolt.
func TestUSB4PortsThisMac(t *testing.T) {
	b, err := os.ReadFile("../acio/testdata/j316s-linux.dtb")
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	routers := map[string]bool{}
	root.Walk(func(n *fdt.Node) {
		if n.Compatible(acio.Compatible) {
			if c, err := acio.ConfigFromFDT(n); err == nil {
				routers[c.HPM] = true
			}
		}
	})
	paired := 0
	root.Walk(func(n *fdt.Node) {
		if !n.Compatible(Compatible) {
			return
		}
		c, err := ConfigFromFDT(n)
		if err != nil {
			t.Errorf("%s: %v", n.Path, err)
			return
		}
		if !routers[c.HPMPath] {
			return
		}
		paired++
		if c.Tunables == nil || len(c.Tunables.LaneCIO[0]) == 0 || len(c.Tunables.LaneCIO[1]) == 0 {
			t.Errorf("%s (%s): no USB4 lane tunables", n.Path, c.Label)
		}
	})
	if paired != 3 {
		t.Errorf("%d USB-C ports paired with a host router, want 3", paired)
	}
}
