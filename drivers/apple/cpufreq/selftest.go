package cpufreq

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// SelfTest (selftest TestCPUFreq) measures a chain of additions and a copy
// at the slow and the fast setting, then leaves the choice to the governor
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
	measure := func(name string, fast bool) (adds, copied float64, err error) {
		if err := send(fast); err != nil {
			return 0, 0, err
		}
		if err := wait(ctx, 100*time.Millisecond); err != nil {
			return 0, 0, err
		}
		for range 20 {
			adds, copied = max(adds, chain()), max(copied, rate(dst, src))
		}
		s := f.state.Load()
		say("%s: %s; a chain of additions at %.2f GHz, copying %.1f GB/s; hottest %.0f °C", name, f.current(), adds, copied, s.temp)
		if f.mem != nil {
			note[len(note)-1] += fmt.Sprintf(", memory state %#x", f.mem.MemoryState())
		}
		if s.fast != fast {
			return 0, 0, fmt.Errorf("it isn't %s: %.0f °C, %v", name, s.temp, s.tempErr)
		}
		return adds, copied, errors.Join(s.err, s.memErr)
	}
	a0, c0, err := measure("slow", false)
	if err != nil {
		return done(err)
	}
	a1, c1, err := measure("fast", true)
	if err != nil {
		return done(err)
	}
	if a1 < a0*1.3 {
		return done(fmt.Errorf("the cores got %.2f times as fast, should be 1.5", a1/a0))
	}
	if f.mem == nil {
		return done(errors.New("no PMP to make the memory fast"))
	}
	if c1 < c0*1.3 {
		return done(fmt.Errorf("copying got %.2f times as fast", c1/c0))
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
