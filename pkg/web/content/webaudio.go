package content

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
	"github.com/darianmavgo/gomium/web/v8/value"
	"github.com/darianmavgo/puremedia/webaudio"
	"github.com/darianmavgo/puremedia/webm"
)

// Web Audio: webaudio.js is what scripts see, pkg/webaudio renders the sound.
// Scripts change a graph under its context's lock. An OfflineAudioContext
// is rendered by a goroutine of its own.

//go:embed webaudio.js
var webaudioJS string

// audioContext is a context of the page. Scripts hold it, and its nodes and
// parameters, as objects without properties.
type audioContext struct {
	p    *Page
	h    *audioHost
	js   value.Value
	live bool

	mu       sync.Mutex
	g        *webaudio.Graph
	channels int
	playing  map[*webaudio.Node]value.Value // the started sources, to tell them of their end
	stops    map[int]bool                   // where rendering waits
	stopped  bool
	at       int                // frames rendered of out
	out      [][]float32        // what an OfflineAudioContext renders into
	pausing  context.CancelFunc // of an AudioContext that runs
	quiet    atomic.Bool
	told     graphTold

	work          *audioWorklet
	lastProcessor int
}

type audioNode struct {
	c  *audioContext
	n  *webaudio.Node
	id string
}

type audioParam struct {
	c  *audioContext
	p  *webaudio.Param
	id string
}

type audioHost struct{ handler value.Value }

// startAudio adds Web Audio to the page's scripts.
func (p *Page) startAudio(ctx context.Context, sound, page value.Value) error {
	iso := p.Runtime.V8()
	setup, err := iso.EvalInternal(ctx, webaudioJS, "webaudio.js")
	if err != nil {
		return err
	}
	h := &audioHost{}
	host := value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		return p.audioCall(h, args), nil
	})
	h.handler, err = iso.Call(ctx, setup, value.Undefined(), []value.Value{host, sound, page})
	return err
}

// tell calls webaudio.js. It must run on the page's goroutine.
func (h *audioHost) tell(p *Page, what string, args ...value.Value) value.Value {
	v, err := p.Runtime.V8().Call(p.ctxOrBG(), h.handler, value.Undefined(), append([]value.Value{value.FromString(what)}, args...))
	if err != nil {
		p.AddConsole("error", err.Error())
	}
	return v
}

