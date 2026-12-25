// Package webaudio renders the graphs of the Web Audio API: sources, filters,
// panners and the rest, 128 samples at a time. It follows the code of
// Chromium's modules/webaudio and platform/audio, down to where that rounds
// to 32 bits, so that a page gets the same samples.
package webaudio

import "math"

const quantum = 128

// MaxChannels is the most channels that a connection has.
const MaxChannels = 32

// bus is what flows over a connection in one quantum.
type bus struct {
	ch     [][]float32
	silent bool // all zero
}

func newBus(channels int) *bus {
	b := new(bus)
	b.shape(channels)
	return b
}

func (b *bus) shape(channels int) {
	if len(b.ch) == channels {
		return
	}
	all := make([]float32, channels*quantum)
	b.ch = make([][]float32, channels)
	for i := range b.ch {
		b.ch[i] = all[i*quantum : (i+1)*quantum : (i+1)*quantum]
	}
	b.silent = true
}

func (b *bus) clear() {
	if b.silent {
		return
	}
	for _, c := range b.ch {
		clear(c)
	}
	b.silent = true
}

func addTo(to, from []float32) {
	for i, v := range from {
		to[i] += v
	}
}

func addScaled(to, from []float32, by float32) {
	for i, v := range from {
		to[i] += float32(v * by)
	}
}

func scaled(to, from []float32, by float32) {
	for i, v := range from {
		to[i] = v * by
	}
}

// add mixes another bus into this one.
func (b *bus) add(from *bus, speakers bool) {
	if from.silent {
		return
	}
	b.silent = false
	mix(b.ch, from.ch, speakers)
}

const half = float32(0.70710677) // the square root of a half

func mix(to, from [][]float32, speakers bool) {
	n, m := len(from), len(to)
	if n != m && speakers {
		switch [2]int{n, m} {
		case [2]int{1, 2}, [2]int{1, 4}:
			addTo(to[0], from[0])
			addTo(to[1], from[0])
			return
		case [2]int{1, 6}:
			addTo(to[2], from[0])
			return
		case [2]int{2, 4}, [2]int{2, 6}:
			addTo(to[0], from[0])
			addTo(to[1], from[1])
			return
		case [2]int{4, 6}:
			addTo(to[0], from[0])
			addTo(to[1], from[1])
			addTo(to[4], from[2])
			addTo(to[5], from[3])
			return
		case [2]int{2, 1}:
			addScaled(to[0], from[0], 0.5)
			addScaled(to[0], from[1], 0.5)
			return
		case [2]int{4, 1}:
			for _, c := range from {
				addScaled(to[0], c, 0.25)
			}
			return
		case [2]int{6, 1}:
			addScaled(to[0], from[0], half)
			addScaled(to[0], from[1], half)
			addTo(to[0], from[2])
			addScaled(to[0], from[4], 0.5)
			addScaled(to[0], from[5], 0.5)
			return
		case [2]int{4, 2}:
			for i := range 2 {
				addScaled(to[i], from[i], 0.5)
				addScaled(to[i], from[i+2], 0.5)
			}
			return
		case [2]int{6, 2}:
			for i := range 2 {
				addTo(to[i], from[i])
				addScaled(to[i], from[2], half)
				addScaled(to[i], from[4+i], half)
			}
			return
		case [2]int{6, 4}:
			for i := range 2 {
				addTo(to[i], from[i])
				addScaled(to[i], from[2], half)
				addTo(to[2+i], from[4+i])
			}
			return
		}
	}
	for i := range min(n, m) {
		addTo(to[i], from[i])
	}
}

// CountMode says how a node counts the channels of an input.
type CountMode uint8

const (
	Max CountMode = iota
	ClampedMax
	Explicit
)

// kernel is what one kind of node does with its inputs.
type kernel interface {
	process(n *Node)
}

// lasting kernels go on sounding after their input has ended.
type lasting interface {
	tail() (tail, latency float64)
}

// sized kernels hear how many channels their first input has now, and answer
// how many come out.
type sized interface {
	size(n *Node, in int) int
}

// quieted kernels say themselves when there is nothing to hear.
type quieted interface {
	quiet() bool
}

