package share

import (
	"context"
	"testing"
)

func TestRounds(t *testing.T) {
	m := NewMemory(1000, 3000)
	var used uint64
	m.used = func() uint64 { return used }
	at := uint64(0)
	for i, c := range []struct {
		used  uint64
		round uint32
		most  uint64
	}{
		{500, 0, 1000},
		{1100, 1, 1000}, // over the limit of one
		{1200, 1, 1000},
		{1400, 2, 1000},
		{600, 2, 1000},
		{1100, 3, 1000}, // it was less in between
		{3500, 4, 1000}, // over all: a third of it is the limit
		{1700, 4, 1000}, // less than half
		{1700, 5, 1000},
	} {
		used = c.used
		if at = m.look(at); m.round.Load() != c.round || m.most() != c.most {
			t.Errorf("%d: at %d bytes in round %d, each may have %d, want round %d and %d", i, c.used, m.round.Load(), m.most(), c.round, c.most)
		}
	}
	m = NewMemory(2000, 3000)
	m.used = func() uint64 { return 3001 }
	m.look(0)
	if m.most() != 1000 {
		t.Errorf("when the program has too much, each may have %d, want 1000", m.most())
	}
}

// The scripts of a group that has too much end, all of them, and others go on.
func TestLimit(t *testing.T) {
	m := NewMemory(1000, 3000)
	m.used = func() uint64 { return 1500 }
	var told []error
	bad, good := New(Only(4)), New(Only(4))
	bad.Limit(m)
	good.Limit(m)
	bad.OnFail(func(err error) { told = append(told, err) })
	run := func(g *Group, size uint64) context.Context {
		r := g.Runner()
		r.Size = func() uint64 { return size }
		ctx, end := r.Context(context.Background())
		t.Cleanup(end)
		return ctx
	}
	big, worker, other := run(bad, 1200), run(bad, 10), run(good, 900)
	if big.Err() != nil {
		t.Error("it ended before anybody looked")
	}
	m.look(0)
	if big.Err() != ErrMemory || worker.Err() != ErrMemory || big.Err() != ErrMemory {
		t.Error("the group goes on")
	}
	if other.Err() != nil || good.Failed() != nil {
		t.Error("another group ended")
	}
	if len(told) != 1 || told[0] != ErrMemory {
		t.Errorf("the owner heard %v", told)
	}
}