// floatsOf is the samples of a Float32Array, copied.
func floatsOf(v value.Value) []float32 {
	b := bufferBytes(v)
	f := make([]float32, len(b)/4)
	for i := range f {
		f[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return f
}

func doublesOf(v value.Value) []float64 {
	b := bufferBytes(v)
	f := make([]float64, len(b)/8)
	for i := range f {
		f[i] = math.Float64frombits(binary.LittleEndian.Uint64(b[8*i:]))
	}
	return f
}

func bytesOfFloats(f []float32) []byte {
	b := make([]byte, 4*len(f))
	for i, v := range f {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(v))
	}
	return b
}

// audioCall is what webaudio.js calls: [what, object, ...].
func (p *Page) audioCall(h *audioHost, args []value.Value) value.Value {
	none := value.Undefined()
	if len(args) < 2 {
		return none
	}
	iso := p.Runtime.V8()
	wrap := func(v any) value.Value {
		o := value.NewObject(iso.Shapes(), nil)
		o.Data = v
		return value.FromObject(o)
	}
	data := func(i int) any {
		if i < len(args) && args[i].Obj() != nil {
			return args[i].Obj().Data
		}
		return nil
	}
	num := func(i int) float64 {
		if i < len(args) {
			return args[i].ToNumber()
		}
		return 0
	}
	yes := func(i int) bool { return i < len(args) && args[i].Truthy() }
	buffer := func(f []float32) value.Value { return iso.NewArrayBuffer(bytesOfFloats(f)) }
	array := func(v ...value.Value) value.Value { return value.FromArray(value.NewArray(v, iso.ArrayProto())) }
	said := func(err error) value.Value {
		if err != nil {
			return value.FromString(err.Error())
		}
		return none
	}
	what := args[0].Str()
	switch what {
	case "context": // [rate, channels, whether it plays]
		c := &audioContext{p: p, h: h, g: webaudio.New(float32(num(1)), int(num(2))), channels: int(num(2)), live: yes(3), playing: map[*webaudio.Node]value.Value{}, stops: map[int]bool{}}
		c.g.Ended = c.ended
		c.known()
		return wrap(c)
	case "task":
		p.Runtime.Post(func() { h.tell(p, "task") })
		return none
	case "watched":
		return value.FromBool(p.trace.Audio().Watched())
	case "canSink":
		return value.FromBool(p.sitePermissionState(SpeakerSelection, "site_permission.speaker-selection") != "denied")
	case "buffer": // [rate, length, channels...]
		b := &webaudio.Buffer{Rate: float32(num(1)), Len: int(num(2))}
		for _, v := range args[3:] {
			b.Data = append(b.Data, floatsOf(v))
		}
		return wrap(b)
	}
	switch o := data(1).(type) {
	case *audioContext:
		if what == "decode" { // [id, file]
			id, b, rate := num(2), bufferBytes(args[3]), o.g.Rate()
			p.spawn(func(ctx context.Context) {
				sound := p.decodeWhole(ctx, b, rate)
				p.Runtime.Post(func() {
					if sound == nil {
						h.tell(p, "decoded", value.FromNumber(id))
						return
					}
					say := []value.Value{value.FromNumber(id), wrap(sound), value.FromNumber(float64(sound.Rate))}
					for _, c := range sound.Data {
						say = append(say, buffer(c))
					}
					h.tell(p, "decoded", say...)
				})
			})
			return none
		}
		o.mu.Lock()
		defer o.mu.Unlock()
		switch what {
		case "context is":
			o.js = args[2]
		case "destination":
			return wrap(&audioNode{c: o, n: o.g.Dest()})
		case "listener": // [which]
			l, i := o.g.Listen, int(num(2))
			return wrap(&audioParam{c: o, p: [][3]*webaudio.Param{l.Position, l.Forward, l.Up}[i/3][i%3]})
		case "node":
			if n := o.node(args[2].Str(), args[3:]); n != nil {
				return wrap(&audioNode{c: o, n: n})
			}
		case "wave": // [real, imaginary, whether it stays as loud as it is]
			return wrap(o.g.Wave(floatsOf(args[2]), floatsOf(args[3]), yes(4)))
		case "time":
			return value.FromNumber(o.g.Now())
		case "frame":
			return value.FromNumber(float64(o.g.Frame()))
		case "render": // [frames]
			o.at, o.out = 0, make([][]float32, o.channels)
			for i := range o.out {
				o.out[i] = make([]float32, int(num(2)))
			}
			o.stopped = false
			p.spawn(o.render)
		case "go on":
			delete(o.stops, o.g.Frame())
			o.stopped = false
			p.spawn(o.render)
		case "suspend at": // [frame]
			o.stops[int(num(2))] = true
		case "end":
			o.stopped = true
			o.pause()
		case "made": // [the destination, ...]
			o.madeContext(args[2:])
		case "state": // [state]
			o.becomes(args[2].Str())
			if !o.live {
				break
			}
			if args[2].Str() == "running" {
				o.play()
			} else {
				o.pause()
			}
		case "quiet": // [whether nothing is to be heard]
			o.quiet.Store(yes(2))
		case "worklet add": // [number, address]
			o.addWorklet(num(2), args[3].Str())
		case "worklet port": // [port]
			port := args[2]
			s := o.worklet()
			s.w.tell(func(sub *Page) { _, _ = s.call(sub, "port", port) })
		case "latency":
			return value.FromNumber(p.soundDelay.Seconds())
		}
	case *audioParam:
		o.c.mu.Lock()
		defer o.c.mu.Unlock()
		q := o.p
		switch what {
		case "range":
			a, b, c := q.Range()
			return array(value.FromNumber(float64(a)), value.FromNumber(float64(b)), value.FromNumber(float64(c)))
		case "value":
			return value.FromNumber(float64(q.Value()))
		case "set": // [value, whether as an event]
			return said(q.Set(float32(num(2)), yes(3)))
		case "rate": // [whether k-rate]
			q.SetCoarse(yes(2))
		case "setValueAtTime":
			return said(q.SetValueAt(float32(num(2)), num(3)))
		case "linearRampToValueAtTime":
			return said(q.RampTo(webaudio.LinearRamp, float32(num(2)), num(3)))
		case "exponentialRampToValueAtTime":
			return said(q.RampTo(webaudio.ExponentialRamp, float32(num(2)), num(3)))
		case "setTargetAtTime":
			return said(q.SetTargetAt(float32(num(2)), num(3), num(4)))
		case "setValueCurveAtTime":
			return said(q.SetCurveAt(floatsOf(args[2]), num(3), num(4)))
		case "cancelScheduledValues":
			return said(q.Cancel(num(2)))
		case "cancelAndHoldAtTime":
			return said(q.Hold(num(2)))
		}
	case *audioNode:
		c, n := o.c, o.n
		c.mu.Lock()
		defer c.mu.Unlock()
		switch what {
		case "param": // [which]
			return wrap(&audioParam{c: c, p: n.Params()[int(num(2))]})
		case "made": // [see there]
			c.made(o, args[2:])
		case "mix": // [count, mode, whether discrete]
			n.SetMix(int(num(2)), webaudio.CountMode(num(3)), yes(4))
		case "connect": // [node, output, input]
			to := data(2).(*audioNode)
			n.Connect(to.n, int(num(3)), int(num(4)))
			c.tell("nodesConnected", map[string]any{"sourceId": o.ident(), "destinationId": to.ident(), "sourceOutputIndex": int(num(3)), "destinationInputIndex": int(num(4))})
		case "connect param": // [parameter, output]
			to := data(2).(*audioParam)
			n.ConnectParam(to.p, int(num(3)))
			c.tell("nodeParamConnected", map[string]any{"sourceId": o.ident(), "destinationId": to.ident(), "sourceOutputIndex": int(num(3))})
		case "disconnect": // [output, or -1 for all]
			for i := range n.Outputs() {
				if out := int(num(2)); out < 0 || out == i {
					n.DisconnectAll(i)
				}
			}
			c.tell("nodesDisconnected", map[string]any{"sourceId": o.ident(), "destinationId": "", "sourceOutputIndex": max(0, int(num(2))), "destinationInputIndex": 0})
		case "disconnect from": // [node, output, input] -> whether there was a connection
			node, some := data(2).(*audioNode), false
			to := node.n
			for i := range n.Outputs() {
				for j := range to.Inputs() {
					if out, in := int(num(3)), int(num(4)); (out < 0 || out == i) && (in < 0 || in == j) && n.Connected(to, i, j) {
						n.Disconnect(to, i, j)
						some = true
					}
				}
			}
			if some {
				c.tell("nodesDisconnected", map[string]any{"sourceId": o.ident(), "destinationId": node.ident(), "sourceOutputIndex": max(0, int(num(3))), "destinationInputIndex": max(0, int(num(4)))})
			}
			return value.FromBool(some)
		case "disconnect param": // [parameter, output]
			to, some := data(2).(*audioParam), false
			q := to.p
			for i := range n.Outputs() {
				if out := int(num(3)); (out < 0 || out == i) && n.ConnectedParam(q, i) {
					n.DisconnectParam(q, i)
					some = true
				}
			}
			if some {
				c.tell("nodeParamDisconnected", map[string]any{"sourceId": o.ident(), "destinationId": to.ident(), "sourceOutputIndex": max(0, int(num(3)))})
			}
			return value.FromBool(some)
		case "started":
			return value.FromBool(n.Started())
		case "start": // [the node, when]
			if err := n.Start(num(3)); err != nil {
				return said(err)
			}
			c.playing[n] = args[2]
		case "stop":
			return said(n.Stop(num(2)))
		default:
			return c.nodeCall(what, n, args, said, buffer, array, wrap)
		}
	}
	return none
}

// node makes a node. The numbers for it are in the order of webaudio.js.
func (c *audioContext) node(kind string, args []value.Value) (n *webaudio.Node) {
	num := func(i int) float64 { return args[i].ToNumber() }
	f := func(i int) float32 { return float32(num(i)) }
	g := c.g
	switch kind {
	case "constant":
		n, _ = g.Constant(f(0))
	case "oscillator":
		n, _ = g.Oscillator(440, 0, g.Basic(int(num(0))))
	case "buffer source":
		n, _ = g.BufferSource(f(0), f(1))
	case "gain":
		n, _ = g.Gain(f(0))
	case "delay":
		n, _ = g.Delay(num(0), f(1))
	case "biquad":
		n, _ = g.Biquad(int(num(0)), f(1), f(2), f(3), f(4))
	case "iir":
		n, _ = g.IIR(doublesOf(args[0]), doublesOf(args[1]))
	case "shaper":
		n, _ = g.Shaper()
	case "stereo":
		n, _ = g.Stereo(f(0))
	case "merger":
		n = g.Merger(int(num(0)))
	case "splitter":
		n = g.Splitter(int(num(0)))
	case "convolver":
		n, _ = g.Convolver()
	case "compressor":
		n, _ = g.Compressor(f(0), f(1), f(2), f(3), f(4))
	case "analyser":
		n, _ = g.Analyser(2048, -100, -30, 0.8)
	case "panner":
		n, _ = g.Panner()
	case "feed":
		n, _ = g.Feed(int(num(0)))
	case "tap":
		n, _ = g.Tap(int(num(0)))
	case "worklet": // [inputs, outputs, channels of each or null, the parameters' first, lowest and highest values]
		var channels []int
		if args[2].Obj() != nil {
			for _, v := range doublesOf(args[2]) {
				channels = append(channels, int(v))
			}
		}
		var params []*webaudio.Param
		for v := doublesOf(args[3]); len(v) >= 3; v = v[3:] {
			params = append(params, g.Param(float32(v[0]), float32(v[1]), float32(v[2])))
		}
		n, _ = g.Worklet(int(num(0)), int(num(1)), channels, params)
	case "script":
		n, _ = g.Script(int(num(0)), int(num(1)), int(num(2)))
	}
	return n
}

// nodeCall is audioCall for what only one kind of node has.
func (c *audioContext) nodeCall(what string, n *webaudio.Node, args []value.Value, said func(error) value.Value, buffer func([]float32) value.Value, array func(...value.Value) value.Value, wrap func(any) value.Value) value.Value {
	none := value.Undefined()
	num := func(i int) float64 { return args[i].ToNumber() }
	data := func(i int) any {
		if args[i].Obj() == nil {
			return nil
		}
		return args[i].Obj().Data
	}
	switch k := n.Kernel().(type) {
	case *webaudio.BufferSource:
		switch what {
		case "source buffer":
			b, _ := data(2).(*webaudio.Buffer)
			k.Set(n, b)
		case "loop": // [whether, from, to]
			k.SetLoop(args[2].Truthy(), num(3), num(4))
		case "start buffer": // [the node, when, offset, duration or -1, whether any was given]
			if err := k.StartAt(n, num(3), num(4), max(num(5), 0), num(5) >= 0); err != nil {
				return said(err)
			}
			c.playing[n] = args[2]
		}
	case *webaudio.Oscillator:
		switch what {
		case "oscillator type":
			k.Wave = c.g.Basic(int(num(2)))
		case "oscillator wave":
			k.Wave = data(2).(*webaudio.Wave)
		}
	case *webaudio.Biquad:
		switch what {
		case "biquad type":
			k.SetKind(int(num(2)))
		case "response":
			f := floatsOf(args[2])
			m, p := make([]float32, len(f)), make([]float32, len(f))
			k.Response(f, m, p)
			return array(buffer(m), buffer(p))
		}
	case *webaudio.IIR:
		switch what {
		case "stable":
			return value.FromBool(k.Stable())
		case "response":
			f := floatsOf(args[2])
			m, p := make([]float32, len(f)), make([]float32, len(f))
			k.Response(f, m, p)
			return array(buffer(m), buffer(p))
		}
	case *webaudio.Shaper:
		switch what {
		case "curve":
			k.SetCurve(floatsOf(args[2]))
		case "oversample":
			k.SetOver(int(num(2)))
		}
	case *webaudio.Convolver: // [buffer, whether to make its loudness even]
		b, _ := data(2).(*webaudio.Buffer)
		k.Set(n, b, args[3].Truthy())
	case *webaudio.Compressor:
		return value.FromNumber(float64(k.Reduction))
	case *webaudio.Analyser:
		switch what {
		case "analyser": // [size, low, high, smoothing]
			k.SetSize(int(num(2)))
			k.Low, k.High, k.Smooth = num(3), num(4), num(5)
			return none
		}
		size := int(num(2))
		f, b := make([]float32, size), make([]byte, size)
		switch what {
		case "getFloatFrequencyData":
			k.Spectrum(c.g.Now(), f)
		case "getByteFrequencyData":
			k.SpectrumBytes(c.g.Now(), b)
		case "getFloatTimeDomainData":
			k.Wave(f)
		case "getByteTimeDomainData":
			k.WaveBytes(b)
		}
		if strings.HasPrefix(what, "getByte") {
			return c.p.Runtime.V8().NewArrayBuffer(b)
		}
		return buffer(f)
	case *webaudio.Panner: // [head, model, reference, farthest, rolloff, inner, outer, outer gain]
		k.SetHead(n, args[2].Truthy())
		k.Model, k.Ref, k.Far, k.Rolloff = int(num(3)), num(4), num(5), num(6)
		k.Inner, k.Outer, k.OuterGain = num(7), num(8), num(9)
		k.Moved()
	case *webaudio.Tap:
		id, to, ctx := c.p.addCapture()
		rate := int(c.g.Rate())
		k.Out = func(ch [][]float32) {
			if ctx.Err() != nil || !to.tapped() {
				return
			}
			samples := make([]float32, 0, len(ch)*len(ch[0]))
			for i := range ch[0] {
				for _, b := range ch {
					samples = append(samples, b[i])
				}
			}
			to.giveSound(samples, len(ch), rate)
		}
		return value.FromString(id)
	case *webaudio.Feed:
		c.feed(k, what, args)
	case *webaudio.Worklet: // [the node, name, port, options]
		c.processor(k, args[2], args[3].Str(), num(4), args[5].Str())
	case *webaudio.Script:
		js := args[2]
		k.Fire = func(which int, in [][]float32) { c.fire(k, js, which, in) }
	}
	return none
}

// fire has a ScriptProcessorNode's listener compute a block. It is called
// while the graph is rendered. Only offline rendering waits for it.
func (c *audioContext) fire(k *webaudio.Script, js value.Value, which int, in [][]float32) {
	p := c.p
	var size int
	if in != nil && len(in) > 0 {
		size = len(in[0])
	}
	heard := make([][]byte, len(in))
	for i, b := range in {
		heard[i] = bytesOfFloats(b)
	}
	if size == 0 {
		size = k.Size()
	}
	time := value.FromNumber(float64(c.g.Frame()+size) / c.g.Rate())
	done := make(chan struct{})
	p.Runtime.Post(func() {
		defer close(done)
		args := []value.Value{js, time}
		for _, b := range heard {
			args = append(args, p.Runtime.V8().NewArrayBuffer(b))
		}
		got := c.h.tell(p, "process", args...)
		var out [][]float32
		if a := got.Arr(); a != nil {
			for i := range a.Len() {
				out = append(out, floatsOf(a.GetIndex(i)))
			}
		}
		if c.live {
			c.mu.Lock()
			defer c.mu.Unlock()
		}
		k.Play(which, out)
	})
	if c.live {
		return
	}
	c.mu.Unlock() // the listener changes the graph
	select {
	case <-done:
	case <-p.ctxOrBG().Done():
	}
	c.mu.Lock()
}

// ended tells a source of its end. The graph calls it while it is rendered.
func (c *audioContext) ended(n *webaudio.Node) {
	js, ok := c.playing[n]
	if !ok {
		return
	}
	delete(c.playing, n)
	c.p.Runtime.Post(func() { c.h.tell(c.p, "ended", js) })
}

// render renders c.out from c.at on, until it is full or has to wait.
func (c *audioContext) render(ctx context.Context) {
	p := c.p
	quantum := make([][]float32, c.channels)
	for i := range quantum {
		quantum[i] = make([]float32, 128)
	}
	size := len(c.out[0])
	for c.at < size {
		if ctx.Err() != nil || p.ctxOrBG().Err() != nil {
			return
		}
		if stop := c.renderSome(quantum, size); stop >= 0 {
			p.Runtime.Post(func() { c.h.tell(p, "suspended", c.js, value.FromNumber(float64(stop))) })
			return
		} else if c.stopped {
			return
		}
	}
	b := &webaudio.Buffer{Rate: float32(c.g.Rate()), Len: size, Data: c.out}
	p.Runtime.Post(func() {
		iso := p.Runtime.V8()
		h := value.NewObject(iso.Shapes(), nil)
		h.Data = b
		args := []value.Value{c.js, value.FromObject(h)}
		for _, o := range b.Data {
			args = append(args, iso.NewArrayBuffer(bytesOfFloats(o)))
		}
		c.h.tell(p, "rendered", args...)
	})
}

// renderSome renders a few quanta. It returns the frame to wait at, or -1.
func (c *audioContext) renderSome(quantum [][]float32, size int) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	for range 16 {
		if c.at >= size || c.stopped {
			break
		}
		if f := c.g.Frame(); c.stops[f] {
			return f
		}
		c.render1(quantum)
		for i, b := range quantum {
			copy(c.out[i][c.at:], b)
		}
		c.at += 128
	}
	return -1
}