// Node is one node of a graph.
type Node struct {
	g        *Graph
	k        kernel
	in       []*input
	out      []*output
	params   []*Param
	count    int
	mode     CountMode
	discrete bool

	at       int // the quantum it has been rendered for
	loud     float64
	refs     int
	disabled bool
	tailing  bool
	auto     bool // is rendered without a listener too
}

type input struct {
	n        *Node
	outs     []*output
	live     []*output // outs as the running quantum sees it
	channels int
	bus      *bus
	dirty    bool
}

type output struct {
	n      *Node
	bus    *bus
	want   int
	dirty  bool
	on     bool
	in     []*input
	params []*Param
}

// Graph is an audio context's nodes and their time.
type Graph struct {
	rate   float64
	frame  int
	inputs []*input
	outs   []*output
	autos  []*Node
	tails  []*Node
	active []*Node
	ended  []*Node
	waves  [4]*Wave
	dest   *Node
	Listen *Listener

	// Ended is told of each source that has finished.
	Ended func(*Node)
}

// New makes a graph whose destination has that many channels.
func New(rate float32, channels int) *Graph {
	g := &Graph{rate: float64(rate)}
	g.dest = g.node(destination{}, 1, 0)
	g.dest.count, g.dest.mode = channels, Explicit
	g.mark(g.dest.in[0])
	g.Listen = newListener(g)
	return g
}

// Dest is the node that everything heard is connected to.
func (g *Graph) Dest() *Node { return g.dest }

// Frame is the number of samples rendered so far.
func (g *Graph) Frame() int { return g.frame }

func (g *Graph) now() float64 { return float64(g.frame) / g.rate }

// Now is the time of the graph in seconds.
func (g *Graph) Now() float64 { return g.now() }

// Rate is the sample rate.
func (g *Graph) Rate() float64 { return g.rate }

type destination struct{}

func (destination) process(*Node) {}

func (g *Graph) node(k kernel, inputs int, outputs ...int) *Node {
	n := &Node{g: g, k: k, count: 2, at: -1}
	for range inputs {
		n.in = append(n.in, &input{n: n, channels: 1, bus: newBus(1)})
	}
	for _, c := range outputs {
		if c > 0 {
			n.out = append(n.out, &output{n: n, bus: newBus(c), want: c, on: true})
		}
	}
	return n
}

// SetMix sets channelCount, channelCountMode and channelInterpretation.
func (n *Node) SetMix(count int, mode CountMode, discrete bool) {
	n.count, n.mode, n.discrete = count, mode, discrete
	for _, in := range n.in {
		n.g.mark(in)
	}
}

func (g *Graph) mark(in *input) {
	if !in.dirty {
		in.dirty = true
		g.inputs = append(g.inputs, in)
	}
}

func (g *Graph) resize(o *output, channels int) {
	o.want = channels
	if !o.dirty {
		o.dirty = true
		g.outs = append(g.outs, o)
	}
}

func (in *input) update() {
	in.live = append(in.live[:0], in.outs...)
	c := in.n.count
	if in.n.mode != Explicit {
		c = 1
		for _, o := range in.outs {
			c = max(c, len(o.bus.ch))
		}
		if in.n.mode == ClampedMax {
			c = min(c, in.n.count)
		}
	}
	n := in.n
	if k, ok := n.k.(sized); ok && in == n.in[0] {
		if c := k.size(n, c); c != n.out[0].want || c != len(n.out[0].bus.ch) {
			n.out[0].want = c
			n.out[0].update()
		}
	}
	if c != in.channels {
		in.channels = c
		in.bus.shape(c)
	}
}

func (o *output) update() {
	if len(o.bus.ch) == o.want {
		return
	}
	o.bus.shape(o.want)
	for _, in := range o.in {
		in.update()
	}
}

