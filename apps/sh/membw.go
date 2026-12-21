package sh

import (
	"context"
	"encoding/binary"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"godeep/kernel/dev"
	"godeep/kernel/gpu"
)

// memBWCPUFreq is the optional subset of drivers/apple/cpufreq.CPUFreq used
// by TestMemBW to report per-cluster (E-core vs P-core) clocks and memory state.
type memBWCPUFreq interface {
	CoreID() int
	EfficientCores() int
	MemoryState() uint64
	ClusterSummary() string
}

// memBWCoreRegs is an optional extension of memBWCPUFreq returning the calling
// core's memory/prefetch control registers (SCTLR_EL1, TCR_EL1, MAIR_EL1, HID5).
type memBWCoreRegs interface {
	CoreRegs() string
}

type copyDiag struct {
	core       int
	copyStd    float64 // Go copy(dst, src) same-alignment
	copyOff128 float64 // Go copy(dst[128:], src) 128B non-aliasing offset
	copyUnroll float64 // 64B load-then-store unrolled loop
	copyAlign  float64 // 128B load-then-store unrolled loop on 128B-aligned non-aliasing slices
	regs       string
}

func formatCopyDiag(label string, d copyDiag) string {
	s := fmt.Sprintf("%s copy-diag (c%d): copy %.1f, off128 %.1f, unroll64 %.1f, align128 %.1f GB/s",
		label, d.core, d.copyStd, d.copyOff128, d.copyUnroll, d.copyAlign)
	if d.regs != "" {
		s += " [" + d.regs + "]"
	}
	return s
}

type coreBW struct {
	core   int
	read   float64 // GB/s
	copy   float64 // GB/s
	moved  bool
}

type clusterStats struct {
	count   int
	readMin float64
	readMax float64
	readSum float64
	copyMin float64
	copyMax float64
	copySum float64
}

func (s *clusterStats) add(r, c float64) {
	if s.count == 0 {
		s.readMin, s.readMax = r, r
		s.copyMin, s.copyMax = c, c
	} else {
		s.readMin = min(s.readMin, r)
		s.readMax = max(s.readMax, r)
		s.copyMin = min(s.copyMin, c)
		s.copyMax = max(s.copyMax, c)
	}
	s.readSum += r
	s.copySum += c
	s.count++
}

func (s clusterStats) format(label string) string {
	if s.count == 0 {
		return ""
	}
	return fmt.Sprintf("%s (%d cores): read %.1f..%.1f (avg %.1f) GB/s, copy %.1f..%.1f (avg %.1f) GB/s",
		label, s.count,
		s.readMin, s.readMax, s.readSum/float64(s.count),
		s.copyMin, s.copyMax, s.copySum/float64(s.count))
}

var memBWSink atomic.Uint64

// memBWRead loads one 64-bit word per 64 bytes across b to measure sequential
// DRAM read bandwidth without store traffic.
func memBWRead(b []byte) uint64 {
	var a, c, d, e uint64
	for ; len(b) >= 256; b = b[256:] {
		a += binary.LittleEndian.Uint64(b)
		c += binary.LittleEndian.Uint64(b[64:])
		d += binary.LittleEndian.Uint64(b[128:])
		e += binary.LittleEndian.Uint64(b[192:])
	}
	return a + c + d + e
}

