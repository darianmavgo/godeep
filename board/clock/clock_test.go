package clock

import (
	"testing"
	"time"
)

// Now never goes back, tells short times apart, and stays with time.Now.
func TestNow(t *testing.T) {
	last, steps, back := Now(), 0, time.Duration(0)
	for begin := time.Now(); time.Since(begin) < 50*time.Millisecond; {
		at := Now()
		if d := at.Sub(last); d < 0 {
			back = min(back, d)
		} else if d > 0 && d < 100*time.Microsecond {
			steps++
		}
		last = at
		if off := at.Sub(time.Now()); off > 100*time.Millisecond {
			t.Fatal("ahead of time.Now by", off)
		}
	}
	if steps < 1000 || back != 0 {
		t.Error(steps, "short steps, and back by", back)
	}
}
