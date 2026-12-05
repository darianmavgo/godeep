package wm

import (
	"testing"

	"godeep/kernel/input"
)

func touchAt(id int, down bool, x, y int) input.Event {
	return input.Event{Kind: input.Touch, Code: uint16(id), Down: down, X: int32(x), Y: int32(y)}
}

func TestSwipeThreeFingersOnce(t *testing.T) {
	var s swipe
	for _, id := range []int{0, 1, 2} {
		if d := s.touch(touchAt(id, true, id*10, 0)); d != 0 {
			t.Fatalf("down %d -> %d", id, d)
		}
	}
	// A short move does not switch.
	s.touch(touchAt(0, true, 20, 0))
	s.touch(touchAt(1, true, 30, 0))
	if d := s.touch(touchAt(2, true, 40, 0)); d != 0 {
		t.Fatalf("short %d", d)
	}
	s.touch(touchAt(0, true, 100, 2))
	s.touch(touchAt(1, true, 110, 2))
	if d := s.touch(touchAt(2, true, 120, 2)); d != 1 {
		t.Fatalf("right %d", d)
	}
	s.touch(touchAt(0, true, 200, 2))
	s.touch(touchAt(1, true, 210, 2))
	if d := s.touch(touchAt(2, true, 220, 2)); d != 0 {
		t.Fatalf("repeat %d", d)
	}
	// Lift, then a leftward gesture.
	for _, id := range []int{0, 1, 2} {
		s.touch(touchAt(id, false, 0, 0))
	}
	for _, id := range []int{0, 1, 2} {
		s.touch(touchAt(id, true, 200, 0))
	}
	s.touch(touchAt(0, true, 100, 0))
	s.touch(touchAt(1, true, 110, 0))
	if d := s.touch(touchAt(2, true, 120, 0)); d != -1 {
		t.Fatalf("left %d", d)
	}
}

func TestSwipeIgnoresOneAndTwoFingers(t *testing.T) {
	var s swipe
	s.touch(touchAt(0, true, 0, 0))
	if d := s.touch(touchAt(0, true, 200, 0)); d != 0 {
		t.Fatalf("one %d", d)
	}
	s.touch(touchAt(1, true, 0, 0))
	s.touch(touchAt(0, true, 200, 0))
	if d := s.touch(touchAt(1, true, 200, 0)); d != 0 {
		t.Fatalf("two %d", d)
	}
}

func TestSwipeIgnoresVertical(t *testing.T) {
	var s swipe
	for _, id := range []int{0, 1, 2} {
		s.touch(touchAt(id, true, 0, 0))
	}
	s.touch(touchAt(0, true, 40, 100))
	s.touch(touchAt(1, true, 40, 100))
	if d := s.touch(touchAt(2, true, 40, 100)); d != 0 {
		t.Fatalf("vertical %d", d)
	}
}
