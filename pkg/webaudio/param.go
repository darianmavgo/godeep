package webaudio

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
)

type eventKind uint8

const (
	noEvent eventKind = iota
	setValue
	linearRamp
	exponentialRamp
	setTarget
	setCurve
	curveEnd
	cancelled
)

type event struct {
	kind     eventKind
	value    float32
	time     float64
	initial  float32 // the value when a ramp was asked for
	constant float64
	duration float64
	curve    []float32
	perSec   float64 // points of the curve
	last     float32 // of the curve
	saved    *event  // what a cancelled one was
	resolved bool    // the value of a cancelled one is known
	fresh    bool    // not rendered yet
}

func (e *event) String() string {
	g := func(v float64, digits int) string {
		s := strconv.FormatFloat(v, 'g', digits, 64)
		return s
	}
	v, at := g(float64(e.value), 6), g(e.time, 16)
	switch e.kind {
	case setValue:
		return "setValueAtTime(" + v + ", " + at + ")"
	case linearRamp:
		return "linearRampToValueAtTime(" + v + ", " + at + ")"
	case exponentialRamp:
		return "exponentialRampToValue(" + v + ", " + at + ")"
	case setTarget:
		return "setTargetAtTime(" + v + ", " + at + ", " + g(e.constant, 16) + ")"
	case setCurve:
		return "setValueCurveAtTime(..., " + at + ", " + g(e.duration, 16) + ")"
	}
	return ""
}

// Param is an AudioParam: a value that events and other nodes change over time.
// It is a port of Chromium's audio_param_handler.cc, with its rounding.
type Param struct {
	g         *Graph
	value     float32
	initial   float32
	low, high float32
	coarse    bool // k-rate
	events    []*event
	in        []*output
	buf       [quantum]float32
	bus       bus
}

func (g *Graph) param(value, low, high float32) *Param {
	return &Param{g: g, value: value, initial: value, low: low, high: high}
}

const farthest = math.MaxFloat32

func clamp32(v, low, high float32) float32 {
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}

func (p *Param) set(v float32) { p.value = clamp32(v, p.low, p.high) }

// final is the value for the whole quantum.
func (p *Param) final() float32 {
	return p.calculate(false, p.buf[:1])[0]
}

// values gives one value for each sample.
func (p *Param) values() []float32 { return p.calculate(!p.coarse, p.buf[:]) }

func (p *Param) calculate(accurate bool, out []float32) []float32 {
	if accurate {
		rate := p.g.rate
		p.set(p.frames(p.g.frame, p.g.frame+len(out), p.value, out, rate, rate))
	} else {
		v := p.value
		if t, ok := p.now(v); ok {
			v = t
		}
		fill(out, v)
		p.set(v)
	}
	if len(p.in) > 0 {
		n := len(out)
		if !accurate {
			n = 1
		}
		for _, o := range p.in {
			b := o.pull()
			if b.silent {
				continue
			}
			p.bus.shape(1)
			p.bus.clear()
			p.bus.add(b, true)
			for i := range out[:n] {
				out[i] += p.bus.ch[0][i]
			}
		}
		if !accurate {
			fill(out, out[0])
		}
		for i, v := range out {
			if v != v {
				v = p.initial
			}
			out[i] = clamp32(v, p.low, p.high)
		}
	}
	return out
}

// accurate reports whether the value can change within a quantum.
func (p *Param) accurate() bool {
	if len(p.in) > 0 {
		return true
	}
	if len(p.events) == 0 {
		return false
	}
	e, rate := p.events[0], p.g.rate
	now, end := float64(p.g.frame)/rate, float64(p.g.frame+quantum)/rate
	if e.time > end && (e.kind == setTarget || e.kind == setValue || e.kind == setCurve) {
		return false
	}
	if len(p.events) >= 2 {
		return true
	}
	switch e.kind {
	case setTarget:
		return e.time <= end
	case setCurve:
		return e.time <= now && now < e.time+e.duration
	}
	return e.time >= now
}

// varies is accurate for a parameter that is a-rate.
func (p *Param) varies() bool { return !p.coarse && p.accurate() }

func badTime(t float64, what string, zero bool) error {
	if t > 0 || zero && t == 0 {
		return nil
	}
	s := strconv.FormatFloat(t, 'g', 6, 64)
	if !zero {
		return &Error{"RangeError", fmt.Sprintf("%s must be a finite positive number: %s", what, s)}
	}
	return &Error{"RangeError", fmt.Sprintf("%s must be a finite non-negative number: %s", what, s)}
}

