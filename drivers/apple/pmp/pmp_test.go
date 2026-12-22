package pmp

import (
	"testing"

	"godeep/assets/dtb"
	"godeep/kernel/fdt"
)

func TestConfigJ316s(t *testing.T) {
	root, err := fdt.Parse(dtb.J316s)
	if err != nil {
		t.Fatal(err)
	}
	var n *fdt.Node
	root.Walk(func(x *fdt.Node) {
		if x.Compatible(Compatible) {
			n = x
		}
	})
	if n == nil {
		t.Fatal("no pmp node")
	}
	if _, err := ConfigFromFDT(n); err == nil {
		t.Error("accepted without the boot loader's board id")
	}
	n.Props["apple,board-id"] = []byte{0, 0, 0, 10}
	n.Props["apple,dram-vendor-id"] = []byte{0, 0, 0, 3}
	n.Props["apple,tunable-soc"] = []byte("x")
	c, err := ConfigFromFDT(n)
	if err != nil {
		t.Fatal(err)
	}
	if c.SRAM != 0x28e700000 || c.CPU != 0x28ec00000 || c.Mailbox != 0x28ec08000 || c.Report != 0x28e3c0000 {
		t.Errorf("addresses: %+v", c)
	}
	if len(c.PIO) != 7 || c.PIO[0] != (Range{0x282000000, 0x1000000}) || c.PIO[6] != (Range{0x212e70000, 0x90000}) {
		t.Errorf("register ranges: %#x", c.PIO)
	}
	if c.BootArgs["BDID"] != 10 || c.BootArgs["DVID"] != 3 || len(c.BootArgs) != 2 || string(c.Tunables["soc"]) != "x" {
		t.Errorf("boot arguments %v, tunables %q", c.BootArgs, c.Tunables)
	}
	p := &PMP{entries: c.Entries}
	if got := p.all(); got != 0x1f7800 {
		t.Errorf("reporting devices %#x: %v", got, c.Entries)
	}
}

func TestMessages(t *testing.T) {
	if op := opcode(0x0012_0000_0000_4000); op != opMalloc {
		t.Errorf("opcode %#x", op)
	}
	if got := answer(opRegisterIOReg, 3<<32|0x20); got != 0x0033_0003_0000_0020 {
		t.Errorf("answer %#x", got)
	}
	b := make([]byte, 0x50)
	copy(b, "soc-tunable")
	b[0x40] = 7
	if n, s, err := ioreg(b); n != "soc-tunable" || s != 7 || err != nil {
		t.Errorf("registration: %q %d %v", n, s, err)
	}
	if _, _, err := ioreg(b[:0x43]); err == nil {
		t.Error("short registration")
	}
	tab := make([]byte, 2*pioEntry)
	putPIO(tab, []Range{{0x1000, 2}, {0x2000, 3}})
	if le.Uint64(tab[24:]) != 0x2000 || le.Uint64(tab[32:]) != 0xc1000000 || le.Uint64(tab[40:]) != 3 {
		t.Errorf("table % x", tab)
	}
}
