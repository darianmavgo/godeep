package macaudio

import (
	"errors"
	"testing"

	"godeep/kernel/fdt"
)

func TestAssignSlots(t *testing.T) {
	got := AssignSlots(6, 2)
	want := []int{0, 2, 4, 1, 3, 5}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("slots %v, want %v", got, want)
		}
	}
}

func TestNoCard(t *testing.T) {
	var b fdt.Builder
	b.Begin("")
	b.End()
	root := mustTree(t, &b)
	_, err := ConfigFromFDT(root)
	if !errors.Is(err, ErrNoCard) {
		t.Fatalf("err = %v", err)
	}
}

func TestJ316Speakers(t *testing.T) {
	root := mustTree(t, j316SoundTree())
	cfg, err := ConfigFromFDT(root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FE != 1 || cfg.BCLKRatio != 256 || cfg.Channels != 6 || cfg.SlotWidth != 32 {
		t.Fatalf("plan %+v", cfg)
	}
	if cfg.MCA != "mca@39b600000" || cfg.ADMAC != "dma-controller@39b400000" || cfg.TXChannel != 4 {
		t.Fatalf("dma %+v", cfg)
	}
	if cfg.NCO != "clock-controller@28e03c000" || cfg.NCOChannel != 1 {
		t.Fatalf("nco %s ch %d", cfg.NCO, cfg.NCOChannel)
	}
	if len(cfg.Ports) != 2 || cfg.Ports[0] != 0 || cfg.Ports[1] != 1 {
		t.Fatalf("ports %v", cfg.Ports)
	}
	want := []struct {
		node, name       string
		slot, imon, vmon int
		tweeter          bool
	}{
		{"codec@38", "Left Woofer 1", 0, 0, 2, false},
		{"codec@3a", "Left Tweeter", 2, 8, 10, true},
		{"codec@39", "Left Woofer 2", 4, 16, 18, false},
		{"codec@3b", "Right Woofer 1", 1, 4, 6, false},
		{"codec@3d", "Right Tweeter", 3, 12, 14, true},
		{"codec@3c", "Right Woofer 2", 5, 20, 22, false},
	}
	if len(cfg.Amps) != len(want) {
		t.Fatalf("%d amps", len(cfg.Amps))
	}
	for i, w := range want {
		a := cfg.Amps[i]
		if a.Node != w.node || a.Name != w.name || a.Slot != w.slot || a.IMon != w.imon || a.VMon != w.vmon || a.Tweeter != w.tweeter {
			t.Fatalf("amp %d %+v", i, a)
		}
		if a.Shutdown == nil || a.Shutdown.Pin != 0xb2 || a.Shutdown.Flags != 0 || a.Shutdown.Block != 0x39b028000 {
			t.Fatalf("amp %d shutdown %+v", i, a.Shutdown)
		}
	}
	plan := cfg.Plan()
	if plan.FE != 1 || plan.Channels != 6 || plan.BCLKRatio != 256 {
		t.Fatalf("mca plan %+v", plan)
	}
}

func j316SoundTree() *fdt.Builder {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)

	b.Begin("pinctrl@39b028000")
	b.PropStrings("compatible", "apple,t6000-pinctrl", "apple,pinctrl")
	b.PropU32("phandle", 0x4c)
	b.PropU32("#gpio-cells", 2)
	b.PropU32("apple,npins", 0xff)
	b.PropRegs(2, 2, fdt.Range{Base: 0x39b028000, Size: 0x4000})
	b.End()

	b.Begin("clock-controller@28e03c000")
	b.PropStrings("compatible", "apple,t6000-nco", "apple,nco")
	b.PropU32("phandle", 0x73)
	b.PropU32("#clock-cells", 1)
	b.PropRegs(2, 2, fdt.Range{Base: 0x28e03c000, Size: 0x14000})
	b.End()

	b.Begin("dma-controller@39b400000")
	b.PropStrings("compatible", "apple,t6000-admac", "apple,admac")
	b.PropU32("phandle", 0x74)
	b.PropU32("#dma-cells", 1)
	b.PropU32("dma-channels", 16)
	b.PropRegs(2, 2, fdt.Range{Base: 0x39b400000, Size: 0x34000})
	b.End()

	b.Begin("mca@39b600000")
	b.PropStrings("compatible", "apple,t6000-mca", "apple,mca")
	b.PropU32("phandle", 0x132)
	b.PropU32("#sound-dai-cells", 1)
	b.PropRegs(2, 2,
		fdt.Range{Base: 0x39b600000, Size: 0x10000},
		fdt.Range{Base: 0x39b500000, Size: 0x20000},
	)
	var clocks []uint32
	var dmas []uint32
	for i := uint32(0); i < 4; i++ {
		clocks = append(clocks, 0x73, i)
	}
	for i := uint32(0); i < 16; i++ {
		dmas = append(dmas, 0x74, i)
	}
	b.PropU32("clocks", clocks...)
	b.PropU32("dmas", dmas...)
	b.PropStrings("dma-names",
		"tx0a", "rx0a", "tx0b", "rx0b",
		"tx1a", "rx1a", "tx1b", "rx1b",
		"tx2a", "rx2a", "tx2b", "rx2b",
		"tx3a", "rx3a", "tx3b", "rx3b",
	)
	b.End()

	type codec struct {
		name, prefix string
		phandle      uint32
		imon, vmon   uint32
	}
	codecs := []codec{
		{"codec@38", "Left Woofer 1", 0x133, 0, 2},
		{"codec@3a", "Left Tweeter", 0x134, 8, 10},
		{"codec@39", "Left Woofer 2", 0x135, 16, 18},
		{"codec@3b", "Right Woofer 1", 0x136, 4, 6},
		{"codec@3d", "Right Tweeter", 0x137, 12, 14},
		{"codec@3c", "Right Woofer 2", 0x138, 20, 22},
	}
	for _, c := range codecs {
		b.Begin(c.name)
		b.PropStrings("compatible", "ti,sn012776", "ti,tas2764")
		b.PropU32("phandle", c.phandle)
		b.PropU32("#sound-dai-cells", 0)
		b.PropStrings("sound-name-prefix", c.prefix)
		b.PropU32("ti,imon-slot-no", c.imon)
		b.PropU32("ti,vmon-slot-no", c.vmon)
		b.PropU32("shutdown-gpios", 0x4c, 0xb2, 0)
		b.End()
	}

	b.Begin("sound")
	b.PropStrings("compatible", "apple,j316-macaudio", "apple,macaudio")
	b.Begin("dai-link@0")
	b.PropStrings("link-name", "Speakers")
	b.Begin("cpu")
	b.PropU32("sound-dai", 0x132, 0, 0x132, 1)
	b.End()
	b.Begin("codec")
	b.PropU32("sound-dai", 0x133, 0x134, 0x135, 0x136, 0x137, 0x138)
	b.End()
	b.End()
	b.Begin("dai-link@1")
	b.PropStrings("link-name", "Headphone Jack")
	b.Begin("cpu")
	b.PropU32("sound-dai", 0x132, 2)
	b.End()
	b.Begin("codec")
	b.PropU32("sound-dai", 0x139)
	b.End()
	b.End()
	b.End()

	b.End()
	return &b
}

func mustTree(t *testing.T, b *fdt.Builder) *fdt.Node {
	t.Helper()
	blob, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(blob)
	if err != nil {
		t.Fatal(err)
	}
	return root
}