// settle brings channel counts, automatic nodes and tails up to date.
func (g *Graph) settle() {
	for i := 0; i < len(g.inputs); i++ {
		in := g.inputs[i]
		in.dirty = false
		in.update()
	}
	g.inputs = g.inputs[:0]
	for i := 0; i < len(g.outs); i++ {
		o := g.outs[i]
		o.dirty = false
		o.update()
	}
	g.outs = g.outs[:0]
	var over []*Node
	keep := g.tails[:0]
	for _, n := range g.tails {
		switch {
		case !n.tailing:
		case n.hushed():
			n.tailing = false
			over = append(over, n)
		default:
			keep = append(keep, n)
		}
	}
	clear(g.tails[len(keep):])
	g.tails = keep
	for _, n := range over {
		n.disable()
	}
}

func (n *Node) hushed() bool {
	if k, ok := n.k.(quieted); ok {
		return k.quiet()
	}
	t := n.loud
	if k, ok := n.k.(lasting); ok {
		a, b := k.tail()
		t += a + b
	}
	return t < n.g.now()
}

func (n *Node) run() {
	if n.at == n.g.frame {
		return
	}
	n.at = n.g.frame
	silent := true
	for _, in := range n.in {
		silent = in.pull().silent && silent
	}
	if silent && n.hushed() {
		for _, o := range n.out {
			o.bus.clear()
		}
		for _, p := range n.params {
			p.values()
		}
		return
	}
	for _, o := range n.out {
		o.bus.silent = false
	}
	n.k.process(n)
	if !silent {
		n.loud = float64(n.g.frame+quantum) / n.g.rate
	}
}

func (o *output) pull() *bus {
	o.n.run()
	return o.bus
}

// signal is the bus of the input in this quantum.
func (in *input) signal() *bus {
	if len(in.live) == 1 && in.n.mode == Max {
		return in.live[0].bus
	}
	return in.bus
}

func (in *input) pull() *bus {
	if len(in.live) == 1 && in.n.mode == Max {
		return in.live[0].pull()
	}
	in.bus.clear()
	for _, o := range in.live {
		in.bus.add(o.pull(), !in.n.discrete)
	}
	return in.bus
}

func (o *output) heard() bool { return len(o.in)+len(o.params) > 0 }

func (n *Node) heard() bool {
	for _, o := range n.out {
		if o.on && o.heard() {
			return true
		}
	}
	return false
}

// Render renders one quantum into out, one slice for each channel of the
// destination.
func (g *Graph) Render(out [][]float32) {
	g.Listen.update()
	g.settle()
	g.stop()
	g.dest.at = g.frame
	b := g.dest.in[0].pull()
	for i, c := range out {
		if i < len(b.ch) {
			copy(c, b.ch[i])
		} else {
			clear(c)
		}
	}
	for i := 0; i < len(g.autos); {
		n := g.autos[i]
		if len(n.in) > 0 && len(n.in[0].live) == 0 {
			// nobody can hear it start again but through a new connection
			n.auto = false
			g.autos = append(g.autos[:i], g.autos[i+1:]...)
			continue
		}
		if !n.heard() {
			n.run()
		}
		i++
	}
	for _, n := range g.ended {
		n.release()
	}
	clear(g.ended)
	g.ended = g.ended[:0]
	g.settle()
	g.frame += quantum
}

// stop ends the sources whose time is over though nobody renders them.
func (g *Graph) stop() {
	for i := 0; i < len(g.active); {
		n := g.active[i]
		s := n.k.(source).schedule()
		if s.state != finished {
			s.expire(n)
		}
		if s.state == finished {
			g.active = append(g.active[:i], g.active[i+1:]...)
			continue
		}
		i++
	}
}

func (g *Graph) needed(n *Node) {
	switch n.k.(type) {
	case *Analyser, *Script, *Worklet, *Tap:
		if !n.auto {
			n.auto = true
			g.autos = append(g.autos, n)
		}
	}
}

func index[T comparable](s []T, v T) int {
	for i, x := range s {
		if x == v {
			return i
		}
	}
	return -1
}

func without[T comparable](s []T, v T) []T {
	i := index(s, v)
	if i < 0 {
		return s
	}
	return append(append(make([]T, 0, len(s)), s[:i]...), s[i+1:]...) // the graph may be going through the old one
}

// Connect connects an output of n to an input of to.
func (n *Node) Connect(to *Node, out, in int) {
	o, i := n.out[out], to.in[in]
	if index(o.in, i) >= 0 {
		return
	}
	o.in = append(o.in, i)
	if !o.on {
		return
	}
	i.outs = append(i.outs, o)
	n.g.mark(i)
	n.g.needed(to)
	to.hold()
}

