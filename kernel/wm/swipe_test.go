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

func TestGestureTracker(t *testing.T) {
	run := func(fingers, dx, dy int) Gesture {
		var g gestureTracker
		for i := range fingers {
			g.touch(touchAt(i, true, i*10, 100))
		}
		var out Gesture
		for i := range fingers {
			if got := g.touch(touchAt(i, true, i*10+dx, 100+dy)); got != GestureNone {
				out = got
			}
		}
		return out
	}

	// 1 and 2 fingers ignored
	if got := run(1, 200, 0); got != GestureNone {
		t.Errorf("1 finger = %v", got)
	}
	if got := run(2, 0, 200); got != GestureNone {
		t.Errorf("2 fingers = %v", got)
	}

	// 3- and 4-finger directional swipes
	for _, n := range []int{3, 4} {
		if got := run(n, 120, 0); got != GestureSpaceRight {
			t.Errorf("%df right = %v", n, got)
		}
		if got := run(n, -120, 0); got != GestureSpaceLeft {
			t.Errorf("%df left = %v", n, got)
		}
		if got := run(n, 0, 120); got != GestureMissionControl {
			t.Errorf("%df up = %v", n, got)
		}
		if got := run(n, 0, -120); got != GestureAppExpose {
			t.Errorf("%df down = %v", n, got)
		}
	}

	// 4-finger radial spread -> Show Desktop
	var g gestureTracker
	start := [4][2]int{{100, 100}, {120, 100}, {100, 120}, {120, 120}}
	end := [4][2]int{{0, 0}, {220, 0}, {0, 220}, {220, 220}}
	for i, pt := range start {
		g.touch(touchAt(i, true, pt[0], pt[1]))
	}
	var got Gesture
	for i, pt := range end {
		if x := g.touch(touchAt(i, true, pt[0], pt[1])); x != GestureNone {
			got = x
		}
	}
	if got != GestureShowDesktop {
		t.Errorf("4f spread = %v, want GestureShowDesktop", got)
	}
}
