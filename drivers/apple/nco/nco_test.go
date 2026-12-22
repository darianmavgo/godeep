package nco

import (
	"testing"

	"godeep/kernel/fdt"
)

func TestRateJ316Speaker(t *testing.T) {
	div, inc1, inc2, err := Rate(ParentHzJ316, BCLK48x256)
	if err != nil {
		t.Fatal(err)
	}
	if inc1 != 10_176_000 {
		t.Fatalf("inc1 = %d, want 10176000", inc1)
	}
	if inc2 != 0xffdfc600 {
		t.Fatalf("inc2 = %#x, want 0xffdfc600", inc2)
	}
	if div != 0xe51 {
		t.Fatalf("REG_DIV = %#x, want 0xe51", div)
	}
	if got := DivOf(div); got != 173 {
		t.Fatalf("DivOf(%#x) = %d, want 173", div, got)
	}
}

func TestDivRoundTrip(t *testing.T) {
	for _, div := range []int{8, 16, 173, 200, 2047 * 4} {
		reg, ok := DivReg(div)
		if !ok {
			t.Fatalf("DivReg(%d) out of range", div)
		}
		if got := DivOf(reg); got != div {
			t.Fatalf("DivOf(DivReg(%d)) = %d", div, got)
		}
	}
	if _, ok := DivReg(4); ok {
		t.Fatal("DivReg(4) accepted")
	}
}

func TestChannels(t *testing.T) {
	if got := Channels(0x14000); got != 5 {
		t.Fatalf("Channels(0x14000) = %d, want 5", got)
	}
}

func TestConfigFromFDT(t *testing.T) {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("clock-ref-nco")
	b.PropU32("phandle", 1)
	b.PropU32("#clock-cells", 0)
	b.PropStrings("compatible", "fixed-clock")
	b.PropU32("clock-frequency", ParentHzJ316)
	b.End()
	b.Begin("clock-controller@28e03c000")
	b.PropStrings("compatible", Compatible)
	b.PropRegs(2, 2, fdt.Range{Base: 0x28e03c000, Size: 0x14000})
	b.PropU32("phandle", 2)
	b.PropU32("#clock-cells", 1)
	b.PropU32("clocks", 1)
	b.End()
	b.End()
	blob, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(blob)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := ConfigFromFDT(root.Find("/clock-controller@28e03c000"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Channels != 5 || cfg.ParentHz != ParentHzJ316 {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestRateJack(t *testing.T) {
	// the headphone jack's bit clock: 64 bits a frame at 48 kHz
	reg, inc1, inc2, err := Rate(ParentHzJ316, 48000*64)
	if err != nil {
		t.Fatal(err)
	}
	if d := DivOf(reg); uint64(d) != 2*ParentHzJ316/(48000*64) {
		t.Errorf("divisor %d (%d, %d)", d, inc1, inc2)
	}
}
