package applem1

import "unsafe"

// The SMP hang monitor's logic (smpwatch_godeep.go runs it): it looks at
// scheduler snapshots (runtime/godeep.SchedSnapshot, copied into a
// watchState) taken from an idle core about every 250 ms, and says when
// the cores stop making progress, in words that name the goroutine and
// the core:
//
//   - stop-the-world not finished after 2 s: which Ps it still waits
//     for, which core and goroutine holds each, whether it was asked
//     to yield;
//   - a safe-point round (forEachP: the end of a GC's mark phase) not
//     finished after 2 s: which Ps haven't run it, and what they do. Until
//     it ends, goroutines that allocate wait;
//   - a goroutine on one core for 2 s without a scheduling point (the
//     10 ms timeslice didn't reach it: preemption without interrupts);
//   - runnable goroutines waiting 1 s while Ps sit idle and no M looks
//     for work: a lost wake-up (godeep.Wake);
//   - a core whose M is asleep but whose idle loop stopped turning for
//     2 s (no WFE wake-ups: it is stuck outside Go or lost its event
//     stream).
//
// Pure logic on plain data, host-tested. It runs on an idle core's g0
// inside the runtime's semasleep, so it must not allocate, lock or use
// much stack: state and text live in the watcher, and it returns a slice
// of its own buffer.

const (
	watchHang     = int64(2e9) // STW or a core held this long: a hang
	watchLostWake = int64(1e9)
	watchCores    = 16
	watchMaxP     = 16
	watchMaxM     = 32
)

// runtime status values (runtime2.go)
const (
	pIdle    = 0
	pRunning = 1
	pGCStop  = 3

	gRunnable = 1
	gRunning  = 2
	gWaiting  = 4
)

// watchG holds no strings: a snapshot is written on a core with no P,
// where a pointer store's write barrier can't run. Names are PCs and a
// wait-reason number, resolved as the text is written (watchNames).
type watchG struct {
	ID      uint64
	Status  uint32
	Wait    uint8
	StartPC uintptr
	AtPC    uintptr
	Preempt bool
}

// watchNames resolves a snapshot's PCs and wait reasons (on the Mac:
// godeep.FuncName and godeep.WaitReason). nil: numbers only.
var (
	watchFuncName   func(pc uintptr) string
	watchWaitReason func(r uint8) string
)

func (w *watchBuf) x(v uint64) {
	const hex = "0123456789abcdef"
	var t [16]byte
	i := len(t)
	for {
		i--
		t[i] = hex[v&0xf]
		v >>= 4
		if v == 0 {
			break
		}
	}
	w.s("0x")
	w.n += copy(w.b[w.n:], t[i:])
}

func (w *watchBuf) fn(pc uintptr) {
	if watchFuncName != nil {
		if n := watchFuncName(pc); n != "" {
			w.s(n)
			return
		}
	}
	w.x(uint64(pc))
}

type watchP struct {
	ID      int32
	Status  uint32
	Tick    uint32
	RunQ    uint32
	M       int64
	Preempt bool

	SafePoint bool // still has to run the safe-point function
}

type watchM struct {
	ID       int64
	Core     uint64
	P        int32
	Spinning bool
	Blocked  bool
	HasG     bool
	G        watchG
}

// watchState is one snapshot, plus each core's heartbeat (the last pass
// through its idle loop, nanoseconds, 0 if never).
type watchState struct {
	Now                    int64
	GCWaiting              bool
	StopWait, NPIdle       int32
	SafeWait               int32 // Ps a safe-point round still waits for
	NMSpinning, GlobalRunQ int32
	GOMAXPROCS             int32
	GCCycles               uint32
	Retakes, Preempts      uint64
	NP, NM                 int
	P                      [watchMaxP]watchP
	M                      [watchMaxM]watchM
	Cores                  int
	Beat                   [watchCores]int64
	Step                   [watchCores]uint32 // bring-up step (smpStepName); 0 for the boot core
}

// watchBuf is text built without allocating.
type watchBuf struct {
	b [3072]byte
	n int
}

