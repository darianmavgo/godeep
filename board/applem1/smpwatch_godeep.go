//go:build godeep && arm64 && applem1

package applem1

import (
	"context"
	"fmt"
	"runtime"
	"runtime/godeep"
	"runtime/metrics"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"godeep/kernel/dev"
	"godeep/kernel/pstore"
)

// The SMP hang monitor on the Mac (logic: smpwatch.go). Every pass of a
// core's idle loop stamps its heartbeat; about every 250 ms one idle core
// takes a scheduler snapshot (godeep.SchedSnapshot, lock-free) and checks
// it. That needs no interrupt, no goroutine and no lock, so it still runs
// when the scheduler is stuck, as long as one core idles (a stop-the-world
// waits on an idle core too). What it finds goes:
//
//   - to the SMP log, its own 4 KB in pstore (SMPLOG_CUR), written back
//     to memory at once: a reset keeps it (if iBoot leaves that RAM
//     alone), and the next boot prints it and logs it (dmesg, log.txt);
//   - straight onto the framebuffer, top right, in red, over whatever is
//     there (the console takes locks: unusable from here);
//   - into the kernel log, while goroutines still run (the smp device).
//
// godeep.smpdebug also draws every core's state there each 250 ms, starts
// the monitor even on one core, and keeps the watchdog off, so a hang
// stays on the screen for a photo instead of resetting into Omarchy.

const (
	smpWatchCompatible = "godeep,smp-watch"
	watchEvery         = int64(250 * time.Millisecond)
)

var (
	watchOn    atomic.Bool
	smpDebug   bool // godeep.smpdebug
	watchBusy  atomic.Uint32
	watchLast  atomic.Int64
	watchSnap  godeep.SchedState
	watchView  watchState
	watchW     watcher
	watchHangs atomic.Uint32
	smpBeat    [maxCPUs]int64
)

// smpBeatAndWatch runs in idle on every WFE wake-up.
//
//go:nosplit
func smpBeatAndWatch(core int, now int64) {
	atomic.StoreInt64(&smpBeat[core], now)
	if !watchOn.Load() || now-watchLast.Load() < watchEvery || !watchBusy.CompareAndSwap(0, 1) {
		return
	}
	watchLast.Store(now)
	smpWatchOnce(now)
	watchBusy.Store(0)
}

// smpWatchOnce snapshots and checks; watchBusy held.
func smpWatchOnce(now int64) {
	if godeep.SchedSnapshot == nil {
		return
	}
	godeep.SchedSnapshot(&watchSnap)
	viewOf(&watchView, &watchSnap)
	if r := watchW.check(&watchView); len(r) > 0 {
		if bytesHas(r, "HANG") {
			watchHangs.Add(1)
		}
		smplogAppend(r)
		drawWatch(r, true)
	} else if watchW.reported != 0 || anyReported() {
		// keep a standing report on screen: the desktop draws over it
		drawWatch(nil, true)
	}
	if smpDebug {
		drawWatch(watchW.status(&watchView), false)
	}
}

func anyReported() bool {
	for i := range watchW.held {
		if watchW.held[i].reported {
			return true
		}
	}
	return false
}

func bytesHas(b []byte, s string) bool {
	for i := 0; i+len(s) <= len(b); i++ {
		if string(b[i:i+len(s)]) == s {
			return true
		}
	}
	return false
}