// memBWCopy64 copies src to dst in 64-byte load-then-store blocks (8x uint64
// loads followed by 8x uint64 stores) to compare against Go runtime.memmove's
// interleaved 16-byte LDP/STP loop.
func memBWCopy64(dst, src []byte) {
	n := min(len(dst), len(src)) &^ 63
	for i := 0; i < n; i += 64 {
		s := src[i : i+64 : i+64]
		d := dst[i : i+64 : i+64]
		v0 := binary.LittleEndian.Uint64(s[0:8])
		v1 := binary.LittleEndian.Uint64(s[8:16])
		v2 := binary.LittleEndian.Uint64(s[16:24])
		v3 := binary.LittleEndian.Uint64(s[24:32])
		v4 := binary.LittleEndian.Uint64(s[32:40])
		v5 := binary.LittleEndian.Uint64(s[40:48])
		v6 := binary.LittleEndian.Uint64(s[48:56])
		v7 := binary.LittleEndian.Uint64(s[56:64])
		binary.LittleEndian.PutUint64(d[0:8], v0)
		binary.LittleEndian.PutUint64(d[8:16], v1)
		binary.LittleEndian.PutUint64(d[16:24], v2)
		binary.LittleEndian.PutUint64(d[24:32], v3)
		binary.LittleEndian.PutUint64(d[32:40], v4)
		binary.LittleEndian.PutUint64(d[40:48], v5)
		binary.LittleEndian.PutUint64(d[48:56], v6)
		binary.LittleEndian.PutUint64(d[56:64], v7)
	}
}

// memBWCopy128 copies src to dst in 128-byte load-then-store blocks (16x uint64
// loads followed by 16x uint64 stores), matching Firestorm's 128-byte L2 cache line.
func memBWCopy128(dst, src []byte) {
	n := min(len(dst), len(src)) &^ 127
	for i := 0; i < n; i += 128 {
		s := src[i : i+128 : i+128]
		d := dst[i : i+128 : i+128]
		v0 := binary.LittleEndian.Uint64(s[0:8])
		v1 := binary.LittleEndian.Uint64(s[8:16])
		v2 := binary.LittleEndian.Uint64(s[16:24])
		v3 := binary.LittleEndian.Uint64(s[24:32])
		v4 := binary.LittleEndian.Uint64(s[32:40])
		v5 := binary.LittleEndian.Uint64(s[40:48])
		v6 := binary.LittleEndian.Uint64(s[48:56])
		v7 := binary.LittleEndian.Uint64(s[56:64])
		v8 := binary.LittleEndian.Uint64(s[64:72])
		v9 := binary.LittleEndian.Uint64(s[72:80])
		v10 := binary.LittleEndian.Uint64(s[80:88])
		v11 := binary.LittleEndian.Uint64(s[88:96])
		v12 := binary.LittleEndian.Uint64(s[96:104])
		v13 := binary.LittleEndian.Uint64(s[104:112])
		v14 := binary.LittleEndian.Uint64(s[112:120])
		v15 := binary.LittleEndian.Uint64(s[120:128])
		binary.LittleEndian.PutUint64(d[0:8], v0)
		binary.LittleEndian.PutUint64(d[8:16], v1)
		binary.LittleEndian.PutUint64(d[16:24], v2)
		binary.LittleEndian.PutUint64(d[24:32], v3)
		binary.LittleEndian.PutUint64(d[32:40], v4)
		binary.LittleEndian.PutUint64(d[40:48], v5)
		binary.LittleEndian.PutUint64(d[48:56], v6)
		binary.LittleEndian.PutUint64(d[56:64], v7)
		binary.LittleEndian.PutUint64(d[64:72], v8)
		binary.LittleEndian.PutUint64(d[72:80], v9)
		binary.LittleEndian.PutUint64(d[80:88], v10)
		binary.LittleEndian.PutUint64(d[88:96], v11)
		binary.LittleEndian.PutUint64(d[96:104], v12)
		binary.LittleEndian.PutUint64(d[104:112], v13)
		binary.LittleEndian.PutUint64(d[112:120], v14)
		binary.LittleEndian.PutUint64(d[120:128], v15)
	}
}

func memBWBest(bytes int, reps int, fn func()) float64 {
	var best float64
	for range reps {
		t0 := time.Now()
		fn()
		ns := max(int64(1), time.Since(t0).Nanoseconds())
		best = max(best, float64(bytes)/float64(ns))
	}
	return best
}

