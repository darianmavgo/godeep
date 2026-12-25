package share

import (
	"context"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPart(t *testing.T) {
	for _, c := range []struct {
		cpus   int
		behind []int32 // scripts of each group behind
		want   float64 // of the first
	}{
		{16, []int32{1}, 1},
		{16, []int32{12}, 1},
		{16, []int32{24}, 0.5},
		{16, []int32{1, 64}, 1},
		{16, []int32{64, 1}, 6. / 64},
		{1, []int32{1}, 0.25},
		{1, []int32{1, 1}, 0.125},
		{4, []int32{1, 1, 1, 1, 1, 1}, 0.5},
	} {
		cpus := Only(c.cpus)
		shown := New(cpus)
		shown.add(100)
		var gs []*Group
		for i, n := range c.behind {
			g := New(cpus)
			if i%2 == 0 { // either may come first
				g.SetBehind(true)
				g.add(n)
			} else {
				g.add(n)
				g.SetBehind(true)
			}
			gs = append(gs, g)
		}
		if p := gs[0].part(); math.Abs(p-c.want) > 1e-9 {
			t.Errorf("%d processors, %v behind: the first gets %v, want %v", c.cpus, c.behind, p, c.want)
		}
		if p := shown.part(); p != 1 {
			t.Errorf("the group shown gets %v", p)
		}
		for i, g := range gs {
			if i%2 == 0 {
				g.SetBehind(false)
			}
			g.add(-c.behind[i])
		}
		if s, n := cpus.scripts.Load(), cpus.groups.Load(); s != 0 || n != 0 {
			t.Errorf("%d scripts of %d groups are left", s, n)
		}
	}
}

// Contexts made of a paced one end as others do, and know the group.
func TestContext(t *testing.T) {
	g := New(Only(1))
	g.SetBehind(true)
	base, cancel := context.WithCancel(With(context.Background(), g))
	if From(base) != g || From(context.Background()) != nil {
		t.Fatal("the context doesn't know its group")
	}
	r := g.Runner()
	ctx, end := r.Context(base)
	in, endIn := r.Context(ctx)
	if g.count.Load() != 1 {
		t.Errorf("a task within another counts: %d", g.count.Load())
	}
	timed, stop := context.WithTimeout(in, time.Hour)
	defer stop()
	cancel()
	<-timed.Done()
	if ctx.Err() == nil || timed.Err() == nil {
		t.Error("the context goes on")
	}
	endIn()
	end()
	if g.count.Load() != 0 || g.cpus.groups.Load() != 0 {
		t.Error("the task is over and still counts")
	}
	var none *Group
	if c, end := none.Runner().Context(base); c != base {
		t.Error("a context without a group is another")
	} else {
		end()
	}
}

// Scripts behind leave the processors to others, and go on at once when their
// tab is shown.
func TestBreaks(t *testing.T) {
	g := New(Only(1))
	g.SetBehind(true)
	ctx, cancel := context.WithCancel(context.Background())
	var busy atomic.Int64
	var wg sync.WaitGroup
	wg.Go(func() {
		ctx, end := g.Runner().Context(ctx)
		defer end()
		for last := time.Now(); ctx.Err() == nil; {
			now := time.Now()
			if d := now.Sub(last); d < 2*time.Millisecond { // else it was asleep
				busy.Add(int64(d))
			}
			last = now
		}
	})
	const long = 400 * time.Millisecond
	time.Sleep(long)
	if b := time.Duration(busy.Load()); b > long/2 {
		t.Errorf("a script behind ran %v of %v, and may a quarter", b, long)
	}
	g.SetBehind(false)
	time.Sleep(2 * nap)
	// Its breaks count, not how long it ran: other programs take time too. One
	// break may just be ending.
	from, ran := g.Rested(), busy.Load()
	for end := time.Now().Add(20 * time.Second); busy.Load()-ran < int64(long/4) && time.Now().Before(end); {
		time.Sleep(nap)
	}
	if d := g.Rested() - from; from == 0 || d > nap || busy.Load()-ran < int64(long/4) {
		t.Errorf("a script rested %v behind and %v shown, where it ran %v", from, d, time.Duration(busy.Load()-ran))
	}
	cancel()
	wg.Wait()
}