func (c *audioContext) render1(to [][]float32) {
	c.g.Render(to)
	if c.work != nil {
		c.work.frame.Store(int64(c.g.Frame()))
	}
}

// decodeWhole decodes all of a sound file for decodeAudioData, at the rate
// of the context. It returns nil if it can't.
func (p *Page) decodeWhole(ctx context.Context, b []byte, rate float64) (out *webaudio.Buffer) {
	defer func() {
		if recover() != nil {
			out = nil
		}
	}()
	data, from, err := p.wholeSound(ctx, b)
	if err != nil || len(data) == 0 || len(data[0]) == 0 {
		return nil
	}
	out = &webaudio.Buffer{Rate: float32(rate)}
	for _, c := range data {
		out.Data = append(out.Data, webaudio.Resample(c, from, rate))
	}
	out.Len = len(out.Data[0])
	return out
}

// wholeSound decodes the first sound of a file, its channels in the order of
// a WAV file.
func (p *Page) wholeSound(ctx context.Context, b []byte) (out [][]float32, rate float64, err error) {
	t, samples, skip, pad, err := soundOf(b)
	if err != nil {
		return nil, 0, err
	}
	ogg := bytes.HasPrefix(b, []byte("OggS"))
	if p.barred(t.Codec) || t.Codec == "fLaC" && ogg { // Chromium doesn't open the latter here
		return nil, 0, fmt.Errorf("%s isn't supported", t.Codec)
	}
	d, rate, _, err := openSound(t)
	if err != nil {
		return nil, 0, err
	}
	channels, mono := 0, false
	if h := t.Config; t.Codec == "Opus" && len(h) >= 19 {
		skip, mono = int(binary.LittleEndian.Uint16(h[10:])), h[9] == 1
		if t.Delay > 0 { // Chromium has it in milliseconds there
			skip = (skip + 47) / 48 * 48
		}
	}
	wide := t.Codec == "pcm" && len(t.Config) >= 16 && t.Config[14] == 16
	for i, s := range samples {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		if t.Codec == "mp3" {
			if h, ok := readMP3Header(s.data); ok && i == 0 {
				mono = h.mono
			} else if ok && h.mono != mono {
				return nil, 0, errors.New("the number of channels changes")
			}
		}
		got, err := d.Decode(s.data)
		if err != nil || len(got) == 0 || len(got[0]) == 0 {
			continue
		}
		if mono {
			got = got[:1]
		}
		if out == nil {
			rate, channels = decodedRate(d, rate), len(got)
			out = make([][]float32, channels)
		}
		if len(got) != channels {
			return nil, 0, errors.New("the number of channels changes")
		}
		to := len(got[0])
		if s.discard > 0 {
			to -= int(math.Round(s.discard.Seconds() * float64(t.Rate)))
		} else if ogg && i == len(samples)-1 {
			to = min(to, int(math.Round((s.end-s.decode).Seconds()*rate)))
			if t.Codec == "vorb" && bytes.Count(b, []byte("OggS")) == 3 {
				// With all sound on one page Chromium counts the first packet,
				// which gives none, too.
				if h, err := vorbisHeaders(t.Config); err == nil && len(h[0]) > 28 {
					to -= 1 << (h[0][28] & 15) / 2
				}
			}
		}
		from := min(skip, len(got[0]))
		skip -= from
		for j := range out {
			c := got[j][from:max(from, to)]
			if wide { // Chromium has 32767 as 1, and -32768 as -1
				c = slices.Clone(c)
				for k, v := range c {
					if v > 0 {
						c[k] = v * 32768 / 32767
					}
				}
			}
			out[j] = append(out[j], c...)
		}
	}
	if len(out) == 0 {
		return nil, 0, errors.New("this file has no sound")
	}
	if n := len(out[0]); pad > 0 {
		for j := range out {
			out[j] = out[j][:max(0, n-pad)]
		}
	}
	return waveOrdered(out), rate, nil
}

