package avd

import (
	"math/rand"
	"testing"
)

func TestSpace(t *testing.T) {
	const page = 16384
	s := space{from: cachedBase, to: cachedBase + 64*page}
	live := map[uint64]uint64{}
	full := 0
	for i := range 20000 {
		if rand.Intn(5) < 3 {
			n := uint64(1+rand.Intn(12)) * page
			at, ok := s.take(n)
			if !ok {
				full++
				continue
			}
			if at < s.from || at+n > s.to {
				t.Fatalf("%d: %#x+%#x is outside", i, at, n)
			}
			for a, m := range live {
				if at < a+m && a < at+n {
					t.Fatalf("%d: %#x+%#x overlaps %#x+%#x", i, at, n, a, m)
				}
			}
			live[at] = n
		} else {
			for a := range live {
				s.give(a)
				delete(live, a)
				break
			}
		}
	}
	if full == 0 {
		t.Error("it never filled up")
	}
	for a := range live {
		s.give(a)
	}
	if at, ok := s.take(64 * page); !ok || at != s.from {
		t.Errorf("all of it once empty: %#x, %v", at, ok)
	}
	if _, ok := s.take(page); ok {
		t.Error("room in a full space")
	}
}
