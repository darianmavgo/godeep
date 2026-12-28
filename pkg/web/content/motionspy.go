package content

import (
	"github.com/darianmavgo/gomium/web/trace"
	"math"
	"strconv"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
)

// MotionInfo is what the developer tools show of an animation: one of a script, or
// an animation or a transition of CSS.
type MotionInfo struct {
	ID                int
	Kind              int    // 1 for an animation of CSS, 2 for a transition, 0 for one of a script
	Name, CSS         string // CSS is the animation's name or the property, also if a script has set an id
	State             string // idle, running, paused or finished
	Pending           bool   // it begins, or stops, with the next frame
	Rate              float64
	Start, Current    float64 // NaN for none; percent if it follows scrolling, as all times are then
	Effect            bool    // the rest is known
	Delay, EndDelay   float64
	From, Times       float64 // Times is infinite for one without an end
	Duration          float64
	Direction, Fill   string
	Easing            string
	Target            *dom.Node
	Pseudo            string
	Offsets           []float64 // of the keyframes, from 0 to 1
	Easings           []string
	Lined             bool // it follows scrolling
	Scroller, Subject *dom.Node
	Across            bool
	Offset, OffsetEnd float64 // px from where scrolling begins
}

// SpyMotions has fn called with each animation of the page as it is made, with
// made, and whenever something of it changes. It returns those that there are. A
// nil fn ends it.
func (p *Page) SpyMotions(fn func(m *MotionInfo, made bool)) []*MotionInfo {
	p.motions.told = fn
	was := p.motions.spy != nil
	p.motions.spy = p.motions.heeded()
	if fn == nil && was && p.motions.spy != nil { // the recording still wants them
		return nil
	}
	if p.Runtime == nil && (fn == nil || p.EnsureJS() != nil) {
		return nil
	}
	rows, _ := p.Runtime.Call("__motionSpy", fn != nil)
	l, _ := rows.([]any)
	var out []*MotionInfo
	for _, row := range l {
		if m := p.motionInfo(row); m != nil {
			out = append(out, m)
		}
	}
	return out
}

// spied is told by the prelude of an animation.
func (p *Page) spied(row any, made bool) {
	if m := p.motionInfo(row); m != nil && p.motions.spy != nil {
		p.motions.spy(m, made)
	}
}

func (p *Page) motionInfo(row any) *MotionInfo {
	a, _ := row.([]any)
	if len(a) < 11 {
		return nil
	}
	word := func(v any) string { s, _ := v.(string); return s }
	num := func(v any) float64 {
		if v == nil {
			return math.NaN()
		}
		return number(v)
	}
	m := &MotionInfo{ID: toIntAny(a[0]), Kind: toIntAny(a[1]), Name: word(a[2]), CSS: word(a[3]), State: word(a[4]), Pending: a[5] == true, Rate: number(a[6]), Start: num(a[7]), Current: num(a[8])}
	if e, _ := a[9].([]any); len(e) == 11 {
		m.Effect = true
		m.Delay, m.EndDelay, m.From, m.Times, m.Duration = number(e[0]), number(e[1]), number(e[2]), number(e[3]), number(e[4])
		if m.Times < 0 {
			m.Times = math.Inf(1)
		}
		m.Direction, m.Fill, m.Easing = word(e[5]), word(e[6]), word(e[7])
		m.Target, m.Pseudo = p.JSDOM.Node(toIntAny(e[8])), word(e[9])
		frames, _ := e[10].([]any)
		for _, f := range frames {
			if one, _ := f.([]any); len(one) == 2 {
				m.Offsets, m.Easings = append(m.Offsets, number(one[0])), append(m.Easings, word(one[1]))
			}
		}
	}
	if l, _ := a[10].([]any); len(l) == 5 {
		m.Lined = true
		m.Scroller, m.Subject, m.Across = p.JSDOM.Node(toIntAny(l[0])), p.JSDOM.Node(toIntAny(l[1])), l[2] == true
		m.Offset, m.OffsetEnd = num(l[3]), num(l[4])
	}
	return m
}

// SteerMotion does something with an animation that SpyMotions told of: pause,
// play, seek to v[0], give it the timing of a duration and a delay, or time, which
// returns how long it has gone. ok is false if it has none.
func (p *Page) SteerMotion(id int, do string, v ...float64) (at float64, ok bool) {
	if p.Runtime == nil {
		return 0, false
	}
	args := []any{id, do}
	for _, one := range v {
		args = append(args, one)
	}
	r, err := p.Runtime.Call("__motionSteer", args...)
	if err != nil || r == nil {
		return 0, false
	}
	return number(r), true
}

