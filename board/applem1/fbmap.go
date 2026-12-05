package applem1

// fbSpan is one piece of the DRAM window above the kernel.
type fbSpan struct {
	start, end uint64
	wb         bool // write-back (the framebuffer); false is Normal non-cacheable
}

// fbSpans splits [above, dramEnd) so the firmware framebuffer is write-back
// and the rest of that window stays Normal non-cacheable. A write-back
// framebuffer is what makes scrolling the console cheap: the copy hits the
// cache, and the board cleans the lines the display has to see.
//
// n is 1 when the framebuffer isn't in the window (the whole window is
// non-cacheable, as before). Otherwise the framebuffer pages are one
// write-back span and the non-cacheable memory is on either side.
func fbSpans(above, dramEnd, fbBase, fbSize uint64) (out [3]fbSpan, n int) {
	whole := [3]fbSpan{{above, dramEnd, false}}
	if fbSize == 0 || above >= dramEnd || fbBase < above || fbBase >= dramEnd {
		return whole, 1
	}
	lo := fbBase &^ 0xfff
	hi := (fbBase + fbSize + 0xfff) &^ 0xfff
	if lo < above {
		lo = above
	}
	if hi > dramEnd {
		hi = dramEnd
	}
	if hi <= lo {
		return whole, 1
	}
	if lo > above {
		out[n] = fbSpan{above, lo, false}
		n++
	}
	out[n] = fbSpan{lo, hi, true}
	n++
	if hi < dramEnd {
		out[n] = fbSpan{hi, dramEnd, false}
		n++
	}
	return out, n
}
