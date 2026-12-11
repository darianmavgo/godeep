// Package smp is the CPU table GoBoot starts secondary cores from (m1n1
// src/smp.c smp_init, smp_start_cpu), for t6000: cores from the ADT's
// /cpus, each one's implementation register (RVBAR, written with the reset
// vector) and the PMGR CPU start registers.
package smp

import (
	"errors"
	"fmt"

	"godeep/kernel/adt"
	"godeep/kernel/mmio"
	"godeep/pkg/goboot/adtx"
)

// MaxCPUs bounds cpu-id (m1n1 smp_asm.h MAX_CPUS).
const MaxCPUs = 32

// cpuStartOff is CPU_START_OFF_T8103, which t6000 uses (smp.c).
const cpuStartOff = 0x54000

// PMGRDieOffset is the distance between dies' PMGR blocks (pmgr.h).
const PMGRDieOffset = 0x2000000000

// RVBAR fields of a core's implementation register.
const (
	RVBARLock = 1 << 0
	RVBARAddr = 0x0000fffffffff000 // bits 47:12
)

// CPU is one core.
type CPU struct {
	Index   int    // cpu-id: position in the spin table
	Reg     uint32 // ADT reg: core 7:0, cluster 10:8, die 14:11
	Die     int
	Cluster int
	Core    int
	ImplReg uint64 // physical address of its RVBAR / implementation register
	Running bool   // state = "running": the boot core
	Name    string
}

// Table is the SMP setup from the ADT.
type Table struct {
	CPUs      []CPU
	Boot      int    // index of the running core
	StartBase uint64 // pmgr reg[0] + CPU_START_OFF
}

// FromADT reads /cpus and the PMGR base.
func FromADT(root *adt.Node) (*Table, error) {
	pmgr := root.Find("/arm-io/pmgr")
	if pmgr == nil {
		return nil, errors.New("smp: no /arm-io/pmgr")
	}
	pbase, _, err := adtx.Reg(pmgr, "reg", 0)
	if err != nil {
		return nil, fmt.Errorf("smp: pmgr reg: %v", err)
	}
	cpus := root.Find("/cpus")
	if cpus == nil {
		return nil, errors.New("smp: no /cpus")
	}
	armio := root.Find("/arm-io")
	t := &Table{Boot: -1, StartBase: pbase + cpuStartOff}
	seen := map[int]bool{}
	for _, n := range cpus.Children {
		id, ok := adtx.U32(n, "cpu-id")
		if !ok {
			if id, ok = adtx.U32(n, "reg"); !ok {
				continue
			}
		}
		if id >= MaxCPUs || seen[int(id)] {
			return nil, fmt.Errorf("smp: bad or repeated cpu-id %d", id)
		}
		seen[int(id)] = true
		reg, ok := adtx.U32(n, "reg")
		if !ok {
			continue
		}
		c := CPU{
			Index: int(id), Reg: reg, Name: adtx.Str(n, "name"),
			Core: int(reg & 0xff), Cluster: int(reg>>8) & 7, Die: int(reg>>11) & 0xf,
			Running: adtx.Str(n, "state") == "running",
		}
		if impl := adtx.U64s(n, "cpu-impl-reg"); len(impl) >= 1 {
			c.ImplReg = impl[0]
		} else if regs := adtx.U64s(armio, "reg"); len(regs) >= 2*int(id)+3 {
			c.ImplReg = regs[2*int(id)+2]
		} else {
			return nil, fmt.Errorf("smp: cpu %d has no implementation register", id)
		}
		if c.Running {
			if t.Boot >= 0 {
				return nil, errors.New("smp: more than one running CPU in the ADT")
			}
			t.Boot = c.Index
		}
		t.CPUs = append(t.CPUs, c)
	}
	if t.Boot < 0 {
		return nil, errors.New("smp: no running CPU in the ADT")
	}
	return t, nil
}

// StartBit is the core's bit in the cluster-wide start register
// (cpu_start_bit: 4 * cluster + core).
func (c CPU) StartBit() uint32 { return 1 << (4*c.Cluster + c.Core) }

// Start powers a secondary core on so that it resets at vector: the
// implementation register gets vector (which also clears RVBAR_LOCK), then
// the PMGR system start bit and the cluster's core start bit
// (smp_start_cpu). Waiting for it is the caller's.
func (t *Table) Start(bus mmio.Regs64, c CPU, vector uint64) error {
	if vector&^RVBARAddr != 0 {
		return fmt.Errorf("smp: reset vector %#x not 4 KB aligned", vector)
	}
	if c.Running {
		return errors.New("smp: that is the boot core")
	}
	base := t.StartBase + uint64(c.Die)*PMGRDieOffset
	bus.Write64(c.ImplReg, vector)
	bus.Write32(base+0x4, c.StartBit())
	bus.Write32(base+0x8+4*uint64(c.Cluster), 1<<c.Core)
	return nil
}

// LockBootVector sets the boot core's reset vector if it isn't locked yet
// (smp_start_secondaries: a reset of the boot core lands in GoBoot too).
func (t *Table) LockBootVector(bus mmio.Regs64, vector uint64) {
	for _, c := range t.CPUs {
		if c.Running && bus.Read64(c.ImplReg)&RVBARLock == 0 {
			bus.Write64(c.ImplReg, vector)
		}
	}
}
