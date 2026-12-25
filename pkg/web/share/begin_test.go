package share

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Of twelve processors nine are spare: a shown tab starts nine engines at once,
// a tab behind three, and a context that has ended waits for none.
func TestBegin(t *testing.T) {
	for _, c := range []struct {
		cpus   int
		behind bool
		most   int32
	}{{12, false, 9}, {12, true, 3}, {2, true, 1}, {1, false, 1}} {
		g := New(Only(c.cpus))
		g.SetBehind(c.behind)
		ctx, cancel := context.WithCancel(With(context.Background(), g))
		var now, seen atomic.Int32
		var all sync.WaitGroup
		for range 30 {
			all.Go(func() {
				defer Begin(ctx)()
				n := now.Add(1)
				for was := seen.Load(); n > was && !seen.CompareAndSwap(was, n); was = seen.Load() {
				}
				time.Sleep(5 * time.Millisecond)
				now.Add(-1)
			})
		}
		all.Wait()
		if n := seen.Load(); n < 1 || n > c.most {
			t.Errorf("%d processors, behind %v: %d started at once, want at most %d", c.cpus, c.behind, n, c.most)
		}
		var held []func()
		for range c.most {
			held = append(held, Begin(ctx))
		}
		cancel()
		Begin(ctx)() // returns
		for _, done := range held {
			done()
		}
		if n := g.cpus.starts.Load(); n != 0 {
			t.Errorf("%d starts are left", n)
		}
	}
	Begin(context.Background())()
}