func (p *Param) SetValueAt(v float32, t float64) error {
	if err := badTime(t, "Time", true); err != nil {
		return err
	}
	return p.insert(&event{kind: setValue, value: v, time: max(t, p.g.now())})
}

func (p *Param) RampTo(kind eventKind, v float32, t float64) error {
	if err := badTime(t, "Time", true); err != nil {
		return err
	}
	if kind == exponentialRamp && v == 0 {
		s := strconv.FormatFloat(float64(v), 'g', 6, 32)
		return &Error{"RangeError", "The float target value provided (" + s + ") should not be in the range (-1.4013e-45, 1.4013e-45)."}
	}
	return p.insert(&event{kind: kind, value: v, time: max(t, p.g.now()), initial: p.value})
}

func (p *Param) SetTargetAt(v float32, t, constant float64) error {
	if err := badTime(t, "Time", true); err != nil {
		return err
	}
	if err := badTime(constant, "Time constant", true); err != nil {
		return err
	}
	t = max(t, p.g.now())
	if constant == 0 {
		return p.insert(&event{kind: setValue, value: v, time: t})
	}
	return p.insert(&event{kind: setTarget, value: v, time: t, constant: constant})
}

func (p *Param) SetCurveAt(curve []float32, t, duration float64) error {
	if err := badTime(t, "Time", true); err != nil {
		return err
	}
	if err := badTime(duration, "Duration", false); err != nil {
		return err
	}
	if len(curve) < 2 {
		return &Error{"InvalidStateError", fmt.Sprintf("The curve length provided (%d) is less than the minimum bound (2).", len(curve))}
	}
	t = max(t, p.g.now())
	last := curve[len(curve)-1]
	err := p.insert(&event{kind: setCurve, time: t, duration: duration, curve: slices.Clone(curve), perSec: float64(len(curve)-1) / duration, last: last})
	if err != nil {
		return err
	}
	return p.insert(&event{kind: curveEnd, value: last, time: t + duration})
}

func (p *Param) insert(e *event) error {
	if n := len(p.events); n > 0 {
		skip := 0
		for i, o := range p.events {
			var next *event
			if i+1 < n {
				next = p.events[i+1]
			}
			if current(o, next, p.g.frame, p.g.rate) {
				break
			}
			skip++
		}
		p.forget(skip)
	}
	e.fresh = true
	if len(p.events) == 0 {
		if e.kind == linearRamp || e.kind == exponentialRamp {
			p.events = append(p.events, &event{kind: setValue, value: e.initial, time: p.g.now(), fresh: true})
		} else {
			p.events = append(p.events, e)
			return nil
		}
	}
	at := len(p.events)
	top := at - 1
	if p.events[top].time > e.time {
		at = sort.Search(at, func(i int) bool { return e.time < p.events[i].time })
		top = at
	}
	overlap := func(o *event) error {
		return &Error{"NotSupportedError", e.String() + " overlaps " + o.String()}
	}
	if e.kind != curveEnd && e.kind != cancelled {
		end := e.time + e.duration
		for i := top; i >= 0; i-- {
			o := p.events[i]
			if o.kind == curveEnd || o.kind == cancelled {
				continue
			}
			switch {
			case e.kind == setCurve && o.kind == setCurve:
				if e.time < o.time+o.duration && o.time < end {
					return overlap(o)
				}
			case e.kind == setCurve:
				if o.time > e.time && o.time < end {
					return overlap(o)
				}
			case o.kind == setCurve:
				if e.time >= o.time && e.time < o.time+o.duration {
					return overlap(o)
				}
			}
			if o.time < e.time {
				break
			}
		}
	}
	p.events = slices.Insert(p.events, at, e)
	return nil
}

func (p *Param) Cancel(t float64) error {
	if err := badTime(t, "Time", true); err != nil {
		return err
	}
	t = max(t, p.g.now())
	for i, e := range p.events {
		if e.time >= t || e.kind == setCurve && e.time+e.duration > t {
			p.events = p.events[:i]
			break
		}
	}
	return nil
}

