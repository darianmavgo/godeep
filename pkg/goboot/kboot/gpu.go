package kboot

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"

	"godeep/kernel/adt"
	"godeep/kernel/fdt"
	"godeep/pkg/goboot/adtx"
)

// GPUPerfState is one entry from /arm-io/sgx perf-states or perf-states-sram.
type GPUPerfState struct {
	Freq uint32 // Hz
	Volt uint32 // mV
}

// GPUFacts holds the GPU handoff regions, perf states, and hardware fuse/core
// readings needed to populate /soc/gpu and /reserved-memory/uat-* (m1n1 kboot_gpu.c).
type GPUFacts struct {
	PerfStateCount      uint32
	PerfStateTableCount uint32
	PerfStates          []GPUPerfState
	PerfStatesSRAM      []GPUPerfState
	CoreCount           []uint32  // active cores per cluster
	CoreLeak            []float32 // fuse-derived core leakage per cluster
	SRAMLeak            []float32 // fuse-derived SRAM leakage per cluster
	Handoff             Range
	PageTables          Range
	TTBs                Range
}

// Ready reports whether GPUFacts has all ADT fields and hardware fuse/core
// readings required by setGPU.
func (g *GPUFacts) Ready() bool {
	n := int(g.PerfStateTableCount)
	return g.Handoff.Size > 0 && g.PageTables.Size > 0 && g.TTBs.Size > 0 &&
		g.PerfStateCount > 0 && n > 0 &&
		len(g.PerfStates) == int(g.PerfStateCount)*n &&
		len(g.PerfStatesSRAM) == int(g.PerfStateCount)*n &&
		len(g.CoreCount) >= n && len(g.CoreLeak) >= n && len(g.SRAMLeak) >= n
}

// HasADT reports whether GPUFacts has the ADT regions and perf states (before
// hardware core-count and fuse readings are filled in).
func (g *GPUFacts) HasADT() bool {
	n := int(g.PerfStateTableCount)
	return g.Handoff.Size > 0 && g.PageTables.Size > 0 && g.TTBs.Size > 0 &&
		g.PerfStateCount > 0 && n > 0 &&
		len(g.PerfStates) == int(g.PerfStateCount)*n &&
		len(g.PerfStatesSRAM) == int(g.PerfStateCount)*n
}

// LoadGPUFuses reads count bitfields starting at (base, start) of width bits
// via 32-bit reads (m1n1 load_fuses in kboot_gpu.c).
func LoadGPUFuses(read32 func(addr uint64) uint32, count int, base uint64, start, width uint32, scale, offset float32, flip bool) []float32 {
	out := make([]float32, count)
	if read32 == nil {
		return out
	}
	for i := 0; i < count; i++ {
		base += uint64(start/32) * 4
		start &= 31
		lo := uint64(read32(base))
		hi := uint64(read32(base + 4))
		mask := (uint64(1) << width) - 1
		val := (((hi << 32) | lo) >> start) & mask
		fval := float32(val)*scale + offset
		if flip {
			out[count-i-1] = fval
		} else {
			out[i] = fval
		}
		start += width
	}
	return out
}

// DecodeGPUCoreCountsT6000 unpacks per-cluster active core counts from the
// SGX core mask register at sgx_base + 0xd01500 (t6000: 2 clusters of 8 cores).
func DecodeGPUCoreCountsT6000(coreMask uint32, nclusters int) []uint32 {
	out := make([]uint32, nclusters)
	for i := 0; i < nclusters; i++ {
		out[i] = uint32(bits.OnesCount32(coreMask & 0xff))
		coreMask >>= 8
	}
	return out
}

// AdjustGPULeakage scales per-cluster leakage by active core fraction
// (m1n1 adjust_leakage in kboot_gpu.c).
func AdjustGPULeakage(leak []float32, cores []uint32, maxCores uint32, uncoreFraction float32) {
	for i := range leak {
		uncore := leak[i] * uncoreFraction
		core := leak[i] - uncore
		leak[i] = uncore + (float32(cores[i])/float32(maxCores))*core
	}
}