// waveOrdered puts the channels that the decoders give for the speakers
// (waveOrder) in the order of a WAV file again.
func waveOrdered(c [][]float32) [][]float32 {
	n := len(c)
	if n == 5 { // four have a silent one in the centre
		silent := true
		for _, v := range c[0] {
			silent = silent && v == 0
		}
		if silent {
			n = 4
		}
	}
	order := waveOrder(n)
	if order == nil {
		return c
	}
	out := make([][]float32, n)
	for i, to := range order {
		if to >= 0 {
			out[to] = c[i]
		}
	}
	return out
}

// soundOf lists the pieces of the first sound of a file, and how many samples
// at its beginning and its end aren't to be heard.
func soundOf(b []byte) (t *mp4.Track, samples []mediaSample, skip, pad int, err error) {
	r := bytes.NewReader(b)
	index := mp4.Open
	switch {
	case bytes.HasPrefix(b, []byte("OggS")):
		t, samples, err = openOgg(b)
		return t, samples, 0, 0, err
	case isFLAC(b):
		t, samples, err = openFLAC(b)
		return t, samples, 0, 0, err
	case webm.IsEBML(b):
		index = webm.Open
	case isWAV(b):
		index = openWAV
	case len(b) >= 8 && string(b[4:8]) == "ftyp":
	default: // anything else can have frames of MP3 somewhere
		m, err := newFrames(r, int64(len(b)))
		if err != nil {
			return nil, nil, 0, 0, err
		}
		if m.info0 > 0 { // Chromium doesn't look for the encoder's notes there
			m.at, m.begin, m.skip, m.pad = m.info0, m.info0, 0, 0
		}
		samples, err = readAll(m)
		return m.track, samples, m.skip, m.pad, err
	}
	f, err := index(r, int64(len(b)))
	if err != nil {
		return nil, nil, 0, 0, err
	}
	for _, t := range filled(f.Tracks) {
		if t.Kind == "soun" {
			return t, samplesOf(t, b, f.Duration, 0), 0, 0, nil
		}
	}
	return nil, nil, 0, 0, errors.New("this file has no sound")
}

