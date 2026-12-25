package webaudio

import "math"

type state uint8

const (
	unscheduled state = iota
	scheduled
	playing
	finished
)

// Schedule is when a source starts and stops.
type Schedule struct {
	state      state
	start, end float64 // end is negative while it isn't known
}

type source interface {
	kernel
	schedule() *Schedule
}

func (s *Schedule) schedule() *Schedule { return s }
func (s *Schedule) quiet() bool         { return s.state == unscheduled || s.state == finished }

func (s *Schedule) finish(n *Node) {
	if s.state != finished {
		s.state = finished
		n.g.ended = append(n.g.ended, n)
		if n.g.Ended != nil {
			n.g.Ended(n)
		}
	}
}

func (s *Schedule) expire(n *Node) {
	now := n.g.now()
	if s.end >= 0 && now >= s.end {
		s.finish(n)
		return
	}
	if b, ok := n.k.(*BufferSource); ok && (!b.looped || b.timed) && b.data != nil && b.slowest > 0 {
		d := b.length
		if !b.timed {
			d = float64(b.data.Len) / float64(b.data.Rate)
		}
		if now > s.start+d/b.slowest+256/n.g.rate {
			s.finish(n)
		}
	}
}

var (
	errTwice = &Error{"InvalidStateError", "cannot call start more than once."}
	errStop  = &Error{"InvalidStateError", "cannot call stop without calling start first."}
)

// Start lets a source start at a time.
func (n *Node) Start(when float64) error {
	s := n.k.(source).schedule()
	if s.state != unscheduled {
		return errTwice
	}
	s.start = max(when, n.g.now())
	s.state = scheduled
	n.g.active = append(n.g.active, n)
	n.hold()
	return nil
}

// Stop lets a source stop at a time.
func (n *Node) Stop(when float64) error {
	s := n.k.(source).schedule()
	if s.state == unscheduled {
		return errStop
	}
	s.end = max(0, when)
	return nil
}

// Started reports whether Start has been called.
func (n *Node) Started() bool { return n.k.(source).schedule().state != unscheduled }

// span is the part of the quantum that the source sounds in: how many samples
// from which on, and how far before its first sample it starts.
func (s *Schedule) span(n *Node) (from, count int, off float64) {
	g, b := n.g, n.out[0].bus
	rate, begin, stop := g.rate, float64(g.frame), float64(g.frame+quantum)
	first, last := toFrame(s.start, rate), 0.0
	if s.end >= 0 {
		if last = toFrame(s.end, rate); last <= begin {
			s.finish(n)
		}
	}
	if s.state == unscheduled || s.state == finished || first >= stop {
		return 0, 0, 0
	}
	if s.state == scheduled {
		s.state = playing
		off = s.start*rate - first
	}
	if first > begin {
		from = int(first - begin)
	}
	count = quantum - from
	for _, c := range b.ch {
		clear(c[:from])
	}
	if s.end >= 0 && last >= begin && last <= stop {
		if last < stop {
			at := int(last - begin)
			count = max(count-(quantum-at), 0)
			for _, c := range b.ch {
				clear(c[at:])
			}
		}
		s.finish(n)
	}
	return from, count, off
}

// Constant is a ConstantSourceNode.
type Constant struct {
	Schedule
	Offset *Param
}

func (g *Graph) Constant(offset float32) (*Node, *Constant) {
	k := &Constant{Schedule{end: -1}, g.param(offset, -farthest, farthest)}
	return g.node(k, 0, 1), k
}

func (k *Constant) process(n *Node) {
	b := n.out[0].bus
	from, count, _ := k.span(n)
	if count == 0 {
		b.wipe()
		return
	}
	if k.Offset.varies() {
		copy(b.ch[0][from:from+count], k.Offset.values()[from:])
		return
	}
	v := k.Offset.steady()
	if v == 0 {
		b.wipe()
		return
	}
	fill(b.ch[0][from:from+count], v)
}

// wipe is clear for a bus that is being written.
func (b *bus) wipe() {
	b.silent = false
	b.clear()
}

// steady is the value of a parameter that doesn't change in this quantum.
func (p *Param) steady() float32 {
	if p.accurate() {
		return p.final()
	}
	return p.Value()
}

// Value is the parameter's value now.
func (p *Param) Value() float32 {
	if v, ok := p.now(p.value); ok {
		p.set(v)
	}
	return p.value
}

