//go:build godeep && arm64 && applem1

package applem1

import (
	"fmt"
	"runtime"
	"runtime/godeep"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"godeep/arch/arm64"
	"godeep/kernel/fdt"
)

// Every core of the Mac (M1 Pro: 2 efficiency + 8 performance).
//
// m1n1 starts all cores itself (running its per-core init: chicken bits,
// caches) and parks the others on a spin table, as for Linux: each /cpus
// node says enable-method = "spin-table" with a cpu-release-addr. Writing
// an entry point there and sending SEV releases the core, which jumps to
// it at EL2 with its MMU off. secondaryEntry (smp_arm64.s) drops it to EL1
// like the boot core, loads the boot core's MMU, vectors and event-stream
// setting, marks it alive and waits (WFE) for godeep.Task to hand it an M.
// No PSCI, no GIC: there is nothing else to set up.
//
// Idle is WFE (idle.go); godeep.Wake raises the target's wake flag and sends
// SEV, which ends every core's WFE. The event stream also ends it about
// every 0.7 ms, so a core finds work stolen from another within that even
// without a wake (an idle M sleeps in godeep.Idle until godeep.Wake).
//
// That is how a core starts. Once interrupts are exceptions (irq.go) it
// sleeps in WFI and Wake is an IPI. The AIC2 gives a device interrupt to any
// core that has them on: nothing is routed to a particular one.

const maxCPUs = 16

// read by secondaryEntry before its MMU is on (cleaned to memory first)
var (
	smpBoot  [6]uint64 // TTBR0, TCR, MAIR, SCTLR, VBAR, CNTKCTL
	smpMPIDR [maxCPUs]uint64
)

// Bring-up progress, so a boot that dies releasing a core says how far it
// got (each change goes to the boot log, which survives a reset).
// smpEntered[smpEnteredSlot] gets the raw MPIDR of the last core to reach
// secondaryEntry, stored with its MMU off (straight to memory): the boot
// core cleans that line before any release and never writes it again,
// so no dirty copy of ours can overwrite it. smpStep[slot] is stored once
// the core's MMU is on (coherent): 2 MMU on, 3 alive, 4 got an M, 5 running
// Go (smpStepName).
const smpEnteredSlot = 16 // its cache line lies inside the array

var (
	smpEntered [32]uint64
	smpStep    [maxCPUs]uint32
	smpUp      = make(chan struct{}) // closed when cores started (stable check)
)

var (
	smpTask     [maxCPUs][4]uint64 // per core: pc (mstart, written last), sp, g, unused
	smpIRQStack [maxCPUs]uint64    // per core: top of its IRQ stack, for TPIDR_EL1
	smpAlive    [maxCPUs]uint32
	smpWoken    [maxCPUs]uint32 // godeep.Wake's flag, cleared by the core's idle
	smpN        uint32
	smpNext     uint32
)

// smpInfo describes the cores in use (lsdev idle, the boot banner). It
// changes at run time when `enable smp` starts the other cores.
var smpInfo atomic.Pointer[string]

func setSMPInfo(s string) { smpInfo.Store(&s) }

// defined in smp_arm64.s
func secondaryEntryAddr() uint64
func save_boot_regs(p *[6]uint64)
func dcache_clean(addr, size uint64)
func dcache_civac(addr uint64)
func sev()
func read_mpidr() uint64
func read_core_regs(p *[5]uint64)
func smpStubEntryAddr() uint64

//go:nosplit
func affinity(mpidr uint64) uint64 { return mpidr&0xffffff | (mpidr>>32&0xff)<<32 }

// coreRegsSummary formats the calling core's memory/prefetch control registers
// (SCTLR_EL1, TCR_EL1, MAIR_EL1, and HID5 on Firestorm P-cores).
func coreRegsSummary() string {
	var r [5]uint64
	read_core_regs(&r)
	if r[3]>>16&0xff != 0 {
		return fmt.Sprintf("SCTLR=%#x TCR=%#x MAIR=%#x HID5=%#x", r[0], r[1], r[2], r[4])
	}
	return fmt.Sprintf("SCTLR=%#x TCR=%#x MAIR=%#x", r[0], r[1], r[2])
}