func (w *watchBuf) reset() { w.n = 0 }

func (w *watchBuf) s(x string) { w.n += copy(w.b[w.n:], x) }

func (w *watchBuf) c(x byte) {
	if w.n < len(w.b) {
		w.b[w.n] = x
		w.n++
	}
}

func (w *watchBuf) u(v uint64) {
	var t [20]byte
	i := len(t)
	for {
		i--
		t[i] = '0' + byte(v%10)
		v /= 10
		if v == 0 {
			break
		}
	}
	w.n += copy(w.b[w.n:], t[i:])
}

func (w *watchBuf) d(v int64) {
	if v < 0 {
		w.c('-')
		v = -v
	}
	w.u(uint64(v))
}

func (w *watchBuf) ms(ns int64) { w.d(ns / 1e6); w.s("ms") }

func (w *watchBuf) bytes() []byte { return w.b[:w.n] }

// text is the buffer as a string without copying: valid until the next
// change.
func (w *watchBuf) text() string { return unsafe.String(unsafe.SliceData(w.b[:]), w.n) }

const (
	watchSTW  = 1 << 0
	watchLost = 1 << 1
	watchSafe = 1 << 2
)

type watcher struct {
	reported   uint32
	inSTW      bool
	stwSince   int64
	inSafe     bool
	safeSince  int64
	safeCycle  uint32
	waiting    bool
	wakeSince  int64
	retakeSeen bool
	retakes    uint64
	retakeAt   int64
	held       [watchMaxP]struct {
		tick     uint32
		since    int64
		reported bool
	}
	silent     [watchCores]bool
	out        watchBuf
	line       watchBuf
	lastReport int64
}

