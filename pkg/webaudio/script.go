package webaudio

import "math"

// Script is a ScriptProcessorNode.
type Script struct {
	// Fire gets each full block. What it gives to Play is heard after the block
	// that begins now.
	Fire func(which int, in [][]float32)

	size    int
	in, out [2][][]float32
	at, on  int
}

func block(channels, size int) [][]float32 {
	b := make([][]float32, channels)
	for i := range b {
		b[i] = make([]float32, size)
	}
	return b
}

// Script makes a node that a function computes in blocks of size samples.
func (g *Graph) Script(size, in, out int) (*Node, *Script) {
	k := &Script{size: size}
	for i := range 2 {
		k.in[i], k.out[i] = block(in, size), block(out, size)
	}
	n := g.node(k, 1, max(out, 1))
	n.count, n.mode = in, Explicit
	return n, k
}

func (k *Script) tail() (float64, float64) { return math.Inf(1), math.Inf(1) }

func (k *Script) process(n *Node) {
	in, out := n.in[0].signal(), n.out[0].bus
	for i, c := range k.in[k.on] {
		if i < len(in.ch) {
			copy(c[k.at:], in.ch[i])
		} else {
			clear(c[k.at : k.at+quantum])
		}
	}
	for i, c := range out.ch {
		if i < len(k.out[k.on]) {
			copy(c, k.out[k.on][i][k.at:k.at+quantum])
		} else {
			clear(c)
		}
	}
	if k.at = (k.at + quantum) % k.size; k.at != 0 {
		return
	}
	if k.Fire != nil {
		k.Fire(k.on, k.in[k.on])
	}
	k.on ^= 1
}

// Play sets what is heard in place of the last block with that number.
func (k *Script) Play(which int, out [][]float32) {
	for i, c := range k.out[which] {
		if i < len(out) {
			clear(c[copy(c, out[i]):])
		}
	}
}

// Worklet is an AudioWorkletNode.
type Worklet struct {
	// Run computes a quantum. An input without connections has no channels,
	// a parameter that doesn't change has one value. It returns whether the
	// node sounds without input too, and false for ok when it has failed.
	Run func(in, out [][][]float32, params [][]float32) (more, ok bool)

	follows bool // as many channels out as in
	source  bool
	done    bool
	extra   []*bus
	args    [2][][][]float32
	values  [][]float32
}

// Worklet makes a node that a function computes. With no channels given it
// has one output channel for each input, or follows its only input.
func (g *Graph) Worklet(inputs, outputs int, channels []int, params []*Param) (*Node, *Worklet) {
	k := &Worklet{follows: channels == nil && inputs == 1 && outputs == 1, source: true}
	if channels == nil {
		for range outputs {
			channels = append(channels, 1)
		}
	}
	n := g.node(k, inputs, channels...)
	n.params = params
	k.extra = make([]*bus, outputs)
	k.args = [2][][][]float32{make([][][]float32, inputs), make([][][]float32, outputs)}
	k.values = make([][]float32, len(params))
	return n, k
}

func (k *Worklet) quiet() bool { return k.done }

func (k *Worklet) tail() (float64, float64) {
	if k.done {
		return 0, 0
	}
	return math.Inf(1), 0
}

func (k *Worklet) size(n *Node, in int) int {
	if k.follows || len(n.out) == 0 {
		return in
	}
	return n.out[0].want
}

func (k *Worklet) process(n *Node) {
	fed := false
	for i, in := range n.in {
		if k.args[0][i] = nil; len(in.live) > 0 {
			fed = true
			b := in.signal()
			if b.silent {
				for _, c := range b.ch {
					clear(c)
				}
			}
			k.args[0][i] = b.ch
		}
	}
	if !k.source && !fed {
		k.finish()
	}
	if k.done || k.Run == nil {
		for _, o := range n.out {
			o.bus.wipe()
		}
		return
	}
	for i, o := range n.out {
		b := o.bus
		if !o.heard() {
			if k.extra[i] == nil || len(k.extra[i].ch) != len(b.ch) {
				k.extra[i] = newBus(len(b.ch))
			}
			b = k.extra[i]
		}
		for _, c := range b.ch {
			clear(c)
		}
		k.args[1][i] = b.ch
	}
	for i, p := range n.params {
		k.values[i] = p.buf[:1]
		if p.varies() {
			v := p.values()
			for _, x := range v {
				if x != v[0] {
					k.values[i] = v
					break
				}
			}
		} else {
			p.buf[0] = p.final()
		}
	}
	more, ok := k.Run(k.args[0], k.args[1], k.values)
	k.source = more
	if !ok {
		for _, o := range n.out {
			o.bus.wipe()
		}
	}
	if !ok || !more && !fed {
		k.finish()
	}
}

func (k *Worklet) finish() { k.done, k.Run = true, nil }

// Tap hands on what reaches it: a MediaStreamAudioDestinationNode.
type Tap struct{ Out func([][]float32) }

func (g *Graph) Tap(channels int) (*Node, *Tap) {
	k := &Tap{}
	n := g.node(k, 1, channels)
	n.count, n.mode = channels, Explicit
	return n, k
}

// quiet: what records it gets silence too.
func (k *Tap) quiet() bool { return false }

func (k *Tap) process(n *Node) {
	in := n.in[0].signal()
	for i, c := range n.out[0].bus.ch {
		copy(c, in.ch[min(i, len(in.ch)-1)])
	}
	if k.Out != nil {
		k.Out(n.out[0].bus.ch)
	}
}

// Feed plays what a function gives it: a media element or a stream.
type Feed struct {
	// In fills a quantum of that many channels, or returns false.
	In func(ch [][]float32) bool
}

func (g *Graph) Feed(channels int) (*Node, *Feed) {
	k := &Feed{}
	return g.node(k, 0, channels), k
}

func (k *Feed) quiet() bool { return k.In == nil }

func (k *Feed) process(n *Node) {
	if b := n.out[0].bus; !k.In(b.ch) {
		b.wipe()
	}
}

// SetChannels changes how many channels a Feed has.
func (n *Node) SetChannels(c int) { n.g.resize(n.out[0], c) }

// Size is how many samples a block has.
func (k *Script) Size() int { return k.size }