// coreIndex is this core's slot (0: the boot core). Linear search: at
// most 16 entries, and it must not allocate (idle calls it).
//
//go:nosplit
func coreIndex() int {
	a := affinity(read_mpidr())
	n := int(atomic.LoadUint32(&smpN))
	for i := 0; i < n && i < maxCPUs; i++ {
		if smpMPIDR[i] == a {
			return i
		}
	}
	return 0
}

type spinCPU struct {
	aff     uint64
	release uint64
}

func spinTable(root *fdt.Node) (cpus []spinCPU, others int) {
	c := root.Find("/cpus")
	if c == nil {
		return nil, 0
	}
	c.Walk(func(n *fdt.Node) {
		if n.Parent != c || len(n.Strings("device_type")) == 0 || n.Strings("device_type")[0] != "cpu" {
			return
		}
		var reg uint64
		for _, x := range n.U32s("reg") {
			reg = reg<<32 | uint64(x)
		}
		m := n.Strings("enable-method")
		rel := n.U32s("cpu-release-addr")
		if len(m) == 0 || m[0] != "spin-table" || len(rel) != 2 {
			others++
			return
		}
		cpus = append(cpus, spinCPU{aff: affinity(reg), release: uint64(rel[0])<<32 | uint64(rel[1])})
	})
	return cpus, others
}

// smpDefault decides at boot (smpPolicy): every core by default, and
// finishSMP sets GOMAXPROCS to however many come up. godeep.nosmp stays
// on the boot core. godeep.smp and godeep.smp=N override the guard
// against a previous boot that died in SMP bring-up. The shell's
// `enable smp` starts them later when the policy left them off.
func smpDefault(root *fdt.Node) {
	setSMPInfo("1 core")
	if root == nil {
		return
	}
	cpus, others := spinTable(root)
	if len(cpus)+others < 2 {
		return
	}
	start, limit, why := smpPolicy(fdt.Bootargs(root), prevBootLog())
	smpHold = fdt.HasArg(fdt.Bootargs(root), "godeep.smp.hold")
	if start {
		startSMP(root, limit, nil)
		return
	}
	if why == "" {
		why = "smp off"
	}
	setSMPInfo(fmt.Sprintf("1 of %d cores (%s; `enable smp` starts them)", len(cpus)+others, why))
}

// smpStarted: startSMP ran (once only: the cores it released are ours).
var smpStarted atomic.Bool

