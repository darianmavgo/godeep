package input

import (
	"testing"
	"time"
)

func TestTapDetectorSingleFinger(t *testing.T) {
	var d TapDetector
	t0 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	if _, ok := d.Touch(Event{Kind: Touch, Code: 0, Down: true, X: 100, Y: 100, Time: t0}); ok {
		t.Fatal("tap fired on down")
	}
	// Small jitter (< 8px: dx=3, dy=4 -> dist=5) still counts as a tap.
	if _, ok := d.Touch(Event{Kind: Touch, Code: 0, Down: true, X: 103, Y: 104, Time: t0.Add(40 * time.Millisecond)}); ok {
		t.Fatal("tap fired on move")
	}
	btn, ok := d.Touch(Event{Kind: Touch, Code: 0, Down: false, X: 103, Y: 104, Time: t0.Add(90 * time.Millisecond)})
	if !ok || btn != 0 {
		t.Fatalf("single-finger tap: got (%d, %v), want (0, true)", btn, ok)
	}
}

func TestTapDetectorTwoFingerRightClick(t *testing.T) {
	var d TapDetector
	t0 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	d.Touch(Event{Kind: Touch, Code: 0, Down: true, X: 100, Y: 100, Time: t0})
	d.Touch(Event{Kind: Touch, Code: 1, Down: true, X: 140, Y: 100, Time: t0.Add(15 * time.Millisecond)})
	if _, ok := d.Touch(Event{Kind: Touch, Code: 0, Down: false, X: 101, Y: 100, Time: t0.Add(180 * time.Millisecond)}); ok {
		t.Fatal("two-finger tap fired while second finger still down")
	}
	btn, ok := d.Touch(Event{Kind: Touch, Code: 1, Down: false, X: 141, Y: 100, Time: t0.Add(205 * time.Millisecond)})
	if !ok || btn != 1 {
		t.Fatalf("two-finger tap (205ms < 220ms): got (%d, %v), want (1, true)", btn, ok)
	}
}

func TestTapDetectorDragDoesNotTap(t *testing.T) {
	var d TapDetector
	t0 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	d.Touch(Event{Kind: Touch, Code: 0, Down: true, X: 100, Y: 100, Time: t0})
	d.Touch(Event{Kind: Touch, Code: 0, Down: true, X: 112, Y: 100, Time: t0.Add(30 * time.Millisecond)})
	// Even if it returns to the start position before lifting, the drag cancelled it.
	if btn, ok := d.Touch(Event{Kind: Touch, Code: 0, Down: false, X: 100, Y: 100, Time: t0.Add(60 * time.Millisecond)}); ok {
		t.Fatalf("drag triggered tap button %d", btn)
	}
}

func TestTapDetectorTimeoutsAndThreeFinger(t *testing.T) {
	var d TapDetector
	t0 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	// Single finger held >= 200ms -> not a tap.
	d.Touch(Event{Kind: Touch, Code: 0, Down: true, X: 10, Y: 10, Time: t0})
	if btn, ok := d.Touch(Event{Kind: Touch, Code: 0, Down: false, X: 10, Y: 10, Time: t0.Add(200 * time.Millisecond)}); ok {
		t.Fatalf("slow 1-finger touch triggered tap %d", btn)
	}

	// Two fingers held >= 220ms -> not a tap.
	t1 := t0.Add(time.Second)
	d.Touch(Event{Kind: Touch, Code: 0, Down: true, X: 10, Y: 10, Time: t1})
	d.Touch(Event{Kind: Touch, Code: 1, Down: true, X: 20, Y: 10, Time: t1.Add(10 * time.Millisecond)})
	d.Touch(Event{Kind: Touch, Code: 0, Down: false, X: 10, Y: 10, Time: t1.Add(210 * time.Millisecond)})
	if btn, ok := d.Touch(Event{Kind: Touch, Code: 1, Down: false, X: 20, Y: 10, Time: t1.Add(220 * time.Millisecond)}); ok {
		t.Fatalf("slow 2-finger touch triggered tap %d", btn)
	}

	// Three fingers -> not a tap.
	t2 := t1.Add(time.Second)
	d.Touch(Event{Kind: Touch, Code: 0, Down: true, X: 10, Y: 10, Time: t2})
	d.Touch(Event{Kind: Touch, Code: 1, Down: true, X: 20, Y: 10, Time: t2.Add(5 * time.Millisecond)})
	d.Touch(Event{Kind: Touch, Code: 2, Down: true, X: 30, Y: 10, Time: t2.Add(10 * time.Millisecond)})
	d.Touch(Event{Kind: Touch, Code: 0, Down: false, X: 10, Y: 10, Time: t2.Add(40 * time.Millisecond)})
	d.Touch(Event{Kind: Touch, Code: 1, Down: false, X: 20, Y: 10, Time: t2.Add(45 * time.Millisecond)})
	if btn, ok := d.Touch(Event{Kind: Touch, Code: 2, Down: false, X: 30, Y: 10, Time: t2.Add(50 * time.Millisecond)}); ok {
		t.Fatalf("3-finger touch triggered tap %d", btn)
	}
}

func TestTapDetectorCancelSuppressesDuplicateClick(t *testing.T) {
	var d TapDetector
	t0 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	d.Touch(Event{Kind: Touch, Code: 0, Down: true, X: 50, Y: 50, Time: t0})
	d.Cancel() // physical or driver-synthesized button event occurred
	if btn, ok := d.Touch(Event{Kind: Touch, Code: 0, Down: false, X: 50, Y: 50, Time: t0.Add(50 * time.Millisecond)}); ok {
		t.Fatalf("cancelled touch triggered tap %d", btn)
	}

	// Subsequent tap works normally.
	t1 := t0.Add(time.Second)
	d.Touch(Event{Kind: Touch, Code: 0, Down: true, X: 50, Y: 50, Time: t1})
	if btn, ok := d.Touch(Event{Kind: Touch, Code: 0, Down: false, X: 50, Y: 50, Time: t1.Add(50 * time.Millisecond)}); !ok || btn != 0 {
		t.Fatalf("subsequent tap failed: got (%d, %v), want (0, true)", btn, ok)
	}
}
