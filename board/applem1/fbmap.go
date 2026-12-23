package applem1

// fbSpan is one piece of a DRAM window.
type fbSpan struct {
	start, end uint64
	wb         bool // write-back; false is Normal non-cacheable
}

// wbHole is a physical range to map write-back inside a non-cacheable window.
type wbHole struct{ base, size uint64 }

// maxWBHoles is the framebuffer or the spin table, the regions ScanEarly
// keeps and the heap's further ranges. maxWBSpans is the alternating pieces one window can
// become when every hole sits inside it and none touch.
const (
	maxWBHoles = 10 + maxHeapRanges
	maxWBSpans = maxWBHoles*2 + 1
)

// fbSpans splits [above, dramEnd) so the firmware framebuffer is write-back
// and the rest of that window stays Normal non-cacheable. A write-back
// framebuffer is what makes scrolling the console cheap: the copy hits the
// cache, and the board cleans the lines the display has to see.
//
// n is 1 when the framebuffer isn't in the window (the whole window is
// non-cacheable, as before). Otherwise the framebuffer pages are one
// write-back span and the non-cacheable memory is on either side.
func fbSpans(above, dramEnd, fbBase, fbSize uint64) (out [3]fbSpan, n int) {
	var holes [1]wbHole
	nh := 0
	if fbSize != 0 {
		holes[0] = wbHole{fbBase, fbSize}
		nh = 1
	}
	spans, ns := carveWB(above, dramEnd, holes[:nh])
	if ns > len(out) {
		ns = len(out) // one hole yields at most three spans
	}
	copy(out[:], spans[:ns])
	return out, ns
}

// holePage is the page size (mmu.go granule).
const holePage = 16 << 10

// carveWB splits [lo, hi) into Normal non-cacheable spans with write-back
// holes. Each hole is rounded out to pages, clipped to the window,
// and merged with any it touches. holes need not be sorted. The spans
// cover [lo, hi) exactly, in order, or n is 0 when the window is empty.
func carveWB(lo, hi uint64, holes []wbHole) (out [maxWBSpans]fbSpan, n int) {
	if hi <= lo {
		return out, 0
	}
	var rs [maxWBHoles]struct{ a, b uint64 }
	nr := 0
	for _, h := range holes {
		if h.size == 0 || nr == maxWBHoles {
			continue
		}
		a := h.base &^ (holePage - 1)
		b := (h.base + h.size + holePage - 1) &^ (holePage - 1)
		if a < lo {
			a = lo
		}
		if b > hi {
			b = hi
		}
		if b <= a {
			continue
		}
		rs[nr].a, rs[nr].b = a, b
		nr++
	}
	for i := 1; i < nr; i++ {
		j := i
		for j > 0 && rs[j].a < rs[j-1].a {
			rs[j], rs[j-1] = rs[j-1], rs[j]
			j--
		}
	}
	w := 0
	for i := 0; i < nr; i++ {
		if w > 0 && rs[i].a <= rs[w-1].b {
			if rs[i].b > rs[w-1].b {
				rs[w-1].b = rs[i].b
			}
			continue
		}
		rs[w] = rs[i]
		w++
	}
	cur := lo
	for i := 0; i < w; i++ {
		if rs[i].a > cur {
			out[n] = fbSpan{cur, rs[i].a, false}
			n++
		}
		out[n] = fbSpan{rs[i].a, rs[i].b, true}
		n++
		cur = rs[i].b
	}
	if cur < hi {
		out[n] = fbSpan{cur, hi, false}
		n++
	}
	return out, n
}
