package spihid

import (
	"fmt"

	"testing"
	"time"

	"godeep/drivers/apple/gpio"

	"godeep/kernel/fdt"
)

// Addresses as in Asahi's t600x device trees.
const (
	pmgrBase = 0x2_8e08_0000
	apBase   = 0x3_9b02_8000
	nubBase  = 0x2_921f_0000
	spiBase  = 0x3_9b10_c000
	spienPin = 194
	readyPin = 6
)

// t6000Tree is the part of the j316s tree the keyboard needs.
func t6000Tree(t *testing.T) *fdt.Node {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("clock-ref")
	b.PropStrings("compatible", "fixed-clock")
	b.PropU32("#clock-cells", 0)
	b.PropU32("clock-frequency", 24_000_000)
	b.PropU32("phandle", 1)
	b.End()
	b.Begin("soc")
	b.PropStrings("compatible", "simple-bus")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Prop("ranges", nil)

	b.Begin("power-management@28e080000")
	b.PropStrings("compatible", "apple,t6000-pmgr", "apple,pmgr", "syscon", "simple-mfd")
	b.PropRegs(2, 2, fdt.Range{Base: pmgrBase, Size: 0x4000})
	b.PropU32("#address-cells", 1)
	b.PropU32("#size-cells", 1)
	dom := func(off, ph uint32, parents ...uint32) {
		b.Begin(fmt.Sprintf("power-controller@%x", off))
		b.PropStrings("compatible", "apple,t6000-pmgr-pwrstate", "apple,pmgr-pwrstate")
		b.PropU32("reg", off, 4)
		b.PropU32("#power-domain-cells", 0)
		b.PropU32("phandle", ph)
		if len(parents) > 0 {
			b.PropU32("power-domains", parents...)
		}
		b.End()
	}
	dom(0x1d8, 10)     // ps_afi (always on)
	dom(0x148, 11, 10) // ps_afnc2_ioa
	dom(0x150, 12, 11) // ps_afnc2_ls
	dom(0x160, 13, 12) // ps_afnc2_lw1
	dom(0x180, 14, 13) // ps_sio
	dom(0x1e8, 15, 14) // ps_spi_p
	dom(0x208, 16, 15) // ps_spi3
	dom(0x120, 17, 14) // ps_gpio
	b.End()

	b.Begin("pinctrl@39b028000")
	b.PropStrings("compatible", "apple,t6000-pinctrl", "apple,pinctrl")
	b.PropRegs(2, 2, fdt.Range{Base: apBase, Size: 0x4000})
	b.PropU32("apple,npins", 255)
	b.PropU32("#gpio-cells", 2)
	b.PropU32("#interrupt-cells", 2)
	b.PropU32("power-domains", 17)
	b.PropU32("phandle", 20)
	b.Begin("spi3-pins")
	b.PropU32("pinmux", 52|1<<16, 53|1<<16, 54|1<<16, 55|1<<16)
	b.PropU32("phandle", 21)
	b.End()
	b.End()

	b.Begin("pinctrl@2921f0000")
	b.PropStrings("compatible", "apple,t6000-pinctrl", "apple,pinctrl")
	b.PropRegs(2, 2, fdt.Range{Base: nubBase, Size: 0x4000})
	b.PropU32("apple,npins", 16)
	b.PropU32("#gpio-cells", 2)
	b.PropU32("#interrupt-cells", 2)
	b.PropU32("phandle", 22)
	b.End()

	b.Begin("spi@39b10c000")
	b.PropStrings("compatible", "apple,t6000-spi", "apple,spi")
	b.PropRegs(2, 2, fdt.Range{Base: spiBase, Size: 0x4000})
	b.PropU32("#address-cells", 1)
	b.PropU32("#size-cells", 0)
	b.PropU32("clocks", 1)
	b.PropU32("pinctrl-0", 21)
	b.PropStrings("pinctrl-names", "default")
	b.PropU32("power-domains", 16)
	b.PropStrings("status", "okay")
	b.Begin("hid-transport@0")
	b.PropStrings("compatible", "apple,spi-hid-transport")
	b.PropU32("reg", 0)
	b.PropU32("spi-max-frequency", 8_000_000)
	b.PropU32("spi-cs-setup-delay-ns", 65000)
	b.PropU32("spi-cs-hold-delay-ns", 65000)
	b.PropU32("spi-cs-inactive-delay-ns", 250000)
	b.PropU32("spien-gpios", 20, spienPin, 0)
	b.PropU32("interrupts-extended", 22, readyPin, 8) // IRQ_TYPE_LEVEL_LOW
	b.End()
	b.End()

	b.End()
	b.End()
	dtb, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(dtb)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestConfigFromFDT(t *testing.T) {
	root := t6000Tree(t)
	c, err := ConfigFromFDT(root.Find("/soc/spi@39b10c000/hid-transport@0"))
	if err != nil {
		t.Fatal(err)
	}
	if c.SPI != spiBase || c.ClockHz != 24_000_000 || c.SpeedHz != 8_000_000 || c.CSInactive != 250*time.Microsecond {
		t.Fatalf("controller: %+v", c)
	}
	if c.Enable != (gpio.Pin{Block: apBase, Pin: spienPin}) {
		t.Fatalf("spien: %+v", c.Enable)
	}
	if c.Ready == nil || c.Ready.Block != nubBase || c.Ready.Pin != readyPin || c.ReadyActiveHigh {
		t.Fatalf("ready: %+v high=%v", c.Ready, c.ReadyActiveHigh)
	}
	if len(c.Mux) != 4 || c.Mux[0].Pin.Pin != 52 || c.Mux[0].Func != 1 {
		t.Fatalf("mux: %+v", c.Mux)
	}
	// ps_gpio's chain, then ps_spi3's without the shared parents
	want := []uint64{0x1d8, 0x148, 0x150, 0x160, 0x180, 0x120, 0x1e8, 0x208}
	if len(c.Power) != len(want) {
		t.Fatalf("power: %+v", c.Power)
	}
	for i, off := range want {
		if c.Power[i].Addr != pmgrBase+uint64(off) {
			t.Fatalf("power[%d] = %+v, want offset %#x", i, c.Power[i], off)
		}
	}

	if _, err := ConfigFromFDT(root.Find("/soc/spi@39b10c000")); err == nil {
		t.Fatal("accepted a node that isn't under an SPI controller")
	}
}
