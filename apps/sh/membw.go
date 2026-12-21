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

	src := make([]byte, bufSize)
	dst := make([]byte, bufSize)
	// Touch every page once so backing memory is resident and warm up the
	// cpufreq governor (25 ms demand window) when present.
	for i := 0; i < len(src); i += 4096 {
		src[i] = byte(i>>12) | 1
		dst[i] = 1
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

	// 2. Per-core isolated measurement (E-core vs P-core breakdown).
	n := max(1, runtime.GOMAXPROCS(0))
	results := make([]coreBW, n)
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
	eff := 0
	if cf != nil {
		eff = cf.EfficientCores()
	}
	lines = append(lines, summarizeCoreBW(results, eff)...)
	lines = append(lines, fmt.Sprintf("%d-core 32 MB: read %.1f, copy %.1f GB/s", n, readN, copyN))

	if read1 <= 0 || copy1 <= 0 || readN <= 0 || copyN <= 0 {
		return fmt.Errorf("invalid bandwidth measurement:\n%s", strings.Join(lines, "\n"))
	}
	return passed{strings.Join(lines, "\n")}
}
