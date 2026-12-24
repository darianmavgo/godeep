//go:build godeep && arm64 && applem1

package applem1

import (
	"runtime/godeep"
	_ "unsafe"

	"godeep/arch/arm64"
	"godeep/kernel/lastwords"
)

// CPU is the boot core (the others: smp.go).
var CPU = &arm64.CPU{TimerOffset: 1}

// Init runs early in runtime setup (Hwinit1).
//
//go:linkname Init runtime/godeep.Hwinit1
func Init() {
	blog("hwinit1: cpu")
	CPU.Init()
	blog(", caches")
	CPU.EnableCache()
	blog(", timers")
	CPU.InitGenericTimers() // 24 MHz, programmed by the firmware
	blog("\n")

	// CPU.Init installed arch/arm64's vectors over the early ones: keep the
	// fault screen until the console exists (early.go).
	arm64.SystemExceptionHandler = lateFault
	stage(StageHwinit1)

	// Idle in WFE, woken by the timer event stream (idle.go).
	initIdle()
	blog("idle: wfe\n")

	// Executable code pool for wazero's ARM64 JIT compiler (mapped NormalExec in mmu.go).
	arm64.InitExecPool(EXEC_BASE, EXEC_SIZE)

	// Clean shutdown (code == 0, via halt / Shut Down / held power button)
	// disarms the watchdog and cuts power through the SMC. A fatal runtime
	// error (code != 0, e.g. runtime.throw -> exit(2)) must NOT call
	// PowerOffNow, which cuts DRAM power immediately, wipes pstore, and
	// disguises crashes as silent shutdowns: instead reveal the console so
	// the fatal message is visible on screen. Once the disk is up, the other
	// cores write it to GODEEPDATA:godeep/crash.txt instead (kernel/lastwords)
	// and reset the Mac; the watchdog does that if they can't.
	godeep.Dying = beginDying
	godeep.Exit = func(code int32) {
		if code == 0 {
			stopWatchdog()
			if s := smcDev.Load(); s != nil {
				s.PowerOffNow()
			}
		} else {
			if beginDying() {
				lastwords.End()
				godeep.LeaveP()
				for {
				}
			}
			if console != nil {
				console.EndSplash()
				console.Resume()
			}
		}
		for {
		}
	}
}

// beginDying runs on the core with a fatal runtime error, before it prints
// the stacks: the watchdog, which the other cores would go on petting, runs
// out from here on whatever else happens. It reports whether they are to
// save the error (kernel/lastwords).
func beginDying() bool {
	if w := watchdog.Load(); w != nil {
		w.Expire()
	}
	return lastwords.Begin()
}

//go:linkname nanotime runtime/godeep.Nanotime
func nanotime() int64 {
	return CPU.GetTime()
}
