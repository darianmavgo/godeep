// Package entropy gathers the boot-time entropy that seeds a board's DRBG
// (crypto/rand, map seeds, SSH keys).
//
// Two sources, both mixed in before any driver or sshd starts:
//
//   - Chosen: the seeds a boot loader leaves in the device tree's /chosen
//     (rng-seed, kaslr-seed), as Linux reads them. m1n1 copies iBoot's
//     random-seed there on the Mac; tools/efiboot/mkdtb writes 64 bytes from
//     the Mac's crypto/rand on every make parallels.
//   - Jitter: timing noise of a memory-walking loop measured with the CPU
//     counter (the idea of Linux's jitterentropy). It needs no help from the
//     boot loader, so it also covers reboots that reuse an old device tree.
//
// Report says what the boot collected; sshd shows it at login.
package entropy

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"sync/atomic"

	"godeep/kernel/fdt"
)

// Chosen mixes /chosen's rng-seed and kaslr-seed into mix, wipes them from
// the parsed tree, and returns how many bytes it found.
func Chosen(root *fdt.Node, mix func([]byte)) int {
	if root == nil {
		return 0
	}
	ch := root.Find("/chosen")
	if ch == nil {
		return 0
	}
	n := 0
	for _, p := range []string{"rng-seed", "kaslr-seed"} {
		if b := ch.Props[p]; len(b) > 0 {
			mix(b)
			n += len(b)
			clear(b)
		}
	}
	return n
}

// JitterSamples is how many timings Jitter takes: a few milliseconds at boot.
const JitterSamples = 4096

// Jitter times JitterSamples rounds of cache-unfriendly memory work with
// counter, hashes every delta into a 32-byte seed and estimates the
// min-entropy the deltas carry (bits, from the most common delta: a
// conservative estimate, capped at 256).
func Jitter(counter func() uint64) (seed []byte, bits int) {
	mem := make([]byte, 1<<20) // larger than L1/L2 slices, so misses vary
	h := sha256.New()
	counts := map[uint64]int{}
	var tmp [8]byte
	idx := uint64(0)
	prev := counter()
	for i := 0; i < JitterSamples; i++ {
		// A walk whose length depends on the data it touches: the time
		// varies with cache, TLB and interrupt state, which is the noise.
		steps := 64 + int(mem[idx]&63)
		for j := 0; j < steps; j++ {
			idx = (idx*6364136223846793005 + 1442695040888963407 + uint64(j)) % uint64(len(mem))
			mem[idx] += byte(i ^ j)
		}
		now := counter()
		d := now - prev
		prev = now
		binary.LittleEndian.PutUint64(tmp[:], d)
		h.Write(tmp[:])
		counts[d]++
	}
	most := 0
	for _, c := range counts {
		most = max(most, c)
	}
	perSample := -math.Log2(float64(most) / JitterSamples)
	bits = int(math.Min(256, perSample*JitterSamples))
	return h.Sum(nil), bits
}

var report atomic.Value // string

// Seed collects both sources into mix and records the report. chosenSeed is
// the result of Chosen (or 0 when the board has no device tree).
func Seed(chosenBytes int, counter func() uint64, mix func([]byte)) string {
	seed, bits := Jitter(counter)
	mix(seed)
	var r string
	switch {
	case chosenBytes >= 32:
		r = fmt.Sprintf("entropy: %d bytes from the boot loader + ~%d bits of CPU jitter", chosenBytes, bits)
	case bits >= 128:
		r = fmt.Sprintf("entropy: ~%d bits of CPU jitter (no boot-loader seed)", bits)
	default:
		r = fmt.Sprintf("WARNING: weak entropy: %d bytes from the boot loader, ~%d bits of CPU jitter: crypto/rand may be predictable", chosenBytes, bits)
	}
	report.Store(r)
	return r
}

// HostOS records that crypto/rand comes from the host operating system
// (the hosted build), which needs no seeding.
func HostOS() { report.Store("entropy: the host OS (crypto/rand)") }

// Report is what Seed recorded, or "" before it ran.
func Report() string {
	r, _ := report.Load().(string)
	return r
}

// Weak reports whether the boot's entropy is below what keys need.
func Weak() bool {
	r := Report()
	return r == "" || r[0] == 'W'
}
