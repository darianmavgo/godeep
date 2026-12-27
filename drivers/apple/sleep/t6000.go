// Package sleep provides an opt-in Suspend-to-RAM (S2R) deep sleep framework
// for Apple M1 Pro (t6000), following Aurora Silicon's sleep-t6000.h
// (MIT-licensed). Normal boots never enter S2R automatically: callers must
// pass godeep.s2r on bootargs or explicitly invoke EnterDeepSleep with force.
package sleep

// Per-core power-down controls (Firestorm / Icestorm sysregs).
const (
	CYCDisableWFIRet uint64 = 1 << 0
	CYCFIQMode       uint64 = 3 << 20
	CYCIRQMode       uint64 = 3 << 22
	CYCWFIMode       uint64 = 3 << 24

	ACCPwrDnSRM      uint64 = 3 << 13
	ACCDisL2Flush    uint64 = 3 << 15
	ACCTrainDownLink uint64 = 3 << 17
	ACCPowerDownCPM  uint64 = 3 << 25
	ACCDisPIOWFI     uint64 = 1 << 32
	ACCDeepSleep     uint64 = 1 << 34
)

// Watchdog durations armed across sleep entry and resume (WD1).
const (
	WDTWakeSecs   = 170
	WDTResumeSecs = 90
)

// Wake mask/status register block (205 valid wake sources across 7 words).
const (
	WakeMaskOff      = 0x08
	WakeStatusOff    = 0x24
	WakeWords        = 7
	WakeLastWordMask = uint32((1 << 13) - 1)
	WakeMaxSources   = (WakeWords-1)*32 + 13
)

// Cluster power-state table indices on t6000.
const (
	NumClusters = 9

	ClusterEACC    = 0
	ClusterPACC0   = 1
	ClusterPACC1   = 2
	ClusterANE0    = 3
	ClusterAFR     = 5
	ClusterDisplay = 6
	ClusterAVEMSR  = 8

	ClustersCPU   = uint32((1 << ClusterEACC) | (1 << ClusterPACC0) | (1 << ClusterPACC1))
	ClustersValid = ClustersCPU | uint32((1<<ClusterANE0)|(1<<ClusterAFR)|(1<<ClusterDisplay)|(1<<ClusterAVEMSR))

	ClusterPSTargetMask uint32 = 0xf
	ClusterPSBusy       uint32 = 1 << 4
)

// ACC0..2 CPU complex registers and DVFS values.
const (
	NumACCs = 3

	ACCDVFSCmd     uint64 = 0x00020
	ACCDVFSAPSCOff uint64 = 1 << 22
	ACCDVFSBusy    uint64 = 1 << 7
	ACCDVFSRelock  uint64 = 0x100101
	ACCDVFSAPSC    uint64 = 0x40000500101
	ACCAPSCSnooze  uint64 = 0x000f8
	ACCPerfCtl     uint64 = 0x00660
	ACCPerfEn      uint64 = 0x15
	ACCLLCThrtl    uint64 = 0x20240
	ACCAMXThrtl    uint64 = 0x20250
	ACCThrtlEn     uint64 = 1 << 63
	ACCEnergyCtl   uint64 = 0x28080
	ACCEnergyEn    uint64 = (1 << 63) | (1 << 61)
	ACCPPTThrtl    uint64 = 0x28400
)

// CLKGEN mux and PLL0 control bits.
const (
	ClkgenMuxOn      uint32 = 1 << 31
	ClkgenMuxBusy    uint32 = 1 << 30
	ClkgenMuxSelMask uint32 = 0xf << 24

	PLLOn          uint32 = 1 << 0
	PLLOffOK       uint32 = 1 << 1
	PLLOffModeMask uint32 = 7 << 3
	PLLBusy        uint32 = 1 << 31
)

// clkgenParkOffsets are muxes parked onto the reference clock before PLL0 off.
var clkgenParkOffsets = []uint64{0x164, 0x16c, 0x168, 0x15c, 0x170}

// clkgenOffOffsets are muxes disabled at sleep commit.
var clkgenOffOffsets = []uint64{0x98, 0x9c, 0xa0, 0xa4}

// DCS (DRAM clock state) and AMCC0..3 registers.
const (
	DCSPsTargetMask uint32 = 0xf
	DCSPsBusy       uint32 = 1 << 31
	DCSPsStep       uint32 = 7
	DCSPsSleep      uint32 = 5

	NumAMCCs    = 4
	SLCWays     = 0x1c00
	SLCStatus   = 0x1c04
	SLCPlanes   = 4
	SLCStride   = 0x40000
	AMCCBcast   = 0x10000c
	DCSPerAMCC  = 4
	DCSCtl      = 0x10
	DCSCtlLP    = uint32((1 << 12) | (1 << 8))
)

// DCSBlock returns the byte offset of DCS control block k inside an AMCC.
func DCSBlock(k int) uint64 { return 0x200000 * uint64(k+1) }

// RegStep describes one masked 32-bit register operation in an S2R sequence.
type RegStep struct {
	Offset uint64
	Mask   uint32
	Value  uint32
}

// PLLOffSequence returns the exact 3-step t6000 PLL0 shutdown sequence:
// off mode 3, off allowed, then clear enable.
func PLLOffSequence() []RegStep {
	return []RegStep{
		{Offset: 0, Mask: PLLOffModeMask, Value: 3 << 3},
		{Offset: 0, Mask: PLLOffOK, Value: PLLOffOK},
		{Offset: 0, Mask: PLLOn, Value: 0},
	}
}

// CLKGENParkSequence returns the mux offsets to park on reference clock
// followed by those to gate off at commit.
func CLKGENParkSequence() (park []uint64, gateOff []uint64) {
	return append([]uint64(nil), clkgenParkOffsets...), append([]uint64(nil), clkgenOffOffsets...)
}

// DCSStepSequence returns the DRAM clock performance states stepped through
// during entry (7 -> 5) and exit (5 -> 7).
func DCSStepSequence(entering bool) []uint32 {
	if entering {
		return []uint32{DCSPsStep, DCSPsSleep}
	}
	return []uint32{DCSPsSleep, DCSPsStep}
}

// WakeMaskFromSources encodes a list of t6000 wake source IDs (0..204) into
// the 7 wake-mask words, ignoring out-of-range IDs and masking word 6.
func WakeMaskFromSources(ids []int) [WakeWords]uint32 {
	var out [WakeWords]uint32
	for _, id := range ids {
		if id < 0 || id >= WakeMaxSources {
			continue
		}
		out[id/32] |= 1 << uint(id%32)
	}
	out[WakeWords-1] &= WakeLastWordMask
	return out
}

// SavedState captures register state saved before S2R entry and restored on wake.
type SavedState struct {
	WakeMask [WakeWords]uint32
	ACCDVFS  [NumACCs]uint64
	ACCPerf  [NumACCs]uint64
}

// PreflightReport summarizes whether this Mac is ready for opt-in S2R.
type PreflightReport struct {
	Enabled   bool
	Ready     bool
	PMGR      uint64
	PMGREast  uint64
	PMGRMini  uint64
	MCC       uint64
	WDT       uint64
	AIC       uint64
	SMC       uint64
	ACCs      [NumACCs]uint64
	Missing   []string
	Hooks     []string
	Warning   string
}