// timeline is how the time of the page's transitions and animations goes, that of
// document.timeline.
type timeline struct {
	slow bool // or faster than real time
	rate float64
	from time.Duration // of the page's clock, when that began
	at   time.Duration // the time then

	fromMS, atMS float64 // the same for scripts, whose clock is coarser
}

// MotionRate is how fast that time goes, 1 but for the developer tools.
func (p *Page) MotionRate() float64 {
	if p.motions.line.slow {
		return p.motions.line.rate
	}
	return 1
}

// SetMotionRate has it go rate times as fast from now on, also backwards or not at
// all.
func (p *Page) SetMotionRate(rate float64) {
	l := &p.motions.line
	if rate == p.MotionRate() {
		return
	}
	if p.Runtime == nil && p.EnsureJS() != nil {
		return
	}
	*l = timeline{slow: true, rate: rate, from: p.Runtime.TaskNow(), at: p.motionNow(), fromMS: p.Runtime.TaskMS(), atMS: p.motionMS()}
	for _, run := range p.motions.run {
		p.advance(run, false)
	}
	_, _ = p.Runtime.Call("__motionPace")
}

// motionNow is the time of the page's transitions and animations.
func (p *Page) motionNow() time.Duration {
	now, l := p.Runtime.TaskNow(), &p.motions.line
	if !l.slow {
		return now
	}
	return l.at + time.Duration(float64(now-l.from)*l.rate)
}

// motionMS is motionNow for scripts.
func (p *Page) motionMS() float64 {
	now, l := p.Runtime.TaskMS(), &p.motions.line
	if !l.slow {
		return now
	}
	return l.atMS + (now-l.fromMS)*l.rate
}

// motionWait is how long the page's clock takes for d of that time. ok is false if
// it never comes.
func (p *Page) motionWait(d time.Duration) (wait time.Duration, ok bool) {
	rate := p.MotionRate()
	if rate <= 0 {
		return 0, d <= 0
	}
	return time.Duration(min(float64(d)/rate, float64(longest))), true
}

// heeded is what is to be told of the animations: the Animations panel, a recording, both or none.
func (m *motions) heeded() func(*MotionInfo, bool) {
	told, traced := m.told, m.traced
	switch {
	case told == nil && traced == nil:
		return nil
	case traced == nil:
		return told
	case told == nil:
		return func(i *MotionInfo, _ bool) { traced(i) }
	}
	return func(i *MotionInfo, made bool) { traced(i); told(i, made) }
}

// traceMotions has a recording hear of the animations, or no longer.
func (p *Page) traceMotions(on bool) {
	m := &p.motions
	if p.Runtime == nil || p.trace == nil || on == (m.traced != nil) {
		return
	}
	if m.traced = nil; on {
		m.traced = p.traceMotion(map[int]string{})
	}
	was := m.spy != nil
	if m.spy = m.heeded(); was != (m.spy != nil) {
		_, _ = p.Runtime.Call("__motionSpy", m.spy != nil)
	}
}

// traceMotion records the animations as they come and go. was has the state of each.
func (p *Page) traceMotion(was map[int]string) func(*MotionInfo) {
	const cat = "blink.animations,devtools.timeline,benchmark,rail"
	active := func(state string) bool { return state == "pending" || state == "running" }
	return func(m *MotionInfo) {
		r := p.trace.On()
		state, old := m.State, was[m.ID]
		if m.Pending {
			state = "pending"
		}
		if r == nil || state == old || !active(state) && !active(old) && old == "" {
			return
		}
		was[m.ID] = state
		e := trace.Event{Name: "Animation", Cat: cat, Ph: "n", ID: "0x" + strconv.FormatInt(int64(p.trace.Process)<<32|int64(uint32(m.ID)), 16), At: time.Now(),
			Process: p.trace.Process, Thread: trace.Main, Args: trace.Args{"data": trace.Args{"state": m.State}}}
		switch {
		case !active(old) && active(state):
			e.Ph = "b"
			e.Args = trace.Args{"data": trace.Args{"id": strconv.Itoa(m.ID), "state": m.State, "displayName": m.CSS, "name": "", "nodeId": p.nodeID(m.Target), "nodeName": nodeName(m.Target)}}
		case active(old) && !active(state):
			e.Ph, e.Args = "e", trace.Args{"endData": trace.Args{"state": m.State}}
		}
		r.Add(e)
	}
}