// summarizeCoreBW aggregates per-core results into E-core and P-core cluster
// summaries (when efficient > 0) plus a sorted per-core detail line.
func summarizeCoreBW(results []coreBW, efficient int) (lines []string) {
	sorted := slices.Clone(results)
	slices.SortFunc(sorted, func(a, b coreBW) int { return a.core - b.core })

	var eStats, pStats, allStats clusterStats
	perCore := make([]string, 0, len(sorted))
	for _, r := range sorted {
		allStats.add(r.read, r.copy)
		tag := ""
		if efficient > 0 && r.core >= 0 {
			if r.core < efficient {
				eStats.add(r.read, r.copy)
				tag = "E"
			} else {
				pStats.add(r.read, r.copy)
				tag = "P"
			}
		}
		moved := ""
		if r.moved {
			moved = "*"
		}
		if r.core >= 0 {
			perCore = append(perCore, fmt.Sprintf("c%d%s:%.1f/%.1f%s", r.core, tag, r.read, r.copy, moved))
		} else {
			perCore = append(perCore, fmt.Sprintf("w:%.1f/%.1f", r.read, r.copy))
		}
	}
	if efficient > 0 {
		if s := eStats.format("E-cluster"); s != "" {
			lines = append(lines, s)
		}
		if s := pStats.format("P-cluster"); s != "" {
			lines = append(lines, s)
		}
	} else if s := allStats.format("single-core"); s != "" {
		lines = append(lines, s)
	}
	if len(perCore) > 0 {
		lines = append(lines, "per-core read/copy GB/s: "+strings.Join(perCore, " "))
	}
	return lines
}

