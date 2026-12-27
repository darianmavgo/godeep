// Copyright 2019 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build godeep

package runtime

import (
	"internal/abi"
	"internal/runtime/atomic"
	"internal/runtime/math"
	"runtime/godeep"
	"unsafe"
)

type mOS struct {
	waitsemacount   uint32
	godeepSchedTick uint32
	godeepSchedWhen int64
}

func hwinit0() {
	godeep.Hwinit0()
}

func hwinit1() {
	godeep.Hwinit1()
}

func nanotime1() int64 {
	return godeep.Nanotime()
}

// CallOnG0 calls a function (func()) on g0 stack.
func CallOnG0(func())

// stubs for unused/unimplemented functionality
type sigset struct{}
type gsignalStack struct{}

// goenvs takes the environment from the board (godeep.Env), so GODEBUG
// and GOTRACEBACK can come from the boot arguments.
func goenvs() {
	if godeep.Env != nil {
		envs = godeep.Env()
	}
}
func sigsave(p *sigset)              {}
func msigrestore(sigmask sigset)     {}
func clearSignalHandlers()           {}
func sigblock(exiting bool)          {}
func unminit()                       {}
func mdestroy(mp *m)                 {}
func setProcessCPUProfiler(hz int32) {
	if godeep.SetProfiler != nil {
		godeep.SetProfiler(hz)
	}
}
func setThreadCPUProfiler(hz int32) {
	getg().m.profilehz = hz
}
func initsig(preinit bool)           {}
func osyield()                       {}
func osyield_no_g()                  {}

const stacksize = 8192 * 1024 // 8192KB

// May run with m.p==nil, so write barriers are not allowed.
//
//go:nowritebarrier
func newosproc(mp *m) {
	if godeep.Task == nil {
		throw("newosproc: not implemented")
	}

	godeep.Task(unsafe.Pointer(mp.g0.stack.hi), unsafe.Pointer(mp), unsafe.Pointer(mp.g0), unsafe.Pointer(abi.FuncPCABI0(mstart)))
}

// Called to initialize a new m (including the bootstrap m).
// Called on the parent thread (main thread in case of bootstrap), can allocate memory.
func mpreinit(mp *m) {
	mp.gsignal = malg(32 * 1024)
	mp.gsignal.m = mp
}

func getCPUCount() int32 {
	return numCPUStartup
}

func osinit() {
	physPageSize = 4096
	numCPUStartup = 1
	godeep.Retake = godeepRetake
	godeep.LeaveP = godeepLeaveP
	godeep.SchedSnapshot = godeepSchedSnapshot
	godeep.FuncName = godeepFuncName
	godeep.WaitReason = godeepWaitReason
	godeep.SetCoreClass = godeepSetCoreClass
	godeep.CoreClass = godeepGetCoreClass

	if godeep.Bloc != 0 {
		bloc = godeep.Bloc
		blocMax = bloc
	} else {
		initBloc()
	}
}

//go:nosplit
func godeepEfficientMask() uint64 {
	return atomic.Load64(&godeep.EfficientMask)
}

//go:nosplit
func godeepCurrentCorePref() uint8 {
	gp := getg()
	if gp == nil {
		return 0
	}
	if gp.m != nil && gp.m.curg != nil {
		return gp.m.curg.godeepCoreClass
	}
	return gp.godeepCoreClass
}

func godeepSetCoreClass(class uint8) {
	gp := getg()
	if gp == nil {
		return
	}
	gp.godeepCoreClass = class
	mask := atomic.Load64(&godeep.EfficientMask)
	if mask == 0 || gp.m == nil {
		return
	}
	isEff := gp.m.procid < 64 && (mask&(uint64(1)<<gp.m.procid)) != 0
	if (class == godeep.CorePerformance && isEff) || (class == godeep.CoreEfficiency && !isEff) {
		Gosched()
	}
}

func godeepGetCoreClass() uint8 {
	gp := getg()
	if gp == nil {
		return 0
	}
	return gp.godeepCoreClass
}

func readRandom(r []byte) int {
	godeep.InitRNG()
	godeep.GetRandomData(r)
	return len(r)
}

