package v8

import "math/rand/v2"

// SetRandomSeed fixes the Math.random sequence, as V8's --random-seed does.
func (iso *Isolate) SetRandomSeed(seed uint64) {
	iso.randSeed = seed
	iso.randS0, iso.randS1 = 0, 0
}

func murmur3(h uint64) uint64 {
	h ^= h >> 33
	h *= 0xFF51AFD7ED558CCD
	h ^= h >> 33
	h *= 0xC4CEB9FE1A85EC53
	h ^= h >> 33
	return h
}

// mathRandom is V8's xorshift128+ Math.random.
func (iso *Isolate) mathRandom() float64 {
	if iso.randS0 == 0 && iso.randS1 == 0 {
		seed := iso.randSeed
		if seed == 0 {
			seed = rand.Uint64()
		}
		iso.randS0 = murmur3(seed)
		iso.randS1 = murmur3(^seed)
		if iso.randS0 == 0 && iso.randS1 == 0 {
			iso.randS0 = 1
		}
	}
	s1 := iso.randS0
	s0 := iso.randS1
	iso.randS0 = s0
	s1 ^= s1 << 23
	s1 ^= s1 >> 17
	s1 ^= s0
	s1 ^= s0 >> 26
	iso.randS1 = s1
	return float64((s0+s1)>>11) / (1 << 53)
}