func (p *Param) Hold(t float64) error {
	if err := badTime(t, "Time", true); err != nil {
		return err
	}
	t = max(t, p.g.now())
	at := 0
	for at < len(p.events) && p.events[at].time <= t {
		at++
	}
	if at > 0 && (p.events[at-1].kind == setTarget || p.events[at-1].kind == setCurve) {
		at--
	} else if at >= len(p.events) {
		return nil
	}
	e := p.events[at]
	var add, then *event
	switch e.kind {
	case linearRamp, exponentialRamp, cancelled:
		from := e
		if e.kind == cancelled {
			from = e.saved
		}
		if from != nil {
			s := *from
			s.saved = nil
			if e.kind == cancelled && e.resolved {
				s.value, s.time = e.value, e.time
			}
			add = &event{kind: cancelled, time: t, saved: &s}
		}
	case setTarget:
		if e.time < t {
			at++
			add = &event{kind: cancelled, time: t}
		}
	case setCurve:
		if e.time < t {
			if t > e.time+e.duration {
				at++
			} else {
				c := *e
				c.duration = t - e.time
				c.last = curveAt(t, e.time, e.duration, e.curve)
				add = &c
				then = &event{kind: setValue, value: c.last, time: e.time + c.duration}
			}
		}
	}
	if at < len(p.events) {
		p.events = p.events[:at]
	}
	if add != nil {
		if err := p.insert(add); err != nil {
			return err
		}
		if then != nil {
			return p.insert(then)
		}
	}
	return nil
}

// now is the value that the events give for the whole quantum.
func (p *Param) now(v float32) (float32, bool) {
	if len(p.events) == 0 || p.g.now() < p.events[0].time {
		return v, false
	}
	var out [1]float32
	return p.frames(p.g.frame, p.g.frame+1, v, out[:], p.g.rate, p.g.rate/quantum), true
}

func (p *Param) frames(start, end int, v float32, out []float32, rate, control float64) float32 {
	p.run(start, end, v, out, rate, control)
	for i, v := range out {
		out[i] = clamp32(v, p.low, p.high)
	}
	return out[len(out)-1]
}

func rampAt(t float64, v1 float32, t1 float64, v2 float32, t2 float64) float32 {
	if t >= t2 {
		return v2
	}
	if t <= t1 {
		return v1
	}
	return float32(float64(v1) + float64(v2-v1)*(t-t1)/(t2-t1))
}

func expAt(t float64, v1 float32, t1 float64, v2 float32, t2 float64) float32 {
	switch {
	case t >= t2:
		return v2
	case t <= t1, math.Signbit(float64(v1)) != math.Signbit(float64(v2)), v1 == 0:
		return v1
	}
	return to32(float64(v1) * math.Pow(float64(v2)/float64(v1), (t-t1)/(t2-t1)))
}

func curveAt(t, t1, duration float64, curve []float32) float32 {
	if t <= t1 || duration <= 0 {
		return curve[0]
	}
	most := float64(len(curve) - 1)
	at := most * ((t - t1) / duration)
	if at >= most {
		return curve[len(curve)-1]
	}
	k := int(at)
	a, b := float64(curve[k]), float64(curve[k+1])
	return float32(a + (at-float64(k))*(b-a))
}

func to32(v float64) float32 {
	return float32(min(max(v, -farthest), farthest))
}

func current(e, next *event, frame int, rate float64) bool {
	if next == nil || next.time*rate >= float64(frame) {
		return true
	}
	at := e.time * rate
	return (e.kind == setValue || e.kind == curveEnd) && at <= float64(frame) && float64(frame) < at+1
}

func converged(v, target float32, now, start, constant float64) bool {
	if now > start+10*constant {
		return true
	}
	if target == 0 {
		return math.Abs(float64(v)) < 4.539992976248485e-05
	}
	return math.Abs(float64(target-v)) < 4.539992976248485e-05*math.Abs(float64(v))
}

func discrete(constant, rate float64) float64 { return 1 - math.Exp(-1/(rate*constant)) }

func (p *Param) forget(n int) {
	if len(p.events) > 1 {
		p.events = slices.Delete(p.events, 0, min(n, len(p.events)-1))
	}
}