// CalcGPUPowerT6000 computes per-pstate max power in microwatts for t6000/t6001
// (m1n1 calc_power_t600x in kboot_gpu.c). coreLeak and sramLeak should already
// be adjusted via AdjustGPULeakage.
func CalcGPUPowerT6000(count, nclusters int, core, sram []GPUPerfState, coreCount []uint32, coreLeak, sramLeak []float32) ([]uint32, error) {
	if count <= 0 || nclusters <= 0 {
		return nil, fmt.Errorf("gpu: bad perf state dimensions %dx%d", nclusters, count)
	}
	if len(core) < count*nclusters || len(sram) < count*nclusters {
		return nil, fmt.Errorf("gpu: short perf state tables (%d core, %d sram, want %d)", len(core), len(sram), count*nclusters)
	}
	if len(coreCount) < nclusters || len(coreLeak) < nclusters || len(sramLeak) < nclusters {
		return nil, fmt.Errorf("gpu: short cluster tables (want %d)", nclusters)
	}
	const (
		sSRAM  = float32(4.3547606)
		kSRAM  = float32(0.024927923)
		sCore  = float32(1.48461742)
		kCore  = float32(0.39013552)
		dkCore = float32(1.06975)
		dkSRAM = float32(0.00625)
		imax   = float32(26.0)
	)
	maxPwr := make([]uint32, count)
	for i := 1; i < count; i++ {
		var totalMW uint32
		for j := 0; j < nclusters; j++ {
			idx := j*count + i
			var mw float32
			sv := float32(sram[idx].Volt) / 1000.0
			cv := float32(core[idx].Volt) / 1000.0
			mw += sv * sramLeak[j] * kSRAM * float32(math.Exp(float64(sv*sSRAM)))
			mw += cv * coreLeak[j] * kCore * float32(math.Exp(float64(cv*sCore)))

			sbase := float32(sram[idx].Volt) / 750.0
			mw += dkSRAM * float32(coreCount[j]) * (float32(sram[idx].Freq) / 1e6) * sbase * sbase * sbase

			cbase := float32(core[idx].Volt) / 750.0
			coreVP := cbase * cbase
			if core[idx].Volt >= 750 {
				coreVP *= cbase
			}
			mw += dkCore * float32(coreCount[j]) * (float32(core[idx].Freq) / 1e6) * coreVP

			if limit := imax * float32(core[idx].Volt); mw > limit {
				mw = limit
			}
			totalMW += uint32(mw)
		}
		maxPwr[i] = totalMW * 1000
	}
	return maxPwr, nil
}

// ParseGPUFromADT extracts /arm-io/sgx perf states and UAT handoff regions.
// Core counts and fuse leakages must be read from hardware (or set directly
// in tests) before calling Prepare.
func ParseGPUFromADT(root *adt.Node) (GPUFacts, bool) {
	sgx := root.Find("/arm-io/sgx")
	if sgx == nil {
		return GPUFacts{}, false
	}
	var g GPUFacts
	cnt, ok1 := adtx.U32(sgx, "perf-state-count")
	tcnt, ok2 := adtx.U32(sgx, "perf-state-table-count")
	if !ok1 || !ok2 || cnt == 0 || tcnt == 0 || cnt > 16 || tcnt > 8 {
		return GPUFacts{}, false
	}
	g.PerfStateCount, g.PerfStateTableCount = cnt, tcnt
	parsePS := func(prop string) []GPUPerfState {
		raw, ok := sgx.Prop(prop)
		if !ok || len(raw) != int(cnt*tcnt)*8 {
			return nil
		}
		out := make([]GPUPerfState, cnt*tcnt)
		for i := range out {
			out[i] = GPUPerfState{
				Freq: binary.LittleEndian.Uint32(raw[i*8:]),
				Volt: binary.LittleEndian.Uint32(raw[i*8+4:]),
			}
		}
		return out
	}
	g.PerfStates = parsePS("perf-states")
	g.PerfStatesSRAM = parsePS("perf-states-sram")
	if len(g.PerfStates) == 0 || len(g.PerfStatesSRAM) == 0 {
		return GPUFacts{}, false
	}
	getRegion := func(prefix string) Range {
		b := adtx.U64s(sgx, prefix+"-base")
		s := adtx.U64s(sgx, prefix+"-size")
		if len(b) == 0 || len(s) == 0 {
			return Range{}
		}
		return Range{Base: b[0], Size: s[0]}
	}
	g.Handoff = getRegion("gfx-handoff")
	g.PageTables = getRegion("gfx-shared-region")
	g.TTBs = getRegion("gpu-region")
	return g, g.HasADT()
}

