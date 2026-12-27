package gomiumgio

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"godeep/pkg/gioapp"
)

// pace is how the window's frames went while a video ran, for Options.MediaLog:
// which of a picture's steps from the page to the screen holds it up.
type pace struct {
	video time.Time // when the page last said that one runs
	now   [stages]time.Duration
	took  [stages][]time.Duration // of the frames since from
	from  time.Time
	last  time.Time // when the last frame began

	alone    int // frames without the page, whose tasks took too long
	whole    int // frames for which all of the page was painted
	wholeWhy map[string]int

	screen     int // Window.ScreenTimes at from
	draw, show time.Duration
}

const (
	stageTasks  = iota // the page's timers and scripts, for as long as the window waits
	stageLayout        // what they changed laid out
	stagePaint         // the page painted
	stageDraw          // the window drawn
	stageGive          // given to the window manager
	stageAll
	stageEvery // from the beginning of one frame to that of the next
	stages
)

var stageNames = [stages]string{"tasks", "layout", "paint", "draw", "hand over", "all", "every"}

// Drawn takes the times of a frame that has ended.
func (w *Window) Drawn(t gioapp.Times) {
	p := &w.pace
	log := w.tab().opt.MediaLog
	if t.Begun.Sub(p.video) > time.Second || log == nil {
		if p.from != (time.Time{}) || p.now != [stages]time.Duration{} {
			*p = pace{video: p.video}
		}
		return
	}
	p.now[stageDraw], p.now[stageGive], p.now[stageAll] = t.Draw, t.Give, t.Frame+t.Draw+t.Give
	if p.from.IsZero() {
		p.from = t.Begun
		p.screen, p.draw, p.show = w.screenTimes()
	} else {
		p.now[stageEvery] = t.Begun.Sub(p.last)
		for i, d := range p.now {
			p.took[i] = append(p.took[i], d)
		}
	}
	p.last, p.now = t.Begun, [stages]time.Duration{}
	past := t.Begun.Sub(p.from)
	if past < paceEvery || len(p.took[0]) == 0 {
		return
	}
	log(p.line(past, w))
	*p = pace{video: p.video, last: t.Begun, from: t.Begun}
	p.screen, p.draw, p.show = w.screenTimes()
}

const paceEvery = 10 * time.Second

func (w *Window) screenTimes() (frames int, draw, show time.Duration) {
	if w.ScreenTimes == nil {
		return 0, 0, 0
	}
	return w.ScreenTimes()
}

// line is what the log is told: of each step the middle, the 95th of a hundred
// and the longest time, in milliseconds.
func (p *pace) line(past time.Duration, w *Window) string {
	n := len(p.took[0])
	late := 0
	for _, d := range p.took[stageEvery] {
		if d > 20*time.Millisecond {
			late++
		}
	}
	var steps []string
	for i, all := range p.took {
		slices.Sort(all)
		ms := func(at int) float64 { return all[at].Seconds() * 1000 }
		steps = append(steps, fmt.Sprintf("%s %.1f/%.1f/%.1f", stageNames[i], ms(n/2), ms(n*95/100), ms(n-1)))
	}
	whole := fmt.Sprintf("page painted whole %d times", p.whole)
	if p.whole > 0 && len(p.wholeWhy) > 0 {
		type kv struct {
			k string
			v int
		}
		var list []kv
		for k, v := range p.wholeWhy {
			list = append(list, kv{k, v})
		}
		slices.SortFunc(list, func(a, b kv) int {
			if a.v != b.v {
				return b.v - a.v
			}
			return strings.Compare(a.k, b.k)
		})
		var parts []string
		for _, it := range list[:min(4, len(list))] {
			parts = append(parts, fmt.Sprintf("%s=%d", it.k, it.v))
		}
		whole += " (" + strings.Join(parts, ", ") + ")"
	}
	out := fmt.Sprintf("window: %.1f frames a second, %d more than 20 ms after the last, %d without the page, %s; ms: %s",
		float64(n)/past.Seconds(), late, p.alone, whole, strings.Join(steps, ", "))
	if frames, draw, show := w.screenTimes(); frames > p.screen {
		k := 1000 / float64(frames-p.screen)
		out += fmt.Sprintf("; screen: %.1f frames a second, draw %.1f, show %.1f", float64(frames-p.screen)/past.Seconds(), (draw-p.draw).Seconds()*k, (show-p.show).Seconds()*k)
	}
	return out
}

func (p *pace) countWhole(why string) {
	p.whole++
	if why == "" {
		why = "other"
	}
	if p.wholeWhy == nil {
		p.wholeWhy = map[string]int{}
	}
	p.wholeWhy[why]++
}
