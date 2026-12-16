package applem1

import (
	"testing"

	"godeep/kernel/pgtable"
)

func TestFBSpans(t *testing.T) {
	const (
		above = 0x102_3000_0000
		end   = 0x104_0000_0000
	)
	spans, n := fbSpans(above, end, 0, 0)
	if n != 1 || spans[0].wb || spans[0].start != above || spans[0].end != end {
		t.Fatalf("no fb: %+v n=%d", spans[:n], n)
	}
	// A framebuffer near the top, not page-aligned, splits into three.
	fb := uint64(0x103_f000_1000)
	size := uint64(3456*2160*4 + 100)
	spans, n = fbSpans(above, end, fb, size)
	if n != 3 || spans[0].wb || spans[1].wb == false || spans[2].wb {
		t.Fatalf("split: %+v", spans[:n])
	}
	if spans[0].start != above || spans[0].end != fb&^(holePage-1) || spans[1].start != fb&^(holePage-1) {
		t.Fatalf("edges: %+v", spans[:n])
	}
	if spans[1].end&(holePage-1) != 0 || spans[1].end < fb+size || spans[2].start != spans[1].end || spans[2].end != end {
		t.Fatalf("page round: %+v", spans[:n])
	}
	// Entirely outside the window: leave it non-cacheable.
	spans, n = fbSpans(above, end, above-0x8000, 0x4000)
	if n != 1 || spans[0].wb {
		t.Fatalf("outside: %+v", spans[:n])
	}
	// Straddling the start: only the pages inside the window are write-back.
	spans, n = fbSpans(above, end, above-0x4000, 0x2_0000)
	if n != 2 || !spans[0].wb || spans[0].start != above || spans[0].end != above+0x1_c000 || spans[1].wb {
		t.Fatalf("straddle: %+v", spans[:n])
	}
}

// This Mac's GPU reserved memory and framebuffer, from the 2026-12-02
// device tree. The UAT pages sit in the Normal-NC window above the kernel;
// a non-cacheable load of them resets the machine.
func TestCarveWBUAT(t *testing.T) {
	const (
		above = 0x102_3000_0000
		end   = 0x104_0000_0000
		fb    = 0x103_de3f_5c00
		fbSz  = 0x1c7a000
	)
	holes := []wbHole{
		{0x103_fff7_0000, 0x4000},   // handoff
		{0x103_fff7_8000, 0x4_0000}, // pagetables
		{0x103_fffb_8000, 0x4000},   // ttbs, contiguous with pagetables
		{0x103_d9e8_0000, 0x8000},   // hw-cal-a
		{0x103_d9e7_c000, 0x4000},   // hw-cal-b
		{0x103_d9e6_8000, 0x1_4000}, // globals, contiguous with the cal blobs
		{fb, fbSz},
	}
	spans, n := carveWB(above, end, holes)
	if n < 2 {
		t.Fatalf("spans: %+v", spans[:n])
	}
	var covered uint64
	for i, s := range spans[:n] {
		if s.start >= s.end || (s.start|s.end)&(holePage-1) != 0 {
			t.Fatalf("span %d not page-aligned: %+v", i, s)
		}
		if i > 0 && s.start != spans[i-1].end {
			t.Fatalf("gap before span %d: %+v then %+v", i, spans[i-1], s)
		}
		covered += s.end - s.start
	}
	if spans[0].start != above || spans[n-1].end != end || covered != end-above {
		t.Fatalf("window not covered: %+v", spans[:n])
	}
	if !spanWB(spans[:n], 0x103_fff7_0000) {
		t.Fatal("handoff is not write-back")
	}
	if spanWB(spans[:n], 0x103_fff7_4000) {
		t.Fatal("the gap between handoff and pagetables is write-back")
	}
	if !spanWB(spans[:n], 0x103_fffb_8000) || !spanWB(spans[:n], 0x103_d9e6_8000) {
		t.Fatal("ttbs or calibration blob is not write-back")
	}
	if !spanWB(spans[:n], fb&^(holePage-1)) {
		t.Fatal("framebuffer is not write-back")
	}
	// The same holes plus a spin-table page below RAM, and the fixed
	// ranges, stay inside the page-table builder's region cap.
	below, nb := carveWB(0x100_0000_0000, 0x101_0000_0000, []wbHole{{0x100_04f0_0000, 0x3000}})
	if nb != 3 || !below[1].wb {
		t.Fatalf("spin split: %+v", below[:nb])
	}
	if n+nb+5 > pgtable.MaxRegions {
		t.Fatalf("%d spans exceed MaxRegions %d", n+nb+5, pgtable.MaxRegions)
	}

	mem := ptmem{}
	b := pgtable.Builder{Mem: mem, Granule: pgtable.Granule16K, ArenaNext: 0xc000, ArenaEnd: 0x10_0000, Limit: 1 << 41}
	for _, s := range spans[:n] {
		a := pgtable.NormalNC
		if s.wb {
			a = pgtable.Normal
		}
		if err := b.Add(s.start, s.end, a); err != nil {
			t.Fatal(err)
		}
	}
	root, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	_, attr, level, ok := pgtable.Granule16K.Walk(mem, root, 0x103_fff7_0000)
	if !ok || attr != pgtable.Normal || level != 3 {
		t.Fatalf("handoff maps as %v level %d ok %v", attr, level, ok)
	}
	_, attr, _, ok = pgtable.Granule16K.Walk(mem, root, 0x103_fff7_4000)
	if !ok || attr != pgtable.NormalNC {
		t.Fatalf("gap maps as %v ok %v", attr, ok)
	}
}

func spanWB(spans []fbSpan, addr uint64) bool {
	for _, s := range spans {
		if addr >= s.start && addr < s.end {
			return s.wb
		}
	}
	return false
}

type ptmem map[uint64]uint64

func (m ptmem) Read64(a uint64) uint64     { return m[a] }
func (m ptmem) Write64(a uint64, v uint64) { m[a] = v }