// Buffer is the sound of an AudioBuffer.
type Buffer struct {
	Data [][]float32 // nil for a channel whose array is gone
	Len  int
	Rate float32
}

// BufferSource is an AudioBufferSourceNode.
type BufferSource struct {
	Schedule
	Rate, Detune *Param

	data             *Buffer
	loop, looped     bool
	loopFrom, loopTo float64 // as the page set them, in seconds
	first, last      float64 // the part that is played, in samples of the buffer
	grain, timed     bool
	offset, length   float64
	at, played       float64
	slowest          float64
}

func (g *Graph) BufferSource(rate, detune float32) (*Node, *BufferSource) {
	k := &BufferSource{Schedule: Schedule{end: -1}, slowest: math.Inf(1),
		Rate: g.param(rate, -farthest, farthest), Detune: g.param(detune, -farthest, farthest)}
	k.Rate.coarse, k.Detune.coarse = true, true
	return g.node(k, 0, 1), k
}

func (k *BufferSource) duration() float64 { return float64(k.data.Len) / float64(k.data.Rate) }

// Set gives the source its buffer, or none.
func (k *BufferSource) Set(n *Node, b *Buffer) {
	k.data = b
	if b != nil {
		n.g.resize(n.out[0], len(b.Data))
		if k.grain {
			k.clampGrain()
		}
	}
	k.loopPoints()
	if b == nil || !k.grain {
		k.at = 0
	}
	k.played = 0
}

func (k *BufferSource) clampGrain() {
	d := k.duration()
	k.offset = min(max(k.offset, 0), d)
	if !k.timed {
		k.length = math.Inf(1)
	}
	rate := float64(k.data.Rate)
	if k.Rate.Value() == 1 && k.Detune.Value() == 0 {
		k.at = math.Round(math.Round(k.offset*rate*1024) / 1024)
	} else {
		k.at = k.offset * rate
	}
}

// SetLoop sets loop, loopStart and loopEnd.
func (k *BufferSource) SetLoop(loop bool, from, to float64) {
	k.looped = loop
	k.loop, k.loopFrom, k.loopTo = loop, from, to
	k.loopPoints()
}

func (k *BufferSource) loopPoints() {
	k.first, k.last = 0, 0
	if k.data == nil {
		return
	}
	d, rate, n := k.duration(), float64(k.data.Rate), float64(k.data.Len)
	k.last = n
	if !k.loop {
		return
	}
	from, to := min(max(k.loopFrom, 0), d), d
	if k.loopTo != 0 {
		to = min(max(k.loopTo, 0), d)
	}
	if from >= to {
		return
	}
	if from > 0 {
		k.first = nearFrame(from, rate)
	}
	if to < d {
		k.last = nearFrame(to, rate)
	}
	if k.first >= k.last {
		k.first, k.last = 0, n
	}
}

func nearFrame(t, rate float64) float64 {
	f := t * rate
	if r := math.Round(f); math.Abs(f-r) <= max(r, 1)*(10*0x1p-52) {
		return r
	}
	return f
}

// StartAt is Start with an offset into the buffer and, if timed, a duration.
func (k *BufferSource) StartAt(n *Node, when, offset, length float64, timed bool) error {
	if err := n.Start(when); err != nil {
		return err
	}
	k.grain, k.timed, k.offset, k.length = true, timed, offset, length
	if k.data != nil {
		k.clampGrain()
	}
	return nil
}

func (k *BufferSource) speed(rate float64) float64 {
	v := float64(k.data.Rate) / rate * float64(k.Rate.final())
	v *= math.Pow(2, float64(k.Detune.final()/1200))
	if v != v {
		return 1
	}
	v = min(max(v, -1024), 1024)
	k.slowest = min(k.slowest, v)
	return v
}

func (k *BufferSource) process(n *Node) {
	b := n.out[0].bus
	if k.data == nil {
		b.wipe()
		if k.state != unscheduled {
			k.finish(n)
		}
		return
	}
	if len(b.ch) != len(k.data.Data) {
		b.wipe()
		return
	}
	from, count, off := k.span(n)
	if count == 0 || !k.play(n, b, from, count, off) {
		b.wipe()
	}
}

