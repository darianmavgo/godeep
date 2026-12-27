package js

import (
	"context"
	"testing"
	"time"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/share"
)

// An endless script leaves the processors to tabs that are shown when its own
// is behind them, whichever tier it runs in, and can still be ended.
func TestScriptBehindTakesBreaks(t *testing.T) {
	for _, loop := range []string{
		"for (;;) ;",
		"for (let i = 0; ; i = (i + 1) | 0) ;",
		"const f = () => 1; for (;;) f();",
		"const f = n => n ? f(n - 1) : 0; for (;;) f(100);",
		"for (;;) [3, 1, 2].sort()",
	} {
		cpus := share.Only(1)
		g := share.New(cpus)
		ctx, cancel := context.WithCancel(share.With(context.Background(), g))
		r, err := New(Options{Context: ctx})
		if err != nil {
			t.Fatal(err)
		}
		r.TaskTimeout = 0
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = r.EvalAny(loop)
		}()
		time.Sleep(100 * time.Millisecond)
		if g.Rested() != 0 {
			t.Errorf("%s: rested %v though it is shown", loop, g.Rested())
		}
		g.SetBehind(true)
		// It rests by the time that it ran, which is less while other programs have the
		// processor: one good stretch of several will do.
		const long = 400 * time.Millisecond
		var d time.Duration
		for range 20 {
			was := g.Rested()
			time.Sleep(long)
			if d = max(d, g.Rested()-was); d >= long/2 {
				break
			}
		}
		if d < long/2 {
			t.Errorf("%s: rested %v of %v behind, want three quarters", loop, d, long)
		}
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: goes on", loop)
		}
		r.Close()
	}
}

// A script that fills the memory is ended, whatever it fills it with, and
// one that only makes garbage goes on.
func TestScriptOverMemoryLimit(t *testing.T) {
	const limit = 128 << 20
	for _, c := range []struct {
		name, src string
		over      bool
	}{
		{"objects", "const a = []; for (;;) a.push({ a })", true},
		{"a local", "(() => { let l = null; for (let i = 0; ; i++) l = { l, i } })()", true},
		{"long arrays", "const a = []; for (;;) a.push(new Array(1e6).fill(0))", true},
		{"long strings", "const a = []; for (let i = 0; ; i++) a.push(('ab' + i).repeat(3e6))", true},
		{"buffers", "const a = []; for (;;) a.push(new Uint8Array(1e7).fill(1))", true},
		{"nodes", "for (;;) document.documentElement.append(document.createElement('p'), 'some text')", true},
		{"nodes out of the document", "const a = []; for (;;) a.push(document.createElement('p'))", true},
		{"garbage", "for (const end = Date.now() + 1500; Date.now() < end;) new Array(1e5).fill(0)", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := share.NewMemory(limit, 1<<40)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go m.Watch(ctx)
			g := share.New(share.All)
			g.Limit(m)
			told := make(chan error, 1)
			g.OnFail(func(err error) { told <- err })
			r, err := New(Options{Context: share.With(ctx, g)})
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			doc, err := dom.ParseString("<!doctype html><title>x</title><p>text")
			if err != nil {
				t.Fatal(err)
			}
			BindDOM(r, doc, nil)
			if err := r.RunPrelude(); err != nil {
				t.Fatal(err)
			}
			r.TaskTimeout = 30 * time.Second
			begun := time.Now()
			_, err = r.EvalAny(c.src)
			t.Logf("%v after %v", err, time.Since(begun))
			if over := g.Failed() == share.ErrMemory; over != c.over {
				t.Fatalf("ended for its memory: %v, want %v (%v)", over, c.over, err)
			}
			if c.over {
				if err := <-told; err != share.ErrMemory {
					t.Error(err)
				}
			}
		})
	}
}