func viewOf(v *watchState, s *godeep.SchedState) {
	v.Now = s.Now
	v.GCWaiting = s.GCWaiting
	v.StopWait, v.SafeWait, v.NPIdle = s.StopWait, s.SafeWait, s.NPIdle
	v.NMSpinning, v.GlobalRunQ = s.NMSpinning, s.GlobalRunQ
	v.GOMAXPROCS, v.GCCycles = s.GOMAXPROCS, s.GCCycles
	v.Retakes, v.Preempts = s.Retakes, s.Preempts
	v.NP, v.NM = min(s.NP, len(v.P)), min(s.NM, len(v.M))
	for i := 0; i < v.NP; i++ {
		p := &s.P[i]
		v.P[i] = watchP{ID: p.ID, Status: p.Status, Tick: p.SchedTick, RunQ: p.RunQ, M: p.M, Preempt: p.Preempt, SafePoint: p.SafePoint}
	}
	for i := 0; i < v.NM; i++ {
		m := &s.M[i]
		v.M[i] = watchM{ID: m.ID, Core: m.ProcID, P: m.P, Spinning: m.Spinning, Blocked: m.Blocked, HasG: m.HasG,
			G: watchG{ID: m.G.ID, Status: m.G.Status, Wait: m.G.Wait, StartPC: m.G.StartPC, AtPC: m.G.AtPC, Preempt: m.G.Preempt}}
	}
	v.Cores = max(1, int(atomic.LoadUint32(&smpN)))
	for i := 0; i < v.Cores && i < len(v.Beat); i++ {
		v.Beat[i] = atomic.LoadInt64(&smpBeat[i])
		v.Step[i] = atomic.LoadUint32(&smpStep[i])
	}
}

// The SMP log: pstore's BootLog format in its own two halves.

//go:nosplit
func smplogHalf(base uint64) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(uintptr(base))), pstore.BootLogSize)
}

// smplogRotate keeps the previous boot's SMP log and starts this boot's
// (NewBoard, before any core is released).
func smplogRotate() {
	cur, prev := smplogHalf(SMPLOG_CUR), smplogHalf(SMPLOG_PREV)
	if _, _, ok := pstore.BootLogText(cur); ok {
		copy(prev, cur)
	} else {
		pstore.BootLogReset(prev)
	}
	pstore.BootLogReset(cur)
	dcache_clean(SMPLOG_PREV, 2*pstore.BootLogSize)
}

// smplogAppend: watchBusy held (the only writer after boot).
func smplogAppend(b []byte) {
	lo, hi := pstore.BootLogAppend(smplogHalf(SMPLOG_CUR), unsafe.String(unsafe.SliceData(b), len(b)))
	for a := uint64(lo) &^ 63; a < uint64(hi); a += 64 {
		dcache_civac(SMPLOG_CUR + a)
	}
}

func smplogText(base uint64) string {
	t, _, ok := pstore.BootLogText(smplogHalf(base))
	if !ok {
		return ""
	}
	return string(t)
}

// drawWatch draws text in the top-right panel: the status (each 250 ms
// with godeep.smpdebug) in the upper part, reports in red below it. Only
// the framebuffer, no locks: it may run while the scheduler is stuck.
var reportY int

func drawWatch(b []byte, report bool) {
	if !screen.Valid() {
		return
	}
	sc := max(1, logScale()*3/5)
	cw, lh := 6*sc, 10*sc
	cols := 72
	x0 := screen.Width - cols*cw - 2*cw
	y := lh * 3
	if report {
		y = lh * (3 + 18) // below the status lines
	}
	fg, bg := screenColor(0xe0e0e0), screenColor(0x101018)
	if report {
		fg, bg = screenColor(0xffffff), screenColor(0xa01010)
		if len(b) == 0 { // redraw the standing report
			b = watchShown[:watchShownN]
		} else {
			watchShownN = copy(watchShown[:], b)
		}
	}
	x := x0
	screen.Rect(x0-cw, y-lh, x0+cols*cw+cw, y, bg)
	for i := 0; i < len(b) && y < screen.Height-lh; i++ {
		ch := b[i]
		if ch == '\n' || x >= x0+cols*cw {
			screen.Rect(x, y-sc, x0+cols*cw+cw, y+lh-sc, bg)
			x, y = x0, y+lh
			screen.Rect(x0-cw, y-sc, x0, y+lh-sc, bg)
			if ch == '\n' {
				continue
			}
		}
		screen.Rect(x, y-sc, x+cw, y+lh-sc, bg)
		screen.Text(x, y, sc, unsafe.String(&b[i], 1), fg)
		x += cw
	}
}