func (p *Param) run(start, end int, v float32, out []float32, rate, control float64) {
	if len(p.events) == 0 || float64(end)/rate <= p.events[0].time {
		fill(out, v)
		return
	}
	now := float64(start) / rate
	moved := false
	for _, e := range p.events {
		if e.fresh && e.kind != setCurve && e.kind != curveEnd && e.time < now {
			e.time, moved = now, true
		}
		e.fresh = false
	}
	if moved {
		sort.SliceStable(p.events, func(i, j int) bool { return p.events[i].time < p.events[j].time })
	}

	if last := p.events[len(p.events)-1]; last.time+1.5*quantum/rate < now {
		done := last.kind != setTarget
		if !done && converged(v, last.value, now, last.time, last.constant) {
			v, done = last.value, true
		}
		if done {
			fill(out, v)
			p.forget(len(p.events))
			return
		}
	}

	frame, at := start, 0
	if first := p.events[0].time; first > now {
		to := end
		if f := math.Ceil(first * rate); float64(end) > f {
			to = int(f)
		}
		at = min(to-start, len(out))
		fill(out[:at], v)
		frame += at
	}

	skipped := 0
	for i := 0; i < len(p.events) && at < len(out); i++ {
		e := p.events[i]
		var next *event
		if i+1 < len(p.events) {
			next = p.events[i+1]
		}
		if !current(e, next, frame, rate) {
			skipped++
			continue
		}
		if e.kind == setTarget && next != nil && (next.kind == linearRamp || next.kind == exponentialRamp) {
			// the ramp starts where that is by then
			from := min(max(float64(frame)/rate, e.time), next.time)
			if math.Abs(2*rate*e.time-2*float64(frame)+1) <= 1 {
				if gone := from - e.time; gone > 0 {
					v = float32(float64(e.value) + (float64(v)-float64(e.value))*math.Exp(-gone/e.constant))
				}
			} else {
				v = float32(float64(v) + float64(e.value-v)*discrete(e.constant, control))
			}
			e = &event{kind: setValue, value: v, time: from}
			p.events[i] = e
		}
		v1, t1 := e.value, e.time
		v2, t2, kind := v1, float64(end)/rate+1, noEvent
		if next != nil {
			v2, t2, kind = next.value, next.time, next.kind
			if s := next.saved; next.kind == cancelled && s != nil && e.kind != setCurve && e.kind != setTarget {
				kind = s.kind
				if !next.resolved {
					if s.kind == linearRamp {
						v2 = rampAt(next.time, v1, t1, s.value, s.time)
					} else {
						v2 = expAt(next.time, v1, t1, s.value, s.time)
					}
					next.value, next.resolved = v2, true
				}
			}
		}
		toEnd := end
		if float64(end) > t2*rate {
			toEnd = int(math.Ceil(t2 * rate))
		}
		to := max(min(toEnd-start, len(out)), at)
		part := out[at:to]
		switch {
		case kind == linearRamp:
			frame, v = ramp(part, frame, v, t1, t2, v1, v2, rate)
			if len(part) == 0 && at > 0 {
				v = out[at-1]
			}
			at = to
		case kind == exponentialRamp:
			frame, v = expRamp(part, frame, t1, t2, v1, v2, rate)
			at = to
		case e.kind == setTarget:
			frame, v = target(part, frame, toEnd, v, e, rate, control)
			at = to
		case e.kind == setCurve:
			frame, v = curve(part, frame, end, e, v, rate)
			at = to
		case e.kind == cancelled:
			if e.resolved {
				v = e.value
			} else if f := t1 * rate; i >= 1 && f <= float64(frame) && float64(frame) < f+1 {
				if l := p.events[i-1]; l.kind == setTarget {
					v = float32(float64(v) + float64(l.value-v)*discrete(l.constant, control))
				}
			}
			fill(part, v)
			frame, at = toEnd, to
		default:
			v = e.value
			fill(part, v)
			frame, at = toEnd, to
		}
	}
	p.forget(skipped)
	fill(out[at:], v)
}

func ramp(out []float32, frame int, v float32, t1, t2 float64, v1, v2 float32, rate float64) (int, float32) {
	k := float32(0)
	if d := t2 - t1; d > 1.17549435e-38 {
		k = float32(1 / d)
	}
	diff := v2 - v1
	i := 0
	if len(out) >= 4 { // Chromium counts on in fours
		from := float32(min(max(float64(frame)/rate, t1), t2) - t1)
		step, kd := float32(1/rate), k*diff
		var x [4]float32
		for j := range x {
			x[j] = float32(float32(step*float32(j))+from)*kd + v1
		}
		inc := float32(4 / rate * float64(k) * float64(diff))
		for ; i+4 <= len(out); i += 4 {
			for j := range x {
				out[i+j] = x[j]
				x[j] += inc
			}
		}
		v = out[i-1]
		frame += i
	}
	for ; i < len(out); i++ {
		x := float32((min(max(float64(frame)/rate, t1), t2) - t1) * float64(k))
		v = v1 + x*diff
		out[i] = v
		frame++
	}
	return frame, v
}

