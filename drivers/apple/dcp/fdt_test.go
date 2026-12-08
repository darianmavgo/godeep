package dcp

import (
	"image"
	"os"
	"testing"

	"godeep/kernel/fdt"
)

// This Mac's device tree (drivers/apple/acio/testdata/j316s-linux.dtb):
// what IOMFB reads from the dcp node.
func TestIOMFBConfigThisMac(t *testing.T) {
	b, err := os.ReadFile("../acio/testdata/j316s-linux.dtb")
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	var c FDTConfig
	found := false
	root.Walk(func(n *fdt.Node) {
		if n.Compatible(Compatible) && !found {
			found = true
			if c, err = ConfigFromFDT(n, image.Pt(3456, 2160)); err != nil {
				t.Fatal(err)
			}
		}
	})
	if !found {
		t.Fatal("no dcp node")
	}
	if c.Firmware != "13.5.0" || c.NotchHeight != 74 {
		t.Errorf("firmware %q notch %d", c.Firmware, c.NotchHeight)
	}
	if !c.Panel.MiniLED || c.Panel.MaxBrightness != 500 || c.Panel.WidthMM != 346 {
		t.Errorf("panel %+v", c.Panel)
	}
	if len(c.DispRegs) != 5 || c.DispRegs[0].Phys != 0x38a000000 || c.DispRegs[4].Phys != 0x28e3d0000 {
		t.Errorf("disp regs %+v", c.DispRegs)
	}
	if c.BWScratch != 0x28e3d0988 || c.ClockHz != 237333328 {
		t.Errorf("bw scratch %#x clock %d", c.BWScratch, c.ClockHz)
	}
	if c.Display.Base != 0x38b304000 || c.Display.Stream != 0 || len(c.Display.Fixed) != 3 {
		t.Errorf("display DART %+v", c.Display)
	}
	if c.PIODMA.Base != 0x38b304000 || c.PIODMA.Stream != 4 || len(c.PIODMA.Fixed) != 1 {
		t.Errorf("piodma %+v", c.PIODMA)
	}
	if c.Boot.Phys != 0x103de2fc000 || c.Boot.Bus != 0x1744000 || c.Boot.Size != 0x72c4000 {
		t.Errorf("boot framebuffer %+v", c.Boot)
	}
}