var (
	watchShown  [3072]byte
	watchShownN int
)

// startWatch turns the monitor on (cores released, or godeep.smpdebug).
func startWatch() {
	watchFuncName, watchWaitReason = godeep.FuncName, godeep.WaitReason
	watchOn.Store(true)
}

// The smp device: lsdev smp (per-core state, scheduling and stop-the-world
// latencies from runtime/metrics) and the monitor's reports in the kernel
// log while goroutines run.
type smpLister struct{}

func (smpLister) Devices() []string {
	var s godeep.SchedState
	var v watchState
	var w watcher
	out := []string{SMPInfo()}
	if st := smpSteps(); st != "" {
		out = append(out, "not running Go yet: "+st)
	}
	if godeep.SchedSnapshot != nil {
		godeep.SchedSnapshot(&s)
		viewOf(&v, &s)
		for _, l := range strings.Split(strings.TrimSpace(string(w.status(&v))), "\n") {
			out = append(out, l)
		}
	}
	out = append(out, schedMetrics()...)
	mon := "monitor off (starts with the cores, or godeep.smpdebug)"
	if watchOn.Load() {
		mon = fmt.Sprintf("monitor on: %d hang reports this boot", watchHangs.Load())
	}
	return append(out, mon)
}

// schedMetrics summarizes the runtime's own scheduler measurements: how
// long goroutines wait to run, and how long stop-the-world takes to stop
// every core (the number SMP without interrupts is most likely to break).
func schedMetrics() []string {
	names := []string{
		"/sched/latencies:seconds",
		"/sched/pauses/stopping/gc:seconds",
		"/sched/pauses/total/gc:seconds",
		"/gc/cycles/total:gc-cycles",
	}
	samples := make([]metrics.Sample, len(names))
	for i, n := range names {
		samples[i].Name = n
	}
	metrics.Read(samples)
	var out []string
	for _, s := range samples {
		switch s.Value.Kind() {
		case metrics.KindFloat64Histogram:
			h := s.Value.Float64Histogram()
			n, p50, p99, maxv := histStats(h)
			out = append(out, fmt.Sprintf("%s: %d, p50 %v, p99 %v, max %v", s.Name, n, secs(p50), secs(p99), secs(maxv)))
		case metrics.KindUint64:
			out = append(out, fmt.Sprintf("%s: %d", s.Name, s.Value.Uint64()))
		}
	}
	return out
}

func secs(f float64) time.Duration { return time.Duration(f * 1e9).Round(time.Microsecond) }

// histStats: count and the upper bounds of the buckets holding the 50th
// and 99th percentiles and the largest sample.
func histStats(h *metrics.Float64Histogram) (n uint64, p50, p99, maxv float64) {
	for _, c := range h.Counts {
		n += c
	}
	if n == 0 {
		return 0, 0, 0, 0
	}
	var acc uint64
	for i, c := range h.Counts {
		if c == 0 {
			continue
		}
		hi := h.Buckets[i+1]
		if hi > 1e9 { // +Inf: use the bucket's lower bound
			hi = h.Buckets[i]
		}
		acc += c
		if p50 == 0 && acc*2 >= n {
			p50 = hi
		}
		if p99 == 0 && acc*100 >= n*99 {
			p99 = hi
		}
		maxv = hi
	}
	return n, p50, p99, maxv
}

func runSMPWatch(ctx context.Context, d *dev.Device) error {
	d.Ready(dev.Lister(smpLister{}))
	if prev := smplogText(SMPLOG_PREV); prev != "" {
		d.Logf("previous boot's SMP monitor reports:\n%s", prev)
	}
	logged := 0
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		if cur := smplogText(SMPLOG_CUR); len(cur) > logged {
			d.Logf("%s", strings.TrimRight(cur[logged:], "\n"))
			logged = len(cur)
		}
		runtime.Gosched()
	}
}