func floatArrayBE(vals []float32) []byte {
	b := make([]byte, 0, 4*len(vals))
	for _, v := range vals {
		b = binary.BigEndian.AppendUint32(b, math.Float32bits(v))
	}
	return b
}

func setGPU(root *fdt.Node, f *Facts, note func(string, ...any)) error {
	g := &f.GPU
	if !g.Ready() {
		return nil
	}
	gpu := alias(root, "gpu")
	if gpu == nil {
		return nil
	}
	nclusters := int(g.PerfStateTableCount)
	count := int(g.PerfStateCount)

	maxPwr, err := CalcGPUPowerT6000(count, nclusters, g.PerfStates, g.PerfStatesSRAM, g.CoreCount, g.CoreLeak, g.SRAMLeak)
	if err != nil {
		return err
	}

	downstream := gpu.Compatible("apple,agx-t6000") || gpu.Compatible("apple,agx-t6001") ||
		gpu.Compatible("apple,agx-t6002") || gpu.Compatible("apple,agx-t8103") ||
		gpu.Compatible("apple,agx-t8112")
	if downstream {
		gpu.Props["apple,core-leak-coef"] = floatArrayBE(g.CoreLeak[:nclusters])
		gpu.Props["apple,sram-leak-coef"] = floatArrayBE(g.SRAMLeak[:nclusters])

		oppPH := gpu.U32s("operating-points-v2")
		if len(oppPH) != 1 {
			return fmt.Errorf("kboot: gpu: operating-points-v2 not found")
		}
		opps := root.ByPhandle(oppPH[0])
		if opps == nil {
			return fmt.Errorf("kboot: gpu: operating-points-v2 phandle %#x not found", oppPH[0])
		}
		if len(opps.Children) != count {
			return fmt.Errorf("kboot: gpu: expected %d operating points, found %d", count, len(opps.Children))
		}
		for i, opp := range opps.Children {
			volts := make([]uint32, nclusters)
			for j := 0; j < nclusters; j++ {
				volts[j] = g.PerfStates[i+j*count].Volt * 1000
			}
			opp.Props["opp-microvolt"] = u32be(volts...)
			opp.Props["opp-hz"] = u64be(uint64(g.PerfStates[i].Freq))
			opp.Props["opp-microwatt"] = u32be(maxPwr[i])
		}
	}

	rm := root.Find("/reserved-memory")
	setRegion := func(name string, r Range) error {
		n := findReservedMem(rm, name)
		if n == nil {
			return fmt.Errorf("kboot: gpu: /reserved-memory/%s not found", name)
		}
		n.Props["status"] = str("okay")
		n.Props["reg"] = u64be(r.Base, r.Size)
		return nil
	}
	if err := setRegion("uat-handoff", g.Handoff); err != nil {
		return err
	}
	if err := setRegion("uat-pagetables", g.PageTables); err != nil {
		return err
	}
	if err := setRegion("uat-ttbs", g.TTBs); err != nil {
		return err
	}

	fw := LookupFirmware(f.IBoot2)
	if fw.Known() {
		compat := fw.GPUCompat()
		if downstream {
			gpu.Props["apple,firmware-version"] = u32be(fw.Num...)
			gpu.Props["apple,firmware-compat"] = u32be(compat.Num...)
		}
		gpu.Props["apple,firmware-abi"] = u32be(compat.Num...)
	}

	note("gpu: %d pstates, %d clusters (cores %v), handoff %#x+%#x", count, nclusters, g.CoreCount, g.Handoff.Base, g.Handoff.Size)
	return nil
}