// ---- AudioContext ------------------------------------------------------------

// play has the graph run in real time, and be heard. The speakers ask for the
// samples; without them a clock does.
func (c *audioContext) play() {
	if c.pausing != nil {
		return
	}
	ctx, cancel := context.WithCancel(c.p.ctxOrBG())
	c.pausing = cancel
	p := c.p
	p.spawn(func(context.Context) {
		if s := p.sound; s != nil {
			_ = s(ctx, c.samples(ctx)) // there may be no device
		}
		quantum := make([][]float32, c.channels)
		for i := range quantum {
			quantum[i] = make([]float32, 128)
		}
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		begin, done := time.Now(), 0.0
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			now := time.Since(begin).Seconds()
			if now-done > 1 { // the computer slept
				begin, done, now = time.Now(), 0, 0
			}
			for ; done < now; done += 128 / c.g.Rate() {
				c.quantum(ctx, quantum)
			}
		}
	})
}

func (c *audioContext) pause() {
	if c.pausing != nil {
		c.pausing()
		c.pausing = nil
	}
}

func (c *audioContext) quantum(ctx context.Context, to [][]float32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() == nil {
		began := time.Now()
		c.render1(to)
		c.rendered(began)
	}
}

// samples returns what gives the speakers one sample after the other.
func (c *audioContext) samples(ctx context.Context) func() (l, r float64, ok bool) {
	b := [][]float32{make([]float32, 128), make([]float32, 128)}
	step := c.g.Rate() / soundRate
	at, place := 128, 0.0 // the next sample, and how far the wanted one is from it
	var was, now [2]float64
	next := func() {
		if at == 128 {
			c.quantum(ctx, b)
			at = 0
		}
		was, now = now, [2]float64{float64(b[0][at]), float64(b[1][at])}
		at++
	}
	return func() (float64, float64, bool) {
		if ctx.Err() != nil {
			return 0, 0, false
		}
		for place += step; place >= 1; place-- {
			next()
		}
		if c.quiet.Load() {
			return 0, 0, true
		}
		if step == 1 {
			return now[0], now[1], true
		}
		return was[0] + (now[0]-was[0])*place, was[1] + (now[1]-was[1])*place, true
	}
}