// testMemBW is a fast (<2s) single-core, per-cluster (E-core vs P-core), and
// multi-core sequential DRAM bandwidth test (read, copy, clear).
func testMemBW(ctx context.Context, env Env) error {
	const (
		bufSize    = 32 << 20 // 32 MiB (> M1 Pro 12 MiB L2 and 24 MiB SLC)
		perCoreSz  = 16 << 20 // 16 MiB per-core turn so 10 cores finish in <200ms
		streamReps = 3
		coreReps   = 2
	)
	if err := ctx.Err(); err != nil {
		return err
	}

	var cf memBWCPUFreq
	if env.Dev != nil {
		for _, s := range env.Dev.List() {
			if s.Compatible == "godeep,cpufreq" && s.State == dev.Ready {
				if c, ok := s.Service.(memBWCPUFreq); ok {
					cf = c
					break
				}
			}
		}
	}

	// Large allocations (>32 KiB) are 8 KiB page-aligned in Go's runtime, so
	// src[0] and dst[0] are both 128-byte aligned and alias mod 16 KiB; +128
	// headroom lets copy-off128 / align128 break 4K/16K aliasing while staying
	// 128-byte aligned.
	srcRaw := make([]byte, bufSize+128)
	dstRaw := make([]byte, bufSize+128)
	src := srcRaw[:bufSize]
	dst := dstRaw[:bufSize]
	dstOff128 := dstRaw[128 : 128+perCoreSz]
	// Touch every page once so backing memory is resident and warm up the
	// cpufreq governor (25 ms demand window) when present.
	for i := 0; i < len(srcRaw); i += 4096 {
		srcRaw[i] = byte(i>>12) | 1
		dstRaw[i] = 1
	}
	if cf != nil {
		warmEnd := time.Now().Add(60 * time.Millisecond)
		for time.Now().Before(warmEnd) && ctx.Err() == nil {
			memBWSink.Add(memBWRead(src[:perCoreSz]))
		}
	}

	// 1. Single-core 32 MiB sequential read, copy, clear.
	read1 := memBWBest(bufSize, streamReps, func() { memBWSink.Add(memBWRead(src)) })
	copy1 := memBWBest(bufSize, streamReps, func() { copy(dst, src) })
	clear1 := memBWBest(bufSize, streamReps, func() { clear(dst) })

	// 2. Per-core isolated measurement (E-core vs P-core breakdown) plus
	// copy-variant & control-register diagnostics on one E-core and one P-core.
	n := max(1, runtime.GOMAXPROCS(0))
	results := make([]coreBW, n)
	eff := 0
	if cf != nil {
		eff = cf.EfficientCores()
	}
	var regReader memBWCoreRegs
	if r, ok := cf.(memBWCoreRegs); ok {
		regReader = r
	}
	var eDiag, pDiag copyDiag
	var hasEDiag, hasPDiag bool
	var arrived, turn atomic.Int32
	gpu.ParallelStrips(n, func(_, i int) {
		arrived.Add(1)
		for int(arrived.Load()) < n {
		}
		for int(turn.Load()) != i {
		}
		at := -1
		if cf != nil {
			at = cf.CoreID()
		}
		r := memBWBest(perCoreSz, coreReps, func() { memBWSink.Add(memBWRead(src[:perCoreSz])) })
		c := memBWBest(perCoreSz, coreReps, func() { copy(dst[:perCoreSz], src[:perCoreSz]) })

		wantE := eff > 0 && at >= 0 && at < eff && !hasEDiag
		wantP := (eff > 0 && at >= eff && !hasPDiag) || (eff == 0 && !hasPDiag)
		if wantE || wantP {
			d := copyDiag{
				core:       at,
				copyStd:    c,
				copyOff128: memBWBest(perCoreSz, coreReps, func() { copy(dstOff128, src[:perCoreSz]) }),
				copyUnroll: memBWBest(perCoreSz, coreReps, func() { memBWCopy64(dst[:perCoreSz], src[:perCoreSz]) }),
				copyAlign:  memBWBest(perCoreSz, coreReps, func() { memBWCopy128(dstOff128, src[:perCoreSz]) }),
			}
			if regReader != nil {
				d.regs = regReader.CoreRegs()
			}
			if wantE {
				eDiag, hasEDiag = d, true
			} else {
				pDiag, hasPDiag = d, true
			}
		}

		moved := cf != nil && cf.CoreID() != at
		results[i] = coreBW{core: at, read: r, copy: c, moved: moved}
		turn.Add(1)
	})

	// 3. Multi-core aggregate 32 MiB sequential read & copy across all cores.
	strip := (bufSize / n) &^ 255
	totalBytes := strip * n
	readN := memBWBest(totalBytes, streamReps, func() {
		gpu.ParallelStrips(n, func(_, i int) {
			memBWSink.Add(memBWRead(src[i*strip : (i+1)*strip]))
		})
	})
	copyN := memBWBest(totalBytes, streamReps, func() {
		gpu.ParallelStrips(n, func(_, i int) {
			copy(dst[i*strip:(i+1)*strip], src[i*strip:(i+1)*strip])
		})
	})

	var lines []string
	if cf != nil {
		lines = append(lines, fmt.Sprintf("clocks: %s; pmp mem state %#x", cf.ClusterSummary(), cf.MemoryState()))
	}
	lines = append(lines, fmt.Sprintf("1-core 32 MB: read %.1f, copy %.1f, clear %.1f GB/s", read1, copy1, clear1))
	lines = append(lines, summarizeCoreBW(results, eff)...)
	if hasEDiag {
		lines = append(lines, formatCopyDiag("E-core", eDiag))
	}
	if hasPDiag {
		label := "P-core"
		if eff == 0 {
			label = "core"
		}
		lines = append(lines, formatCopyDiag(label, pDiag))
	}
	lines = append(lines, fmt.Sprintf("%d-core 32 MB: read %.1f, copy %.1f GB/s", n, readN, copyN))

	if read1 <= 0 || copy1 <= 0 || readN <= 0 || copyN <= 0 {
		return fmt.Errorf("invalid bandwidth measurement:\n%s", strings.Join(lines, "\n"))
	}
	return passed{strings.Join(lines, "\n")}
}
