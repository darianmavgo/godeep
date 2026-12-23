package mixer

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func steady(v float64, n int) Source {
	return func() (float64, float64, bool) { n--; return v, -v, n >= 0 }
}

func start(f func(context.Context)) bool { go f(context.Background()); return true }

// collect is what m gives until its sounds end.
func collect(m *Mixer, vs ...*voice) (out []float64) {
	m.voices = vs
	for {
		l, r, ok := m.next()
		if !ok {
			return out
		}
		if l != -r {
			panic("left and right are mixed up")
		}
		out = append(out, l)
	}
}

func newVoice(s Source) *voice { return &voice{next: s, done: make(chan error, 1)} }

func TestSum(t *testing.T) {
	a, b := newVoice(steady(0.25, 5)), newVoice(steady(0.5, 2))
	m := &Mixer{Lead: 2}
	m.lead = 1
	if got, want := collect(m, a, b), []float64{0, 0.75, 0.75, 0.25, 0.25, 0.25}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
	select {
	case err := <-b.done: // two samples after its last
		if err != nil {
			t.Error(err)
		}
	default:
		t.Error("the short sound didn't end while the other went on")
	}
	if len(m.ending) != 1 || m.ending[0] != a {
		t.Error("the last sound ended before it was heard")
	}
	if got := collect(&Mixer{}, newVoice(steady(0.75, 1)), newVoice(steady(0.75, 1))); !slices.Equal(got, []float64{1}) {
		t.Errorf("too loud: %v", got)
	}
}

func TestQuiet(t *testing.T) {
	v := newVoice(steady(0, 1000))
	if n := len(collect(&Mixer{Quiet: 10}, v)); n != 9 {
		t.Errorf("%d samples", n)
	}
	if err := <-v.done; err != ErrQuiet {
		t.Error(err)
	}
}

func TestPanicEndsOneSound(t *testing.T) {
	bad, good := newVoice(func() (float64, float64, bool) { panic("x") }), newVoice(steady(0.5, 3))
	if got := collect(&Mixer{}, bad, good); len(got) != 3 {
		t.Errorf("%v", got)
	}
	if err := <-bad.done; err == nil {
		t.Error("no error")
	}
}

// drain plays as fast as samples come.
func drain(ctx context.Context, next Source) error {
	for ctx.Err() == nil {
		if _, _, ok := next(); !ok {
			return nil
		}
	}
	return ctx.Err()
}

func TestPlayTogether(t *testing.T) {
	calls := 0
	m := &Mixer{Go: start, Out: func(ctx context.Context, next Source) error { calls++; return drain(ctx, next) }}
	// A sound that never ends, silent or not, doesn't keep others out.
	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() { first <- m.Play(ctx, func() (float64, float64, bool) { return 0, 0, true }) }()
	for range 3 {
		if err := m.Play(t.Context(), steady(0.1, 1000)); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	// And after everything stopped, it starts again.
	before := calls
	if err := m.Play(t.Context(), steady(0.1, 1000)); err != nil || calls != before+1 {
		t.Errorf("again: %v, %d calls after %d", err, calls, before)
	}
}

func TestCardFails(t *testing.T) {
	broken := errors.New("broken")
	m := &Mixer{Go: start, Out: func(context.Context, Source) error { return broken }}
	for range 2 {
		if err := m.Play(t.Context(), steady(1, 1)); err != broken {
			t.Error(err)
		}
	}
	m.Go = func(func(context.Context)) bool { return false }
	if err := m.Play(t.Context(), steady(1, 1)); err != errDown {
		// The run of the failed play may still be ending.
		time.Sleep(10 * time.Millisecond)
		if err = m.Play(t.Context(), steady(1, 1)); err != errDown {
			t.Error(err)
		}
	}
}
