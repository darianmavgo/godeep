package wire

import (
	"math/bits"
	"strings"
)

// The headers that Blink gives a request are in a hash table there
// (HTTPHeaderMap), and go to the network in the table's order. To have the same
// order with whatever headers a script adds, this is that table: WTF::HashTable,
// with DeprecatedCaseFoldingHash, which is rapidhash over the name in UTF-16.

// blinkOrder is the order in which Blink's table has names, which are different
// ones, after they were put in one after the other.
func blinkOrder(names []string) []string {
	table := make([]string, 8) // kMinimumTableSize
	put := func(t []string, name string) {
		mask := uint32(len(t) - 1)
		i := blinkHash(name) & mask
		for n := uint32(1); t[i] != ""; n++ {
			i = (i + n) & mask
		}
		t[i] = name
	}
	for n, name := range names {
		put(table, name)
		if (n+1)*2 >= len(table) { // kMaxLoad
			larger := make([]string, 2*len(table))
			for _, old := range table {
				if old != "" {
					put(larger, old)
				}
			}
			table = larger
		}
	}
	out := make([]string, 0, len(names))
	for _, name := range table {
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}

// blinkHash is HashString24 of a name, which is ASCII, as headers' names are.
func blinkHash(name string) uint32 {
	const s0, s1, s2 = 0x2d358dccaa6c78a5, 0x8bb84b93962eacc9, 0x4b33a62ed433d4a3
	p := strings.ToLower(name)
	mix := func(a, b uint64) uint64 { hi, lo := bits.Mul64(a, b); return hi ^ lo }
	two := func(i int) uint64 { return uint64(p[i]) | uint64(p[i+1])<<16 } // 32 bits of UTF-16
	four := func(i int) uint64 { return two(i) | two(i+2)<<32 }

	n := 2 * len(p) // bytes
	seed := uint64(0xbdd89aa982704029)
	seed ^= mix(seed^s0, s1) ^ uint64(n)
	var a, b uint64
	switch {
	case n > 16:
		at, left := 0, n // at counts letters
		if left > 48 {
			one, other := seed, seed
			for ok := true; ok; ok = left >= 48 {
				seed = mix(four(at)^s0, four(at+4)^seed)
				one = mix(four(at+8)^s1, four(at+12)^one)
				other = mix(four(at+16)^s2, four(at+20)^other)
				at, left = at+24, left-48
			}
			seed ^= one ^ other
		}
		if left > 16 {
			seed = mix(four(at)^s2, four(at+4)^seed^s1)
			if left > 32 {
				seed = mix(four(at+8)^s2, four(at+12)^seed)
			}
		}
		a, b = four(len(p)-8), four(len(p)-4)
	case n >= 4:
		last := len(p) - 2
		delta := (n & 24) >> (n >> 3) / 2
		a, b = two(0)<<32|two(last), two(delta)<<32|two(last-delta)
	case n > 0:
		a = uint64(p[0])
	}
	a ^= s1
	b ^= seed
	hi, lo := bits.Mul64(a, b)
	h := uint32(mix(lo^s0^uint64(n), hi^s1)) & (1<<24 - 1)
	if h == 0 {
		return 0x800000
	}
	return h
}