// check looks at s and returns what's newly wrong (or newly fixed), as
// lines starting "smp: ", or nil. The slice is the watcher's own buffer.
func (w *watcher) check(s *watchState) []byte {
	w.out.reset()
	now := s.Now
	if !w.retakeSeen || s.Retakes != w.retakes {
		w.retakeSeen = w.retakeSeen || s.Retakes != 0
		w.retakes, w.retakeAt = s.Retakes, now
	}

	// 1. stop-the-world that doesn't finish
	if s.GCWaiting {
		if !w.inSTW {
			w.inSTW, w.stwSince = true, now
		}
		if w.reported&watchSTW == 0 && now-w.stwSince >= watchHang {
			w.reported |= watchSTW
			w.out.s("smp: HANG stop-the-world not done after ")
			w.out.ms(now - w.stwSince)
			w.out.s(": still waiting for ")
			w.out.d(int64(s.StopWait))
			w.out.s(" of ")
			w.out.d(int64(s.GOMAXPROCS))
			w.out.s(" Ps\n")
			for i := 0; i < s.NP; i++ {
				p := &s.P[i]
				if p.Status == pGCStop || p.Status == pIdle {
					continue
				}
				w.out.s("  ")
				w.describeP(s, p)
			}
		}
	} else {
		if w.reported&watchSTW != 0 {
			w.out.s("smp: stop-the-world finished after ")
			w.out.ms(now - w.stwSince)
			w.out.c('\n')
			w.reported &^= watchSTW
		}
		w.inSTW = false
	}

	// a safe-point round that doesn't finish, within one GC cycle
	if s.SafeWait > 0 && (!w.inSafe || s.GCCycles == w.safeCycle) {
		if !w.inSafe {
			w.inSafe, w.safeSince, w.safeCycle = true, now, s.GCCycles
		}
		if w.reported&watchSafe == 0 && now-w.safeSince >= watchHang {
			w.reported |= watchSafe
			w.out.s("smp: HANG safe-point round (GC mark termination) not done after ")
			w.out.ms(now - w.safeSince)
			w.out.s(": still waiting for ")
			w.out.d(int64(s.SafeWait))
			w.out.s(" of ")
			w.out.d(int64(s.GOMAXPROCS))
			w.out.s(" Ps\n")
			named := false
			for i := 0; i < s.NP; i++ {
				if p := &s.P[i]; p.SafePoint {
					named = true
					w.out.s("  ")
					w.out.s(pStatusName(p.Status))
					w.out.s(" ")
					w.describeP(s, p)
				}
			}
			if !named {
				w.out.s("  every P has run it: the count or the wake-up was lost\n")
			}
		}
	} else {
		if w.reported&watchSafe != 0 {
			w.out.s("smp: safe-point round finished after ")
			w.out.ms(now - w.safeSince)
			w.out.c('\n')
			w.reported &^= watchSafe
		}
		w.inSafe = false
	}

	// 2. a goroutine that keeps its core
	for i := 0; i < s.NP && i < len(w.held); i++ {
		p, h := &s.P[i], &w.held[i]
		if p.Status != pRunning || p.Tick != h.tick {
			if h.reported {
				w.out.s("smp: P")
				w.out.d(int64(p.ID))
				w.out.s(" scheduled again after ")
				w.out.ms(now - h.since)
				w.out.c('\n')
			}
			h.tick, h.since, h.reported = p.Tick, now, false
			continue
		}
		if !h.reported && now-h.since >= watchHang {
			h.reported = true
			w.out.s("smp: HANG no scheduling point for ")
			w.out.ms(now - h.since)
			w.out.s(": ")
			w.describeP(s, p)
			w.out.s("  timeslice: Retake ")
			if !w.retakeSeen {
				w.out.s("never seen running")
			} else {
				w.out.s("last ran ")
				w.out.ms(now - w.retakeAt)
				w.out.s(" ago")
			}
			w.out.s(", ")
			w.out.u(s.Preempts)
			w.out.s(" preemptions asked so far\n")
		}
	}

	// 3. runnable work nobody picks up
	runnable := int64(s.GlobalRunQ)
	for i := 0; i < s.NP; i++ {
		if s.P[i].Status == pIdle {
			runnable += int64(s.P[i].RunQ)
		}
	}
	if runnable > 0 && s.NPIdle > 0 && s.NMSpinning == 0 && !s.GCWaiting {
		if !w.waiting {
			w.waiting, w.wakeSince = true, now
		}
		if w.reported&watchLost == 0 && now-w.wakeSince >= watchLostWake {
			w.reported |= watchLost
			w.out.s("smp: HANG ")
			w.out.d(runnable)
			w.out.s(" runnable goroutines waited ")
			w.out.ms(now - w.wakeSince)
			w.out.s(" with ")
			w.out.d(int64(s.NPIdle))
			w.out.s(" idle Ps and no spinning M: a lost wake-up (godeep.Wake)\n")
		}
	} else {
		if w.reported&watchLost != 0 {
			w.out.s("smp: runnable goroutines picked up after ")
			w.out.ms(now - w.wakeSince)
			w.out.c('\n')
			w.reported &^= watchLost
		}
		w.waiting = false
	}

	// 4. a sleeping core whose idle loop stopped
	for c := 0; c < s.Cores && c < watchCores; c++ {
		m := s.mOnCore(uint64(c))
		beat := s.Beat[c]
		stuck := m != nil && m.Blocked && beat != 0 && now-beat >= watchHang
		if stuck && !w.silent[c] {
			w.out.s("smp: HANG core ")
			w.out.d(int64(c))
			w.out.s(": its M")
			w.out.d(m.ID)
			w.out.s(" sleeps, but the core left its idle loop ")
			w.out.ms(now - beat)
			w.out.s(" ago (no WFE wake-ups: stuck outside Go, or no event stream)\n")
		} else if !stuck && w.silent[c] {
			w.out.s("smp: core ")
			w.out.d(int64(c))
			w.out.s(" idle loop turning again\n")
		}
		w.silent[c] = stuck
	}
	if w.out.n > 0 {
		w.lastReport = now
		return w.out.bytes()
	}
	return nil
}