func signame(sig uint32) string {
	if sig == sigFault {
		return "fault"
	}
	return ""
}

//go:linkname os_sigpipe os.sigpipe
func os_sigpipe() {
	throw("too many writes on closed pipe")
}

//go:nosplit
func crash() {
	*(*int32)(nil) = 0
}

//go:linkname syscall
func syscall(number, a1, a2, a3 uintptr) (r1, r2, err uintptr) {
	switch number {
	// SYS_WRITE
	case 1:
		r1 := write(a1, unsafe.Pointer(a2), int32(a3))
		return uintptr(r1), 0, 0
	default:
		// A syscall this runtime does not implement fails the caller.
		// Throwing here halts the machine. 38 is syscall.ENOSYS.
		return 0, 0, 38
	}

	return
}

//go:nosplit
func write1(fd uintptr, buf unsafe.Pointer, count int32) int32 {
	if fd != 1 && fd != 2 {
		throw("unexpected fd, only stdout/stderr are supported")
	}

	c := uintptr(count)

	for i := uintptr(0); i < c; i++ {
		p := (*byte)(unsafe.Pointer(uintptr(buf) + i))
		godeep.Printk(*p)
	}

	return int32(c)
}

//go:linkname syscall_now syscall.now
func syscall_now() (sec int64, nsec int32) {
	sec, nsec, _ = time_now()
	return
}

//go:nosplit
func walltime() (sec int64, nsec int32) {
	nano := nanotime() + atomic.Loadint64(&godeep.WallOffset)
	sec = nano / 1000000000
	nsec = int32(nano % 1000000000)
	if nsec < 0 {
		sec--
		nsec += 1000000000
	}
	return
}

//go:nosplit
func usleep(us uint32) {
	wake := nanotime() + int64(us)*1000
	for nanotime() < wake {
	}
}

//go:nosplit
func usleep_no_g(usec uint32) {
	usleep(usec)
}

func exit(code int32) {
	if godeep.Exit != nil {
		godeep.Exit(code)
	}

	print("exit with code ", code, " halting\n")

	for {
		// hang forever
	}
}

func exitThread(wait *atomic.Uint32) {
	return
}

//go:nosplit
func semacreate(mp *m) {
}

//go:nosplit
func semasleep(ns int64) int {
	var deadline int64
	var v uint32

	gp := getg()
	addr := &gp.m.waitsemacount

	if v = atomic.Load(addr); v > 0 && atomic.Cas(addr, v, v-1) {
		return 0
	}

	if ns >= 0 {
		deadline = nanotime() + ns
	} else {
		deadline = math.MaxInt64
	}

	for {
		if v = atomic.Load(addr); v > 0 {
			if atomic.Cas(addr, v, v-1) {
				return 0
			}
			continue
		}
		if ns >= 0 {
			if deadline-nanotime() <= 0 {
				return -1
			}
		}
		if godeep.Idle != nil {
			godeep.Idle(deadline)
		}
	}
}

//go:nosplit
func semawakeup(mp *m) {
	atomic.Xadd(&mp.waitsemacount, 1)

	if godeep.Wake != nil {
		godeep.Wake(mp.procid)
	}
}

const preemptMSupported = true

func preemptM(mp *m) {
	if godeep.Preempt == nil {
		return
	}
	if mp.signalPending.CompareAndSwap(0, 1) {
		godeep.Preempt(mp.procid)
	}
}

func minit() {
	if godeep.ProcID == nil {
		return
	}

	gp := getg()
	gp.m.procid = godeep.ProcID()
}

// Stubs so tests can link correctly. These should never be called.
func open(name *byte, mode, perm int32) int32        { panic("not implemented") }
func closefd(fd int32) int32                         { panic("not implemented") }
func read(fd int32, p unsafe.Pointer, n int32) int32 { panic("not implemented") }

//go:nowritebarrierrec
//go:nosplit
func libpreinit() {}

//go:nowritebarrierrec
//go:nosplit
func newosproc0(stacksize uintptr, fn unsafe.Pointer) {
	throw("bad newosproc0")
}
