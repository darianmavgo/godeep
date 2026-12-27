package gomiumgio

import (
	"strings"
	"testing"
	"time"

	"godeep/pkg/gioapp"
)

// The log is told every ten seconds of video what the frames took, and nothing
// when none runs.
func TestPaceIsLogged(t *testing.T) {
	var log []string
	win := New(theme(), Options{Go: func(_ string, fn func()) { go fn() }, MediaLog: func(s string) {
		if strings.HasPrefix(s, "window: ") {
			log = append(log, s)
		}
	}}, "about:blank")
	defer win.tab().close()
	drawn := 100
	win.ScreenTimes = func() (int, time.Duration, time.Duration) {
		drawn += 100
		return drawn, time.Duration(drawn) * 2 * time.Millisecond, time.Duration(drawn) * 5 * time.Millisecond
	}
	at := time.Now()
	frames := func(video bool) {
		for i := range 1100 {
			at = at.Add(10 * time.Millisecond)
			if i == 500 {
				at = at.Add(30 * time.Millisecond)
			}
			if video {
				win.pace.video = at
			}
			win.pace.now[stagePaint] = 3 * time.Millisecond
			win.Drawn(gioapp.Times{Begun: at, Frame: 4 * time.Millisecond, Draw: 2 * time.Millisecond, Give: time.Millisecond})
		}
	}
	frames(false)
	if len(log) > 0 {
		t.Fatalf("without a video: %q", log)
	}
	frames(true)
	want := "window: 99.7 frames a second, 1 more than 20 ms after the last, 0 without the page, page painted whole 0 times; ms: tasks 0.0/0.0/0.0, layout 0.0/0.0/0.0, " +
		"paint 3.0/3.0/3.0, draw 2.0/2.0/2.0, hand over 1.0/1.0/1.0, all 7.0/7.0/7.0, every 10.0/10.0/40.0; screen: 10.0 frames a second, draw 2.0, show 5.0"
	if len(log) != 1 || log[0] != want {
		t.Fatalf("got  %q\nwant %q", log, want)
	}

	// countWhole formats top reasons in descending order.
	p := &pace{from: at}
	for i := range p.took {
		p.took[i] = []time.Duration{10 * time.Millisecond}
	}
	p.countWhole("restyle:look")
	p.countWhole("changed")
	p.countWhole("changed")
	p.countWhole("")
	line := p.line(time.Second, win)
	if !strings.Contains(line, "page painted whole 4 times (changed=2, other=1, restyle:look=1)") {
		t.Fatalf("unexpected wholeWhy breakdown: %q", line)
	}
}
