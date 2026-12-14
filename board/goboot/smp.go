//go:build godeep && arm64 && goboot

package goboot

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"godeep/kernel/mmio"
	"godeep/pkg/goboot/cpuinit"
	"godeep/pkg/goboot/smp"
	"godeep/pkg/goboot/sysreg"
)

// SMP memory, in the non-cacheable DMA region so the secondaries (MMU off
// at first), the boot core and later the kernel (which maps GoBoot's
// region Normal-NC too: board/applem1 mapAboveExec) all see one view.
const (
	RESET_PAGE  = DMA_BASE + 0x2000 // RVBAR target, 4 KB aligned
	SMP_PARAMS  = DMA_BASE + 0x3000 // smp_arm64.s P_*
	CPU_PROG_P  = DMA_BASE + 0x4000
	CPU_PROG_E  = DMA_BASE + 0x4800
	SPIN_TABLES = DMA_BASE + 0x5000 // struct spin_table x MaxCPUs, 64 bytes each
	SEC_STACKS  = DMA_BASE + 0x10000
	SEC_STACK   = 0x4000

	// DMA_FREE is where drivers' buffers may start (phase 4 on).
	DMA_FREE = DMA_BASE + 0x100000
)

// spin_table offsets (m1n1 smp.c); cpu-release-addr points at target.
const (
	SpinMPIDR  = 0
	SpinFlag   = 8
	SpinTarget = 16
	SpinRetval = 56
	SpinSize   = 64
)

func secondaryEntryPC() uint64 // smp_arm64.s: the entry's link address

func readMMU() (ttbr, tcr, mair, sctlr uint64)
func sev()
func sysregRead(idx uint64) uint64
func sysregWrite(idx, v uint64)

// Bus is physical memory and MMIO through the identity map: every GoBoot
// package takes it as its mmio.Regs64.
func Bus() mmio.Regs64 { return mmio.Window{} }

// InitBootCPU runs this core's CPU program (m1n1 init_cpu, chickens) and
// returns what it ran, for the log.
func InitBootCPU() (part, rev int, ecore bool, n int, err error) {
	midr := sysregRead(uint64(sysreg.Find("MIDR_EL1")))
	mpidr := sysregRead(uint64(sysreg.Find("MPIDR_EL1")))
	part, rev, ecore = cpuinit.Part(midr), cpuinit.Rev(midr), cpuinit.IsECore(mpidr)
	p, err := cpuinit.Program(part, rev, ecore)
	if err != nil {
		return part, rev, ecore, 0, err
	}
	cpuinit.Apply(p, mpidr,
		func(i sysreg.Index) uint64 { return sysregRead(uint64(i)) },
		func(i sysreg.Index, v uint64) { sysregWrite(uint64(i), v) })
	return part, rev, ecore, len(p), nil
}

// SpinTable is core idx's spin table address; kboot puts SpinTable(i) +
// SpinTarget in its cpu-release-addr.
func SpinTable(idx int) uint64 { return SPIN_TABLES + uint64(idx)*SpinSize }

// StartSecondaries starts every core but the boot core into the spin table
// (smp_start_secondaries). rev is the P cores' MIDR revision as the boot core
// sees it if it is one, else read per core type from the program tables.
func StartSecondaries(t *smp.Table, log func(string)) (started []int, err error) {
	bus := Bus()
	midr := sysregRead(uint64(sysreg.Find("MIDR_EL1")))
	rev := cpuinit.Rev(midr)
	progP, err := cpuinit.Program(cpuinit.PartT6000Firestorm, rev, false)
	if err != nil {
		return nil, err
	}
	progE, err := cpuinit.Program(cpuinit.PartT6000Icestorm, rev, true)
	if err != nil {
		return nil, err
	}
	pb, eb := cpuinit.Encode(progP), cpuinit.Encode(progE)
	if len(pb) > 0x800 || len(eb) > 0x800 {
		return nil, errors.New("goboot: CPU program too long")
	}
	copy(Phys(CPU_PROG_P, 0x800), pb)
	copy(Phys(CPU_PROG_E, 0x800), eb)
	clear(Phys(SPIN_TABLES, smp.MaxCPUs*SpinSize))

	ttbr, tcr, mair, sctlr := readMMU()
	hcr := sysregRead(uint64(sysreg.Find("HCR_EL2")))
	p := Phys(SMP_PARAMS, 0x100)
	le := binary.LittleEndian
	for i, v := range []uint64{ttbr, tcr, mair, sctlr, hcr, CPU_PROG_P, CPU_PROG_E, SPIN_TABLES, SEC_STACKS, SEC_STACK, 0} {
		le.PutUint64(p[8*i:], v)
	}
	// Reset page: ldr x16, #8; br x16; .quad secondaryEntry
	r := Phys(RESET_PAGE, 16)
	le.PutUint32(r[0:], 0x58000050)
	le.PutUint32(r[4:], 0xd61f0200)
	le.PutUint64(r[8:], secondaryEntryPC())
	dsb()

	// The boot core's own reset lands here too.
	le.PutUint64(Phys(SpinTable(t.Boot), 8), sysregRead(uint64(sysreg.Find("MPIDR_EL1")))&0xffffff)
	le.PutUint64(Phys(SpinTable(t.Boot)+SpinFlag, 8), 1)
	t.LockBootVector(bus, RESET_PAGE)

	for _, c := range t.CPUs {
		if c.Running {
			continue
		}
		le.PutUint64(p[80:], uint64(c.Index)) // P_TARGET
		dsb()
		if err := t.Start(bus, c, RESET_PAGE); err != nil {
			return started, err
		}
		flag := Phys(SpinTable(c.Index)+SpinFlag, 8)
		deadline := time.Now().Add(100 * time.Millisecond)
		for le.Uint64(flag) == 0 && time.Now().Before(deadline) {
		}
		if le.Uint64(flag) == 0 {
			log(fmt.Sprintf("smp: cpu %d (%d:%d:%d) didn't come up\n", c.Index, c.Die, c.Cluster, c.Core))
			err = fmt.Errorf("smp: cpu %d failed", c.Index)
			continue
		}
		started = append(started, c.Index)
	}
	return started, err
}

// Remap rebuilds the page tables up to ramEnd (full DRAM including iBoot's
// carve-outs above boot_args.mem_size, such as /chosen/boot-object-manifests)
// with holes left unmapped (the MCC's TrustZone carveouts, which m1n1 also
// unmaps: a speculative access there is a fault the CPU can't recover from).
// Call before StartSecondaries: secondaries use the tables live at that point.
func Remap(ramEnd uint64, holes [][2]uint64) error {
	physBase := read64(BOOTARGS_COPY + 16)
	memEnd := physBase + read64(BOOTARGS_COPY+24)
	if ramEnd > memEnd && ramEnd <= 1<<41 {
		memEnd = ramEnd
	}
	fbBase := read64(BOOTARGS_COPY + 40)
	fbEnd := fbBase + read64(BOOTARGS_COPY+56)*read64(BOOTARGS_COPY+72)
	// New tables after the live ones in the arena: the walker keeps using
	// the old ones until the switch.
	return buildTables(pt.ArenaNext, pt.ArenaEnd, memEnd, fbBase, fbEnd, holes)
}
func dsb()
