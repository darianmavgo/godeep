package devtools

import (
	"testing"
	"time"
)

func TestMeter(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	count := func(m *Meter) (drawn, missed int) {
		for _, ok := range m.frames {
			if ok {
				drawn++
			} else {
				missed++
			}
		}
		return drawn, missed
	}
	run := func(n int, gap time.Duration, more bool) *Meter {
		m := &Meter{}
		for i := range n {
			m.Frame(at.Add(time.Duration(i)*gap), more)
		}
		return m
	}
	for _, c := range []struct {
		name          string
		m             *Meter
		drawn, missed int
		rate          float64
	}{
		{"all in time", run(400, FrameTime, true), 180, 0, 60},
		{"with a millisecond's jitter", run(400, FrameTime+time.Millisecond, true), 180, 0, 60},
		{"every other", run(400, 2*FrameTime, true), 90, 90, 30},
		{"clicks now and then", run(20, time.Second, false), 20, 0, 6.6},
		{"a script that holds the page", run(2, time.Second/2, true), 2, 29, 0.6},
	} {
		if drawn, missed := count(c.m); drawn != c.drawn || missed != c.missed {
			t.Errorf("%s: %d frames and %d missed, not %d and %d", c.name, drawn, missed, c.drawn, c.missed)
		}
		if got := c.m.average(); got < c.rate-0.01 || got > c.rate+0.01 {
			t.Errorf("%s: %.2f frames a second, not %.2f", c.name, got, c.rate)
		}
	}
	for _, scale := range []float64{1, 1.5, 2} {
		img := run(90, 2*FrameTime, true).Picture(scale)
		if w, h := img.Rect.Dx(), img.Rect.Dy(); w != int(196*scale) || h != int(128*scale) {
			t.Errorf("at %g the meter is %dx%d", scale, w, h)
		}
	}
}

func TestMeterSwitch(t *testing.T) {
	c := newTalker(t, newTab(t, site(t, map[string]string{"/": "<p>x"})+"/"))
	c.must("DOM.enable", "{}")
	c.must("Overlay.enable", "{}")
	o := c.s.Overlay()
	if c.must("Overlay.setShowFPSCounter", `{"show":true}`); o.Meter() == nil {
		t.Error("no meter")
	}
	if c.must("Overlay.setShowFPSCounter", `{"show":false}`); o.Meter() != nil {
		t.Error("the meter stays")
	}
	c.must("Overlay.setShowFPSCounter", `{"show":true}`)
	if c.must("Overlay.disable", "{}"); o.Meter() != nil {
		t.Error("the meter stays without the overlay")
	}
}