func (k *BufferSource) rest(n *Node, b *bus, from, to int) {
	for _, c := range b.ch {
		clear(c[from:to])
	}
	k.finish(n)
}

func (k *BufferSource) play(n *Node, b *bus, from, count int, off float64) bool {
	size := float64(k.data.Len)
	first, last := k.first, k.last
	span := last - first
	if size == 0 || span <= 0 {
		k.finish(n)
		return false
	}
	speed := k.speed(n.g.rate)
	if math.Abs(speed) > span {
		return false
	}
	at := k.at
	if speed >= 0 {
		if k.loop && at >= last {
			at = first
		}
		at = min(at, size-1)
		k.at = at
		if off < 0 && speed != 0 {
			skip := math.Abs(off * speed)
			at += skip
			k.played += skip
		}
	} else {
		if k.loop && at < first {
			at = first
			k.at = at
		}
		if off < 0 {
			skip := math.Abs(off * speed)
			at -= skip
			k.played += skip
		}
	}
	to, end := from, from+count
	for ; to < end && at >= size; to++ {
		for _, c := range b.ch {
			c[to] = 0
		}
		at += speed
		if speed == 0 {
			break
		}
	}
	left, stopping := end-to, false
	if k.timed {
		if most := k.length*float64(k.data.Rate) - k.played; most <= 0 {
			left, stopping = 0, true
		} else if speed != 0 {
			if f := math.Ceil(most / math.Abs(speed)); f < float64(left) {
				left, stopping = int(f), true
			}
		}
	}
	if !k.loop && (speed >= 0 && at >= size || speed < 0 && at < 0) {
		at = min(max(at, 0), size)
		left, stopping = 0, true
	}
	if speed == 1 && at == math.Floor(at) && span == math.Floor(span) && last == math.Floor(last) {
		to, at = k.copy(n, b, to, left, at)
	} else {
		to, at = k.interpolate(n, b, to, left, at, speed)
	}
	if speed != 0 {
		k.played += float64(to-from) * math.Abs(speed)
	}
	if stopping {
		k.rest(n, b, to, end)
	}
	k.at = at
	return true
}

func (k *BufferSource) copy(n *Node, b *bus, to, left int, at float64) (int, float64) {
	r, last, span := int(at), int(k.last), int(k.last-k.first)
	for left > 0 {
		c := min(max(last-r, 0), left)
		for i, d := range b.ch {
			if s := k.data.Data[i]; len(s) >= r+c {
				copy(d[to:to+c], s[r:])
			} else {
				clear(d[to : to+c])
			}
		}
		to += c
		r += c
		left -= c
		if r >= last {
			if !k.loop {
				k.rest(n, b, to, to+left)
				r = min(r, k.data.Len)
				break
			}
			r = last - span + (r-last)%span
		}
	}
	return to, float64(r)
}

func (k *BufferSource) interpolate(n *Node, b *bus, to, left int, at, speed float64) (int, float64) {
	first, last, size := k.first, k.last, k.data.Len
	span := last - first
	for i := range left {
		over := left - i - 1
		r := int(max(at, 0))
		f := at - float64(r)
		r2 := r + 1
		if k.loop && float64(r) < last && float64(r2) >= last {
			w := 0.0
			if span >= 1 {
				w = at + 1 - span
			} else {
				w = first + math.Mod(at+1-first, span)
			}
			r2 = int(max(w, 0))
		} else if r2 >= size {
			r2 = r
		}
		for c, d := range b.ch {
			s := k.data.Data[c]
			if len(s) == 0 {
				d[to] = 0
				continue
			}
			i1, i2 := min(r, len(s)-1), min(r2, len(s)-1)
			if i1 == i2 && i1 >= 1 {
				x, y := float64(s[i1-1]), float64(s[i1])
				d[to] = to32(y + (y-x)*f)
			} else {
				d[to] = to32((1-f)*float64(s[i1]) + f*float64(s[i2]))
			}
		}
		to++
		at += speed
		if speed >= 0 && at >= last {
			if !k.loop {
				k.rest(n, b, to, to+over)
				at = min(at, float64(size))
				break
			}
			at = last - span + math.Mod(at-last, span)
		} else if speed < 0 && at < first {
			if !k.loop {
				k.rest(n, b, to, to+over)
				at = max(0, at)
				break
			}
			at = first + span - math.Mod(first-at, span)
		}
	}
	return to, at
}