// feed joins a node to a track, or to a media element.
func (c *audioContext) feed(k *webaudio.Feed, what string, args []value.Value) {
	var id string
	switch what {
	case "feed track":
		id = args[2].Str()
	case "feed element":
		k.In = c.feedElement(args)
		return
	}
	src := c.p.captures.get(id)
	if src == nil {
		return
	}
	k.In = c.listen(src)
}

// listen returns what gives a node the sound of a capture. Up to a fifth of a
// second waits for the node.
func (c *audioContext) listen(src *capture) func([][]float32) bool {
	var mu sync.Mutex
	var wait [2][]float32
	place, started := 0.0, false
	leave := src.tap(func(pc piece) {
		if len(pc.samples) == 0 {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		// At the context's rate.
		step := float64(pc.rate) / c.g.Rate()
		n := len(pc.samples) / pc.channels
		for ; int(place) < n; place += step {
			i := int(place)
			j := min(i+1, n-1)
			f := float32(place - float64(i))
			for ch := range wait {
				a := pc.samples[i*pc.channels+min(ch, pc.channels-1)]
				b := pc.samples[j*pc.channels+min(ch, pc.channels-1)]
				wait[ch] = append(wait[ch], a+(b-a)*f)
			}
		}
		place -= float64(n)
		if over := len(wait[0]) - int(c.g.Rate()/5); over > 0 {
			for ch := range wait {
				wait[ch] = append(wait[ch][:0], wait[ch][over:]...)
			}
		}
	})
	context.AfterFunc(c.p.ctxOrBG(), leave)
	return func(out [][]float32) bool {
		mu.Lock()
		defer mu.Unlock()
		if !started && len(wait[0]) < int(c.g.Rate()/50) { // begin with 20 ms, they come unevenly
			return false
		}
		n := len(out[0])
		if started = len(wait[0]) >= n; !started {
			return false
		}
		for ch, o := range out {
			w := &wait[min(ch, 1)]
			copy(o, *w)
		}
		for ch := range wait {
			wait[ch] = append(wait[ch][:0], wait[ch][n:]...)
		}
		return true
	}
}
