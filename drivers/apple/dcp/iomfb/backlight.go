package iomfb

// Backlight: the panel's brightness in nits as the DAC value swap_submit
// carries (Swap.Brightness). A port of drm/asahi's dcp_backlight.c
// (SPDX-License-Identifier: GPL-2.0-only OR MIT, Copyright (C) The Asahi
// Linux Contributors), used here under MIT: its lookup tables, measured
// from macOS, and its interpolation. The firmware 13.5 swap fields are in
// swap.go.

// The tables' ranges in nits.
const (
	MinNits   = 2
	maxPart1  = 99
	minPart2  = 103
	MaxNits   = 509 // Asahi's 510 returns the last entry without the 16x every other value gets; godeep stops one short
	nitsScale = 1 << 10
)

// 2 to 99 nits.
var blPart1 = [...]uint32{
	0x0000000, 0x0810038, 0x0f000bd, 0x143011c,
	0x1850165, 0x1bc01a1, 0x1eb01d4, 0x2140200,
	0x2380227, 0x2590249, 0x2770269, 0x2930285,
	0x2ac02a0, 0x2c402b8, 0x2d902cf, 0x2ee02e4,
	0x30102f8, 0x314030b, 0x325031c, 0x335032d,
	0x345033d, 0x354034d, 0x362035b, 0x3700369,
	0x37d0377, 0x38a0384, 0x3960390, 0x3a2039c,
	0x3ad03a7, 0x3b803b3, 0x3c303bd, 0x3cd03c8,
	0x3d703d2, 0x3e103dc, 0x3ea03e5, 0x3f303ef,
	0x3fc03f8, 0x4050400, 0x40d0409, 0x4150411,
	0x41d0419, 0x4250421, 0x42d0429, 0x4340431,
	0x43c0438, 0x443043f, 0x44a0446, 0x451044d,
	0x4570454, 0x45e045b, 0x4640461, 0x46b0468,
	0x471046e, 0x4770474, 0x47d047a, 0x4830480,
	0x4890486, 0x48e048b, 0x4940491, 0x4990497,
	0x49f049c, 0x4a404a1, 0x4a904a7, 0x4ae04ac,
	0x4b304b1, 0x4b804b6, 0x4bd04bb, 0x4c204c0,
	0x4c704c5, 0x4cc04c9, 0x4d004ce, 0x4d504d3,
	0x4d904d7, 0x4de04dc, 0x4e204e0, 0x4e704e4,
	0x4eb04e9, 0x4ef04ed, 0x4f304f1, 0x4f704f5,
	0x4fb04f9, 0x4ff04fd, 0x5030501, 0x5070505,
	0x50b0509, 0x50f050d, 0x5130511, 0x5160515,
	0x51a0518, 0x51e051c, 0x5210520, 0x5250523,
	0x5290527, 0x52c052a, 0x52f052e, 0x5330531,
	0x5360535, 0x53a0538, 0x53d053b, 0x540053f,
	0x5440542, 0x5470545, 0x54a0548, 0x54d054c,
	0x550054f, 0x5530552, 0x5560555, 0x5590558,
	0x55c055b, 0x55f055e, 0x5620561, 0x5650564,
	0x5680567, 0x56b056a, 0x56e056d, 0x571056f,
	0x5740572, 0x5760575, 0x5790578, 0x57c057b,
	0x57f057d, 0x5810580, 0x5840583, 0x5870585,
	0x5890588, 0x58c058b, 0x58f058d,
}

// 99 to 103 nits.
var blPart12 = [...]uint32{0x58f058d, 0x59d058f}

// 103 to 510 nits.
var blPart2 = [...]uint32{
	0x59d058f, 0x5b805ab, 0x5d105c5, 0x5e805dd,
	0x5fe05f3, 0x6120608, 0x625061c, 0x637062e,
	0x6480640, 0x6580650, 0x6680660, 0x677066f,
	0x685067e, 0x693068c, 0x6a00699, 0x6ac06a6,
	0x6b806b2, 0x6c406be, 0x6cf06ca, 0x6da06d5,
	0x6e506df, 0x6ef06ea, 0x6f906f4, 0x70206fe,
	0x70c0707, 0x7150710, 0x71e0719, 0x7260722,
	0x72f072a, 0x7370733, 0x73f073b, 0x7470743,
	0x74e074a, 0x7560752, 0x75d0759, 0x7640760,
	0x76b0768, 0x772076e, 0x7780775, 0x77f077c,
	0x7850782, 0x78c0789, 0x792078f, 0x7980795,
	0x79e079b, 0x7a407a1, 0x7aa07a7, 0x7af07ac,
	0x7b507b2, 0x7ba07b8, 0x7c007bd, 0x7c507c2,
	0x7ca07c8, 0x7cf07cd, 0x7d407d2, 0x7d907d7,
	0x7de07dc, 0x7e307e1, 0x7e807e5, 0x7ec07ea,
	0x7f107ef, 0x7f607f3, 0x7fa07f8, 0x7fe07fc,
}

// interpolate is Asahi's: the table spread evenly over [lo, hi], linear
// between entries in 1/1024 steps.
func interpolate(v, lo, hi int, tbl []uint32) uint32 {
	at := uint32(len(tbl)-1) * (uint32(v-lo) * nitsScale) / uint32(hi-lo)
	i := at / nitsScale
	if int(i)+1 >= len(tbl) {
		return tbl[len(tbl)/2]
	}
	frac := uint64(at & (nitsScale - 1))
	return uint32((frac*uint64(tbl[i+1]) + (nitsScale-frac)*uint64(tbl[i])) / nitsScale)
}

// NitsToDAC is the swap's backlight value for a brightness in nits,
// clamped to [MinNits, MaxNits].
func NitsToDAC(nits int) uint32 {
	switch {
	case nits <= MinNits:
		return 16 * blPart1[0]
	case nits >= MaxNits:
		nits = MaxNits
	case nits == maxPart1:
		return 16 * blPart1[len(blPart1)-1]
	case nits == minPart2:
		return 16 * blPart2[0]
	}
	switch {
	case nits < maxPart1:
		return 16 * interpolate(nits, MinNits, maxPart1, blPart1[:])
	case nits > minPart2:
		return 16 * interpolate(nits, minPart2, 510, blPart2[:])
	}
	return 16 * interpolate(nits, maxPart1, minPart2, blPart12[:])
}