func expRamp(out []float32, frame int, t1, t2 float64, v1, v2 float32, rate float64) (int, float32) {
	n := len(out)
	if math.Signbit(float64(v1)) != math.Signbit(float64(v2)) || v1 == 0 {
		fill(out, v1)
		return frame + n, v1
	}
	d := t2 - t1
	if d <= 0 {
		fill(out, v2)
		return frame + n, v2
	}
	by := math.Pow(float64(v2)/float64(v1), 1/(d*rate))
	v := expAt(min(max(float64(frame)/rate, t1), t2), v1, t1, v2, t2)
	sum := float64(v)
	for i := range out {
		v = to32(sum)
		sum *= by
		out[i] = v
	}
	if float64(frame+n) > t2*rate-0.5 {
		v = v2
	}
	return frame + n, v
}

func target(out []float32, frame, toEnd int, v float32, e *event, rate, control float64) (int, float32) {
	goal, by := e.value, discrete(e.constant, control)
	if f := e.time * rate; f <= float64(frame) && float64(frame) < f+1 {
		if gone := float64(frame)/rate - e.time; gone > 0 {
			v = float32(float64(goal) + (float64(v)-float64(goal))*math.Exp(-gone/e.constant))
		}
	} else {
		v = float32(float64(v) + float64(goal-v)*by)
	}
	if converged(v, goal, float64(frame)/rate, e.time, e.constant) {
		fill(out, goal)
		return frame + len(out), v
	}
	c0 := float32(by)
	c1 := c0 * (2 - c0)
	c2 := c0 * (float32((c0-3)*c0) + 3)
	c3 := c0 * (float32(c0*(float32((4-c0)*c0)-6)) + 4)
	i := 0
	for ; i+4 <= len(out); i += 4 {
		d := goal - v
		out[i], out[i+1], out[i+2], out[i+3] = v, v+float32(d*c0), v+float32(d*c1), v+float32(d*c2)
		v += float32(d * c3)
	}
	sum := float64(v)
	for ; i < len(out); i++ {
		out[i] = float32(sum)
		sum += (float64(goal) - sum) * by
	}
	if len(out) > 0 {
		v = out[len(out)-1]
	}
	return toEnd, v
}

func curve(out []float32, frame, end int, e *event, v float32, rate float64) (int, float32) {
	n := len(out)
	c, most := e.curve, float64(len(e.curve)-1)
	step := e.perSec / rate
	to := end
	if f := math.Ceil(rate * (e.time + e.duration)); float64(end) > f {
		to = int(f)
	}
	part := out[:min(max(to-frame, 0), n)]
	from := 0.0
	if e.time < float64(frame)/rate {
		if off := float64(frame) - e.time*rate; off > 0 {
			from = min(step*off, most)
		}
	}
	step = min(step, most)
	v = e.last
	i := 0
	f32, s32, m32 := float32(from), float32(step), float32(len(c)-1)
	for ; i+4 <= len(part); i += 4 {
		for j := range 4 {
			x := f32 + float32(float32(i+j)*s32)
			k0, k1 := int(min(x, m32)), int(min(x+1, m32))
			d := min(x-float32(k0), 1)
			v = c[k0] + float32((c[k1]-c[k0])*d)
			part[i+j] = v
		}
	}
	for ; i < len(part); i++ {
		x := from + float64(i)*step
		k0 := len(c) - 1
		if x < float64(len(c)) {
			k0 = int(x)
		}
		k1 := min(k0+1, len(c)-1)
		v = float32(float64(c[k0]) + float64(c[k1]-c[k0])*min(x-float64(k0), 1))
		part[i] = v
	}
	if len(part) < n {
		v = e.last
		fill(out[len(part):], v)
	}
	return frame + n, v
}

func fill(b []float32, v float32) {
	for i := range b {
		b[i] = v
	}
}

// Error is one that a script gets, with the name of its class or DOMException.
type Error struct{ Name, Text string }

func (e *Error) Error() string { return strings.TrimSpace(e.Name + ": " + e.Text) }

// Kinds of ramps.
const (
	LinearRamp      = linearRamp
	ExponentialRamp = exponentialRamp
)

// Range is the value that a parameter begins with, and its limits.
func (p *Param) Range() (first, low, high float32) { return p.initial, p.low, p.high }

// SetCoarse makes a parameter k-rate or a-rate.
func (p *Param) SetCoarse(coarse bool) { p.coarse = coarse }

// Set sets the value. With mark that is an event at the present time too, as
// when a page sets it.
func (p *Param) Set(v float32, mark bool) error {
	p.set(v)
	if mark {
		return p.SetValueAt(p.value, p.g.now())
	}
	return nil
}

// Param makes a parameter for a Worklet.
func (g *Graph) Param(value, low, high float32) *Param { return g.param(value, low, high) }