// startSMP releases the parked cores (at most limit cores in all, the
// boot core included; 0: all) and sets GOMAXPROCS to match. It runs once,
// at boot or from `enable smp`; later calls do nothing. report, if not
// nil, is called before each core's release and with how far it got
// (probe smp saves each to disk before the next step).
func startSMP(root *fdt.Node, limit int, report func(string)) {
	if root == nil || !smpStarted.CompareAndSwap(false, true) {
		return
	}
	cpus, others := spinTable(root)
	if len(cpus)+others < 2 {
		return
	}
	self := affinity(read_mpidr())
	save_boot_regs(&smpBoot)
	smpMPIDR[0] = self
	for i := range smpIRQStack { // read before the core's MMU is on
		smpIRQStack[i] = arm64.CoreIRQStackTop(i)
	}
	dcache_clean(uint64(uintptr(unsafe.Pointer(&smpIRQStack))), uint64(unsafe.Sizeof(smpIRQStack)))
	// no line of smpEntered may sit dirty in our cache once a core can
	// write it with its MMU off
	for a := uint64(uintptr(unsafe.Pointer(&smpEntered))); a < uint64(uintptr(unsafe.Pointer(&smpEntered)))+uint64(unsafe.Sizeof(smpEntered)); a += 64 {
		dcache_civac(a)
	}
	blog(smpMarkReleasing + "\n")
	n := uint32(1)
	var failed []string
	for _, c := range cpus {
		if c.aff == self {
			continue
		}
		if limit > 0 && int(n) >= limit {
			failed = append(failed, fmt.Sprintf("%d held back (godeep.smp=%d)", len(cpus)-int(n), limit))
			break
		}
		if n == maxCPUs {
			failed = append(failed, fmt.Sprintf("%#x: over %d cores", c.aff, maxCPUs))
			continue
		}
		if c.release == 0 {
			failed = append(failed, fmt.Sprintf("%#x: no release address", c.aff))
			continue
		}
		if report != nil {
			report(fmt.Sprintf("core %#x (slot %d, %s): releasing (cpu-release-addr %#x)", c.aff, n, coreKind(c.aff), c.release))
		}
		blog("smp: core ")
		blogHex(c.aff)
		blog(" release at ")
		blogHex(c.release)
		smpMPIDR[n] = c.aff
		// the core looks itself up in smpMPIDR and reads smpBoot with
		// its MMU off: both must be in memory, not just in our cache
		dcache_clean(uint64(uintptr(unsafe.Pointer(&smpBoot))), uint64(unsafe.Sizeof(smpBoot)))
		dcache_clean(uint64(uintptr(unsafe.Pointer(&bootVHE))), uint64(unsafe.Sizeof(bootVHE))) // godeep.el2: stay at EL2
		dcache_clean(uint64(uintptr(unsafe.Pointer(&smpMPIDR))), uint64(unsafe.Sizeof(smpMPIDR)))
		gated := report != nil && smpGateNext.Swap(false)
		if gated {
			smpGateArm() // smpprobe.go
		}
		// release it: the entry point at its cpu-release-addr (in m1n1's
		// memory, mapped non-cacheable), out of every cache, then SEV
		atomic.StoreUint64((*uint64)(unsafe.Pointer(uintptr(c.release))), secondaryEntryAddr())
		dcache_civac(c.release)
		sev()
		if gated {
			smpGateWalk(c.aff, report)
		}
		alive := false
		seen := uint32(0)
		for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
			step := atomic.LoadUint32(&smpStep[n])
			if step == 0 {
				dcache_civac(uint64(uintptr(unsafe.Pointer(&smpEntered[smpEnteredSlot]))))
				if affinity(atomic.LoadUint64(&smpEntered[smpEnteredSlot])) == c.aff {
					step = 1
				}
			}
			if step > seen {
				seen = step
				blog(": " + smpStepName(step))
			}
			if atomic.LoadUint32(&smpAlive[n]) != 0 {
				alive = true
				break
			}
			runtime.Gosched() // from the shell: let the others run meanwhile
		}
		if alive {
			blog(": up\n")
		} else {
			blog(": didn't start\n")
		}
		if report != nil {
			report(fmt.Sprintf("core %#x: %s (last step seen: %s)", c.aff, map[bool]string{true: "up, parked", false: "DIDN'T START"}[alive], smpStepName(seen)))
		}
		if !alive {
			// it may still come up later and wait on its slot: leave the
			// slot (and its MPIDR) to it, and hand it nothing
			failed = append(failed, fmt.Sprintf("%#x: didn't start", c.aff))
			n++
			smpDead |= 1 << (n - 1)
			continue
		}
		n++
	}
	alive := uint32(0)
	for i := uint32(0); i < n; i++ {
		if smpDead&(1<<i) == 0 {
			alive++
		}
	}
	if others > 0 {
		failed = append(failed, fmt.Sprintf("%d cores without a spin table", others))
	}
	if alive < 2 {
		setSMPInfo(fmt.Sprintf("1 of %d cores (%v)", len(cpus)+others, failed))
		blog(smpMarkStable + " (no other core started)\n") // nothing runs there: not a crash risk
		return
	}
	atomic.StoreUint32(&smpN, n)
	atomic.StoreUint32(&smpNext, 1)
	smpAliveN, smpTotal, smpFailed = alive, len(cpus)+others, failed
	if smpHold {
		// godeep.smp.hold: the cores are up and parked (WFE, waiting
		// for an M) but run no Go. If this boot is stable, bring-up is
		// not the problem: `enable smp` then hands them Ms.
		blog("smp: holding ")
		blogDec(uint64(alive - 1))
		blog(" cores parked (godeep.smp.hold)\n")
		setSMPInfo(fmt.Sprintf("1 of %d cores running Go, %d more up and parked (godeep.smp.hold; `enable smp` runs Go on them)",
			smpTotal, alive-1))
		smpHeld.Store(true)
		return
	}
	finishSMP()
}

// smpHold: godeep.smp.hold at boot (smpDefault).
var (
	smpHold   bool
	smpHeld   atomic.Bool
	smpAliveN uint32
	smpTotal  int
	smpFailed []string
)

