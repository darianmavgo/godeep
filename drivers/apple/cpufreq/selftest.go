package cpufreq

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"godeep/kernel/gpu"
)

// SelfTest (selftest TestCPUFreq) measures a chain of additions and loads
// from memory at the slow and the fast setting, then leaves the choice to the governor
// and sees it speed up under load and slow down after.
func (f *CPUFreq) SelfTest(ctx context.Context) (string, error) {
	var note []string
	say := func(format string, args ...any) { note = append(note, fmt.Sprintf(format, args...)) }
	done := func(err error) (string, error) { return strings.Join(note, "\n"), err }
	send := func(v bool) error {
		select {
		case f.force <- v:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	defer func() {
		select {
		case f.auto <- struct{}{}:
		case <-time.After(time.Second):
		}
	}()
	src, dst := make([]byte, 64<<20), make([]byte, 64<<20)
	for i := range src {
		src[i], dst[i] = byte(i), 1
	}
	measure := func(name string, fast bool) (adds, delay float64, err error) {
		if err := send(fast); err != nil {
			return 0, 0, err
		}
		if err := wait(ctx, 100*time.Millisecond); err != nil {
			return 0, 0, err
		}
		for i := 0; f.c.Core != nil && f.c.Core() < f.c.Efficient && i < 500; i++ {
			if err := wait(ctx, time.Millisecond); err != nil { // wakes up on another one
				return 0, 0, err
			}
		}
		for range 20 {
			adds = max(adds, chain())
		}
		delay = loadDelay(dst)
		s := f.state.Load()
		say("%s: %s; a chain of additions at %.2f GHz, a load from memory in %.0f ns; hottest %.0f °C", name, f.current(), adds, delay, s.temp)
		if f.mem != nil {
			note[len(note)-1] += fmt.Sprintf(", memory state %#x", f.mem.MemoryState())
		}
		say("%s", memorySpeeds(dst, src))
		if s.fast != fast {
			return 0, 0, fmt.Errorf("it isn't %s: %.0f °C, %v", name, s.temp, s.tempErr)
		}
		return adds, delay, errors.Join(s.err, s.memErr)
	}
	a0, d0, err := measure("slow", false)
	if err != nil {
		return done(err)
	}
	a1, d1, err := measure("fast", true)
	if err != nil {
		return done(err)
	}
	say("%s", f.eachCore(dst, src))
	say("%s", f.registers())
	if a1 < a0*1.3 {
		return done(fmt.Errorf("the cores got %.2f times as fast, should be 1.5", a1/a0))
	}
	if f.mem == nil {
		return done(errors.New("no PMP to make the memory fast"))
	}
	if d0 < d1*1.5 {
		return done(fmt.Errorf("a load from memory took %.0f ns and takes %.0f, should be less than half", d0, d1))
	}
	// Now on its own.
	select {
	case f.auto <- struct{}{}:
	case <-ctx.Done():
		return done(ctx.Err())
	}
	if !f.becomes(ctx, false, 3*time.Second) {
		return done(fmt.Errorf("never slow with nothing to do: %.1f cores busy", f.state.Load().load))
	}
	t0 := time.Now()
	for !f.state.Load().fast && time.Since(t0) < time.Second {
		chain()
	}
	if !f.state.Load().fast {
		return done(errors.New("a second of work didn't make it fast"))
	}
	up := time.Since(t0)
	t0 = time.Now()
	if !f.becomes(ctx, false, 3*time.Second) {
		return done(errors.New("still fast 3 s after the work"))
	}
	say("by itself: fast after %v of work, slow %v after it", up.Round(time.Millisecond), time.Since(t0).Round(time.Millisecond))
	return done(nil)
}

// eachCore measures every core by itself while the others spin: as many
// goroutines as cores, all running at once, so each has a core of its own.
func (f *CPUFreq) eachCore(dst, src []byte) string {
	core := f.c.Core
	n := runtime.GOMAXPROCS(0)
	var here, turn atomic.Int32
	out := make([]string, n)
	gpu.ParallelStrips(n, func(_, i int) {
		for here.Add(1); int(here.Load()) < n; {
		}
		for int(turn.Load()) != i {
		}
		at := -1
		if core != nil {
			at = core()
		}
		out[i] = fmt.Sprintf("core %d: %s", at, f.modes(dst, src))
		if core != nil && core() != at {
			out[i] += " (moved)"
		}
		turn.Add(1)
	})
	slices.Sort(out)
	return strings.Join(out, "; ")
}

// oneCore is the clock and the speed of memory here, in a row of times.
func oneCore(dst, src []byte) string {
	const n = 32 << 20
	var reads, copies []string
	for range 4 {
		t0 := time.Now()
		atomic.AddUint64(&sink, read(src[:n]))
		reads = append(reads, fmt.Sprintf("%.0f", n/float64(time.Since(t0).Nanoseconds())))
		copies = append(copies, fmt.Sprintf("%.0f", rate(dst[:n], src[:n])))
	}
	return fmt.Sprintf("%.2f GHz, read %s, copy %s GB/s", chain(), strings.Join(reads, " "), strings.Join(copies, " "))
}

// modes measures this core as it is, and with SSBS and DIT each way.
func (f *CPUFreq) modes(dst, src []byte) string {
	if f.c.Modes == nil || f.c.SetModes == nil {
		return oneCore(dst, src)
	}
	actlr, sctlr, ssbs, dit := f.c.Modes()
	out := fmt.Sprintf("ACTLR %#x SCTLR %#x SSBS %d DIT %d: %s", actlr, sctlr, ssbs>>12, dit>>24, oneCore(dst, src))
	for _, m := range [][2]uint64{{1, 0}, {0, 0}, {1, 1}} {
		f.c.SetModes(m[0]<<12, m[1]<<24)
		out += fmt.Sprintf(" | SSBS %d DIT %d: %s", m[0], m[1], oneCore(dst, src))
	}
	f.c.SetModes(ssbs, dit)
	return out
}

// registers are the settings m1n1 and GoBoot make for each cluster.
func (f *CPUFreq) registers() string {
	var out []string
	for i, r := range f.regs {
		s := f.c.Clusters[i].Name
		for _, off := range []uint64{0x20, 0xf8, 0x50} { // the node starts at 0x20000
			s += fmt.Sprintf(" %#x=%#x", 0x20000+off, r.Read64(off))
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}

func (f *CPUFreq) becomes(ctx context.Context, fast bool, within time.Duration) bool {
	for end := time.Now().Add(within); time.Now().Before(end); {
		if f.state.Load().fast == fast {
			return true
		}
		if wait(ctx, 10*time.Millisecond) != nil {
			return false
		}
	}
	return false
}

func wait(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

var sink uint64

// chain is how many additions, each needing the last one's result, a core
// does in a nanosecond: one a cycle, so its clock in GHz.
func chain() float64 {
	const n = 1 << 20
	x, y := sink|1, sink|3
	t0 := time.Now()
	for range n {
		x += y
		y += x
		x += y
		y += x
		x += y
		y += x
		x += y
		y += x
	}
	d := time.Since(t0)
	sink = x ^ y
	if d <= 0 {
		return math.Inf(1)
	}
	return 8 * n / float64(d.Nanoseconds())
}

// rate is how fast a copy is, in GB/s.
func rate(dst, src []byte) float64 {
	t0 := time.Now()
	copy(dst, src)
	return float64(len(src)) / float64(max(1, time.Since(t0).Nanoseconds()))
}

// memorySpeeds measures copying and clearing in each cache and in memory,
// and how long a load takes that nothing can foresee.
func memorySpeeds(dst, src []byte) string {
	var out []string
	for _, n := range []int{16 << 10, 128 << 10, 1 << 20, 4 << 20, 16 << 20, 64 << 20} {
		if n > len(src) || n > len(dst) {
			break
		}
		// The best of several runs of at least 4 MB.
		again := max(1, 4<<20/n)
		var best [3]float64
		for range 5 {
			t0 := time.Now()
			for range again {
				copy(dst[:n], src[:n])
			}
			t1 := time.Now()
			for range again {
				clear(dst[:n])
			}
			t2 := time.Now()
			size := float64(n * again)
			best[0] = max(best[0], size/float64(max(1, t1.Sub(t0).Nanoseconds())))
			best[1] = max(best[1], size/float64(max(1, t2.Sub(t1).Nanoseconds())))
		}
		best[2] = loadDelay(dst[:n])
		out = append(out, fmt.Sprintf("%d KB: copy %.1f, clear %.1f GB/s, load %.1f ns", n>>10, best[0], best[1], best[2]))
	}
	if len(src) < 64<<20 || len(dst) < 64<<20 {
		return strings.Join(out, "; ")
	}
	best := func(bytes int, fn func()) float64 {
		var b float64
		for range 5 {
			t0 := time.Now()
			fn()
			b = max(b, float64(bytes)/float64(max(1, time.Since(t0).Nanoseconds())))
		}
		return b
	}
	out = append(out, fmt.Sprintf("reading 64 MB: %.1f GB/s", best(len(src), func() { sink += read(src) })))
	out = append(out, fmt.Sprintf("writing 64 MB: %.1f GB/s", best(len(dst), func() { fill(dst, sink|1) })))
	// Both in one buffer, so that the distance between them is known: the
	// same place in memory's banks and the caches' sets, or not.
	const n = 24 << 20
	for _, gap := range []int{32 << 20, 32<<20 + 128, 32<<20 + 4<<10, 32<<20 + 68<<10, 33<<20 + 12<<10, 37<<20 + 388<<10} {
		out = append(out, fmt.Sprintf("24 MB copied %d KB up: %.1f GB/s", gap>>10, best(n, func() { copy(dst[gap:min(gap+n, len(dst))], dst[:n]) })))
	}
	for _, cores := range []int{2, 4, 8} {
		strip := 64 << 20 / cores
		out = append(out, fmt.Sprintf("%d strips at once: read %.1f, copied %.1f GB/s", cores,
			best(64<<20, func() {
				gpu.ParallelStrips(cores, func(_, i int) { atomic.AddUint64(&sink, read(src[i*strip:(i+1)*strip])) })
			}),
			best(64<<20, func() {
				gpu.ParallelStrips(cores, func(_, i int) { copy(dst[i*strip:(i+1)*strip], src[i*strip:(i+1)*strip]) })
			})))
	}
	return strings.Join(out, "; ")
}

// read loads one word of each 64 bytes, more than enough for memory to be
// what it waits for.
func read(b []byte) uint64 {
	var a, c, d, e uint64
	for ; len(b) >= 256; b = b[256:] {
		a += binary.LittleEndian.Uint64(b)
		c += binary.LittleEndian.Uint64(b[64:])
		d += binary.LittleEndian.Uint64(b[128:])
		e += binary.LittleEndian.Uint64(b[192:])
	}
	return a + c + d + e
}

// fill stores whole words, which clear and copy don't: clear has an
// instruction for a cache line of zeros.
func fill(b []byte, v uint64) {
	for ; len(b) >= 64; b = b[64:] {
		for i := 0; i < 64; i += 8 {
			binary.LittleEndian.PutUint64(b[i:], v)
		}
	}
}

// loadDelay is how long a load takes, in ns, when it goes to a random line of
// b and the next one depends on it. It overwrites b.
func loadDelay(b []byte) float64 {
	ring, best := chase(b), math.Inf(1)
	for range 3 {
		loads := max(1<<16, len(b)/128) // all the way round
		at := uint32(0)
		t0 := time.Now()
		for range loads {
			at = binary.LittleEndian.Uint32(ring[at:])
		}
		best = min(best, float64(time.Since(t0).Nanoseconds())/float64(loads))
		sink += uint64(at)
	}
	return best
}

// chase makes b's cache lines of 128 bytes one ring in random order: the
// first word of each is where the next one is.
func chase(b []byte) []byte {
	n := len(b) / 128
	order := rand.New(rand.NewPCG(1, 2)).Perm(n)
	first := 0
	for i, line := range order {
		if line == 0 {
			first = i
		}
	}
	for i := range order {
		from, to := order[(first+i)%n], order[(first+i+1)%n]
		binary.LittleEndian.PutUint32(b[from*128:], uint32(to*128))
	}
	return b
}