// ConnectParam connects an output of n to a parameter.
func (n *Node) ConnectParam(p *Param, out int) {
	o := n.out[out]
	if index(o.params, p) < 0 {
		o.params = append(o.params, p)
		p.in = append(p.in, o)
	}
}

// Connected reports whether an output of n goes to an input of to.
func (n *Node) Connected(to *Node, out, in int) bool { return index(n.out[out].in, to.in[in]) >= 0 }

// ConnectedParam reports whether an output of n goes to a parameter.
func (n *Node) ConnectedParam(p *Param, out int) bool { return index(n.out[out].params, p) >= 0 }

// Disconnect undoes Connect.
func (n *Node) Disconnect(to *Node, out, in int) {
	o, i := n.out[out], to.in[in]
	if index(o.in, i) >= 0 {
		o.cut(i)
	}
}

func (o *output) cut(i *input) {
	o.in = without(o.in, i)
	if index(i.outs, o) >= 0 {
		i.outs = without(i.outs, o)
		o.n.g.mark(i)
		i.n.release()
	}
}

// DisconnectParam undoes ConnectParam.
func (n *Node) DisconnectParam(p *Param, out int) {
	o := n.out[out]
	o.params = without(o.params, p)
	p.in = without(p.in, o)
}

// DisconnectAll undoes all connections of an output.
func (n *Node) DisconnectAll(out int) {
	o := n.out[out]
	for len(o.in) > 0 {
		o.cut(o.in[0])
	}
	for len(o.params) > 0 {
		n.DisconnectParam(o.params[0], out)
	}
}

func (n *Node) hold() {
	n.refs++
	n.tailing = false
	if n.disabled {
		n.enable()
	}
}

func (n *Node) release() {
	n.refs--
	if n.refs == 0 {
		n.fade()
	}
}

func (n *Node) fade() {
	if n.refs > 1 || n.disabled {
		return
	}
	if n.lasts() {
		if !n.tailing {
			n.tailing = true
			if index(n.g.tails, n) < 0 {
				n.g.tails = append(n.g.tails, n)
			}
		}
		return
	}
	n.disable()
}

func (n *Node) lasts() bool {
	switch k := n.k.(type) {
	case *Panner:
		return k.hrtf != nil
	case lasting:
		return true
	}
	return false
}

func (n *Node) disable() {
	n.disabled = true
	for _, o := range n.out {
		if !o.on {
			continue
		}
		o.on = false
		for _, i := range o.in {
			if index(i.outs, o) >= 0 {
				i.outs = without(i.outs, o)
				n.g.mark(i)
				i.n.fade()
			}
		}
	}
}

func (n *Node) enable() {
	n.disabled = false
	for _, o := range n.out {
		if o.on {
			continue
		}
		o.on = true
		for _, i := range o.in {
			if index(i.outs, o) < 0 {
				i.outs = append(i.outs, o)
				n.g.mark(i)
				n.g.needed(i.n)
				i.n.tailing = false
				if i.n.disabled && i.n.refs > 0 {
					i.n.enable()
				}
			}
		}
	}
}

// toFrame is the first sample at or after a time.
func toFrame(t, rate float64) float64 {
	return math.Ceil(math.Round(t*rate*1024) / 1024)
}

// Kernel is what the node does: a *Gain, an *Oscillator or another.
func (n *Node) Kernel() any { return n.k }

// Params are the parameters that a page sees, in the order of its interface.
func (n *Node) Params() []*Param {
	switch k := n.k.(type) {
	case *Constant:
		return []*Param{k.Offset}
	case *Oscillator:
		return []*Param{k.Frequency, k.Detune}
	case *BufferSource:
		return []*Param{k.Rate, k.Detune}
	case *Biquad:
		return []*Param{k.Frequency, k.Detune, k.Q, k.Gain}
	}
	return n.params
}

// Outputs is how many outputs the node has.
func (n *Node) Outputs() int { return len(n.out) }

// Inputs is how many inputs the node has.
func (n *Node) Inputs() int { return len(n.in) }