// finishSMP hands the released cores to the scheduler: Ms on them,
// GOMAXPROCS = cores, the hang monitor on.
func finishSMP() {
	smpHooks()
	blog("smp: GOMAXPROCS ")
	blogDec(uint64(smpAliveN))
	blog("\n")
	runtime.GOMAXPROCS(int(smpAliveN))
	info := fmt.Sprintf("%d of %d cores", smpAliveN, smpTotal)
	if len(smpFailed) > 0 {
		info += fmt.Sprintf(" (%v)", smpFailed)
	}
	setSMPInfo(info)
	close(smpUp)
}

// smpHooks gives the runtime the board's per-core functions, so a larger
// GOMAXPROCS can start Ms on the released cores, and publishes the Icestorm
// E-core bitmask so the scheduler keeps light/idle work off Firestorm P-cores.
func smpHooks() {
	var effMask uint64
	n := int(atomic.LoadUint32(&smpN))
	for i := 0; i < n && i < maxCPUs; i++ {
		if smpDead&(1<<i) == 0 && smpMPIDR[i]>>16&0xff == 0 {
			effMask |= 1 << i
		}
	}
	atomic.StoreUint64(&godeep.EfficientMask, effMask)
	godeep.ProcID = procID
	godeep.Task = task
	godeep.Wake = wake
	startWatch()
}

// coreKind names an M1 Pro core by its MPIDR (this Mac's /cpus: 0x0 and
// 0x1 are icestorm E-cores, 0x101xx and 0x102xx firestorm P-cores in
// clusters 1 and 2).
func coreKind(aff uint64) string {
	if aff>>16&0xff == 0 {
		return fmt.Sprintf("E-core, cluster %d", aff>>8&0xff)
	}
	return fmt.Sprintf("P-core, cluster %d", aff>>8&0xff)
}

// smpDead marks slots whose core didn't start: Task skips them.
var smpDead uint32

// procID is godeep.ProcID, called by minit on each new M's core: that
// core now runs Go (step 5).
//
//go:nosplit
func procID() uint64 {
	i := coreIndex()
	if i > 0 && atomic.LoadUint32(&smpStep[i]) < 5 {
		atomic.StoreUint32(&smpStep[i], 5)
	}
	return uint64(i)
}

// smpSteps lists the cores that haven't reached Go yet ("" if none): an M
// starts on a core only when there's work for it, so early on this is
// normal; long after boot it means a core is stuck.
func smpSteps() string {
	n := int(atomic.LoadUint32(&smpN))
	var out []string
	for i := 1; i < n && i < maxCPUs; i++ {
		if smpDead&(1<<i) != 0 {
			continue
		}
		if st := atomic.LoadUint32(&smpStep[i]); st < 5 {
			out = append(out, fmt.Sprintf("%#x %s", smpMPIDR[i], smpStepName(st)))
		}
	}
	return strings.Join(out, ", ")
}

// task hands an M to the next started core (godeep.Task).
//
//go:nosplit
func task(sp, _, gp, fn unsafe.Pointer) {
	for {
		i := atomic.AddUint32(&smpNext, 1) - 1
		if i >= atomic.LoadUint32(&smpN) {
			for { // more Ms than cores: can't happen with GOMAXPROCS = cores
			}
		}
		if smpDead&(1<<i) != 0 {
			continue
		}
		t := &smpTask[i]
		t[1] = uint64(uintptr(sp))
		t[2] = uint64(uintptr(gp))
		atomic.StoreUint64(&t[0], uint64(uintptr(fn)))
		sev()
		return
	}
}

// wake ends core procid's idle sleep (godeep.Wake): its flag, then an IPI
// if it sleeps in WFI (irq.go), or an event for WFE.
//
//go:nosplit
func wake(procid uint64) {
	if procid < maxCPUs {
		atomic.StoreUint32(&smpWoken[procid], 1)
	}
	if procid < maxCPUs && atomic.LoadUint32(&coreIRQ[procid]) == coreOn {
		if atomic.LoadUint32(&coreInIdle[procid]) != 0 { // else it sees the flag before it sleeps
			sendIPI(affinity(read_mpidr()), smpMPIDR[procid])
		}
		return
	}
	sev()
}

// SMPInfo describes the cores in use.
func SMPInfo() string {
	if p := smpInfo.Load(); p != nil {
		return *p
	}
	return "1 core"
}
