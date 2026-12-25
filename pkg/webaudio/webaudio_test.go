package webaudio

import (
	"math"
	"testing"
)

// listen renders n quanta of the graph.
func listen(g *Graph, channels, n int) [][]float32 {
	out := make([][]float32, channels)
	q := make([][]float32, channels)
	for i := range q {
		q[i] = make([]float32, quantum)
	}
	for range n {
		g.Render(q)
		for i := range q {
			out[i] = append(out[i], q[i]...)
		}
	}
	return out
}

func near(t *testing.T, what string, got float32, want float64) {
	t.Helper()
	if d := math.Abs(float64(got) - want); !(d < 1e-5) {
		t.Errorf("%s: %v, want %v", what, got, want)
	}
}

func TestGainFollowsItsAutomation(t *testing.T) {
	g := New(1000, 1)
	src, _ := g.Constant(1)
	n, k := g.Gain(0.5)
	src.Connect(n, 0, 0)
	n.Connect(g.Dest(), 0, 0)
	if err := src.Start(0); err != nil {
		t.Fatal(err)
	}
	if err := k.Gain.SetValueAt(0, 0.1); err != nil {
		t.Fatal(err)
	}
	if err := k.Gain.RampTo(LinearRamp, 1, 0.2); err != nil {
		t.Fatal(err)
	}
	out := listen(g, 1, 3)[0]
	near(t, "before", out[50], 0.5)
	near(t, "the ramp's beginning", out[100], 0)
	near(t, "its middle", out[150], 0.5)
	near(t, "after it", out[300], 1)
}

func TestTwoSourcesAddUpAndEnd(t *testing.T) {
	g := New(48000, 2)
	ended := 0
	g.Ended = func(*Node) { ended++ }
	for _, v := range []float32{0.25, 0.5} {
		n, _ := g.Constant(v)
		n.Connect(g.Dest(), 0, 0)
		if err := n.Start(0); err != nil {
			t.Fatal(err)
		}
		if err := n.Stop(200.0 / 48000); err != nil {
			t.Fatal(err)
		}
	}
	out := listen(g, 2, 4)
	for c := range out {
		near(t, "both", out[c][199], 0.75)
		near(t, "over", out[c][200], 0)
	}
	if ended != 2 {
		t.Errorf("%d have ended, want 2", ended)
	}
}

// A loop takes a quantum more than its delay, as in Chromium.
func TestDelayInALoop(t *testing.T) {
	g := New(48000, 1)
	src, _ := g.Constant(1)
	d, _ := g.Delay(1, 256.0/48000)
	back, _ := g.Gain(0.5)
	src.Connect(d, 0, 0)
	d.Connect(back, 0, 0)
	back.Connect(d, 0, 0)
	d.Connect(g.Dest(), 0, 0)
	if err := src.Start(0); err != nil {
		t.Fatal(err)
	}
	out := listen(g, 1, 8)[0]
	for i, want := range map[int]float64{0: 0, 255: 0, 256: 1, 639: 1, 640: 1.5} {
		near(t, "the echo", out[i], want)
	}
}

func TestWorkletGetsAndGives(t *testing.T) {
	g := New(48000, 1)
	src, _ := g.Constant(0.5)
	p := g.Param(2, -10, 10)
	n, k := g.Worklet(1, 1, nil, []*Param{p})
	src.Connect(n, 0, 0)
	n.Connect(g.Dest(), 0, 0)
	_ = src.Start(0)
	calls := 0
	k.Run = func(in, out [][][]float32, params [][]float32) (bool, bool) {
		if len(params[0]) != 1 {
			t.Errorf("%d values of a parameter that doesn't change", len(params[0]))
		}
		for i := range out[0][0] {
			out[0][0][i] = in[0][0][i] * params[0][0]
		}
		calls++
		return true, calls < 3 // the third fails
	}
	out := listen(g, 1, 5)[0]
	near(t, "computed", out[130], 1)
	near(t, "failed", out[300], 0)
	if calls != 3 {
		t.Errorf("%d calls, want 3: it isn't asked again", calls)
	}
}

// Nothing a page can say may stop the program or give what isn't a number to
// the speakers for good.
func TestOddNumbers(t *testing.T) {
	odd := []float32{0, -1, 1e30, -1e30, 3.4e38, 1e-40}
	for _, v := range odd {
		g := New(48000, 2)
		src, o := g.Oscillator(440, 0, g.Basic(1))
		o.Frequency.Set(v, false)
		var last *Node = src
		var nodes []*Node
		add := func(n *Node) { nodes = append(nodes, n) }
		n, _ := g.Gain(v)
		add(n)
		n, _ = g.Delay(1, v)
		add(n)
		for kind := range 8 {
			n, _ = g.Biquad(kind, v, v, v, v)
			add(n)
		}
		n, _ = g.IIR([]float64{float64(v)}, []float64{1, float64(v)})
		add(n)
		n, _ = g.Compressor(v, v, v, v, v)
		add(n)
		n, _ = g.Stereo(v)
		add(n)
		p, k := g.Panner()
		k.Ref, k.Far, k.Rolloff = float64(v), float64(v), float64(v)
		k.Moved()
		add(p)
		n, s := g.Shaper()
		s.SetCurve([]float32{v})
		s.SetOver(4)
		add(n)
		for _, n := range nodes {
			last.Connect(n, 0, 0)
			last = n
		}
		last.Connect(g.Dest(), 0, 0)
		_ = src.Start(0)
		listen(g, 2, 20)

		b, bs := g.BufferSource(v, v)
		bs.Set(b, &Buffer{Rate: 8000, Len: 3, Data: [][]float32{{1, 2, 3}}})
		bs.SetLoop(true, float64(v), float64(v)+1e-9)
		b.Connect(g.Dest(), 0, 0)
		_ = bs.StartAt(b, 0, math.Abs(float64(v)), 0, false)
		listen(g, 2, 20)
	}
}

func TestResampleKeepsTheLength(t *testing.T) {
	in := make([]float32, 4410)
	for i := range in {
		in[i] = float32(math.Sin(float64(i) * 0.05))
	}
	if n := len(Resample(in, 44100, 48000)); n != 4800 {
		t.Errorf("%d samples, want 4800", n)
	}
	if out := Resample(in, 48000, 48000); len(out) != len(in) || out[100] != in[100] {
		t.Error("the same rate changes the sound")
	}
}
