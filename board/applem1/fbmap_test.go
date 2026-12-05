package applem1

import "testing"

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
	if spans[0].start != above || spans[0].end != fb&^0xfff || spans[1].start != fb&^0xfff {
		t.Fatalf("edges: %+v", spans[:n])
	}
	if spans[1].end&(0xfff) != 0 || spans[1].end < fb+size || spans[2].start != spans[1].end || spans[2].end != end {
		t.Fatalf("page round: %+v", spans[:n])
	}
	// Outside the window: leave it non-cacheable.
	spans, n = fbSpans(above, end, above-0x1000, 0x8000)
	if n != 1 || spans[0].wb {
		t.Fatalf("outside: %+v", spans[:n])
	}
}
