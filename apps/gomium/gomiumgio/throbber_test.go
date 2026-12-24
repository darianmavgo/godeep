package gomiumgio

import (
	"math"
	"testing"
	"time"
)

func TestThrobberAngles(t *testing.T) {
	near := func(a, b float64) bool { return math.Abs(a-b) < 0.6 }
	for _, c := range []struct {
		name         string
		arc          func(time.Duration) (float64, float64)
		at           time.Duration
		start, sweep float64
	}{
		{"waiting starts at 12 o'clock", waitingArc, 0, -90, 0},
		{"waiting grows counter-clockwise", waitingArc, 330 * time.Millisecond, -180, 90},
		{"waiting is half a circle at most", waitingArc, 1320 * time.Millisecond, -450, 180},
		{"spinning starts small", spinningArc, 0, 265, 5},
		{"spinning shrinks from three quarters", spinningArc, 666 * time.Millisecond, 270 + 360*666.0/1568, -270},
	} {
		if start, sweep := c.arc(c.at); !near(start, c.start) || !near(sweep, c.sweep) {
			t.Errorf("%s: %.1f, %.1f, want %.1f, %.1f", c.name, start, sweep, c.start, c.sweep)
		}
	}
	if a, b := fastOutSlowIn(0), fastOutSlowIn(1); a > 0.001 || b < 0.999 {
		t.Errorf("easing runs from %f to %f", a, b)
	}
}