// describeP writes one line: P, its core and M, its goroutine.
func (w *watcher) describeP(s *watchState, p *watchP) {
	w.out.s("P")
	w.out.d(int64(p.ID))
	m := s.mByID(p.M)
	if m == nil {
		w.out.s(" (no M)\n")
		return
	}
	w.out.s(" on core ")
	w.out.u(m.Core)
	w.out.s(" (M")
	w.out.d(m.ID)
	w.out.s(")")
	if !m.HasG {
		w.out.s(", in the scheduler (no goroutine)")
	} else {
		w.out.s(": ")
		writeG(&w.out, &m.G)
	}
	if p.Preempt {
		w.out.s(", asked to yield")
	}
	w.out.c('\n')
}

func writeG(b *watchBuf, g *watchG) {
	b.s("goroutine ")
	b.u(g.ID)
	if g.StartPC != 0 {
		b.s(" (")
		b.fn(g.StartPC)
		b.s(")")
	}
	b.s(" ")
	b.s(gStatusName(g.Status))
	if g.Wait != 0 {
		b.s(" [")
		if watchWaitReason != nil {
			b.s(watchWaitReason(g.Wait))
		} else {
			b.s("wait ")
			b.u(uint64(g.Wait))
		}
		b.s("]")
	}
	if g.AtPC != 0 {
		b.s(" at ")
		b.fn(g.AtPC)
	}
	if g.Preempt {
		b.s(", preempt flag set")
	}
}

func gStatusName(st uint32) string {
	switch st {
	case 0:
		return "idle"
	case gRunnable:
		return "runnable"
	case gRunning:
		return "running"
	case 3:
		return "syscall"
	case gWaiting:
		return "waiting"
	case 6:
		return "dead"
	case 8:
		return "copystack"
	case 9:
		return "preempted"
	}
	return "status?"
}

func pStatusName(st uint32) string {
	switch st {
	case pIdle:
		return "idle"
	case pRunning:
		return "running"
	case pGCStop:
		return "gcstop"
	case 4:
		return "dead"
	}
	return "status?"
}

func (s *watchState) mByID(id int64) *watchM {
	if id < 0 {
		return nil
	}
	for i := 0; i < s.NM; i++ {
		if s.M[i].ID == id {
			return &s.M[i]
		}
	}
	return nil
}

func (s *watchState) mOnCore(core uint64) *watchM {
	for i := 0; i < s.NM; i++ {
		if s.M[i].Core == core && (s.M[i].P >= 0 || s.M[i].Blocked || s.M[i].Spinning) {
			return &s.M[i]
		}
	}
	return nil
}

// status writes one line per core for the debug panel (godeep.smpdebug)
// and lsdev smp: what its M runs, and how long since its idle loop
// turned. The text is the watcher's line buffer.
func (w *watcher) status(s *watchState) []byte {
	b := &w.line
	b.reset()
	b.s("smp watch: GOMAXPROCS ")
	b.d(int64(s.GOMAXPROCS))
	b.s(", GC cycles ")
	b.u(uint64(s.GCCycles))
	b.s(", Retake ")
	b.u(s.Retakes)
	b.s(", preempts ")
	b.u(s.Preempts)
	if s.GCWaiting {
		b.s(", STOP-THE-WORLD waiting for ")
		b.d(int64(s.StopWait))
	}
	b.s(", runq ")
	b.d(int64(s.GlobalRunQ))
	b.c('\n')
	for c := 0; c < s.Cores && c < watchCores; c++ {
		b.s("core ")
		b.d(int64(c))
		b.s(": ")
		m := s.mOnCore(uint64(c))
		switch {
		case m == nil:
			b.s("no M")
			if c > 0 {
				b.s(" (")
				b.s(smpStepName(s.Step[c]))
				b.s(")")
			}
		case m.Blocked:
			b.s("idle")
		case m.Spinning:
			b.s("looking for work")
		case m.HasG:
			b.s("P")
			b.d(int64(m.P))
			b.s(" ")
			writeG(b, &m.G)
		default:
			b.s("P")
			b.d(int64(m.P))
			b.s(" scheduler")
		}
		if s.Beat[c] != 0 {
			b.s("; idle loop ")
			b.ms(s.Now - s.Beat[c])
			b.s(" ago")
		}
		b.c('\n')
	}
	return b.bytes()
}
