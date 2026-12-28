package content

import (
	"math"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
	"weak"

	"github.com/darianmavgo/gomium/web/trace"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// What the WebAudio panel is told of the page's contexts and nodes, as by blink's
// inspector_web_audio_agent.cc.

// graphTold is what a context has for that.
type graphTold struct {
	id, listener string
	state        atomic.Value // a string
	gone         *atomic.Bool

	// How the callbacks of the device would go (AudioCallbackMetricReporter), with mu.
	frames         int
	began          time.Time
	busy           time.Duration
	capacity       float64
	mean, variance float64
}

func (c *audioContext) known() {
	t := &c.told
	t.id, t.listener, t.gone = NewID(), NewID(), new(atomic.Bool)
	t.state.Store("suspended")
	t.mean = 0.01
	audio := c.p.trace.Audio()
	if audio == nil {
		return
	}
	w := weak.Make(c)
	audio.Add(func() trace.AudioContext {
		if c := w.Value(); c != nil {
			return c
		}
		return nil
	})
	id, gone := t.id, t.gone
	runtime.AddCleanup(c, func(audio *trace.Audio) {
		gone.Store(true)
		audio.Tell(nil, id, "contextWillBeDestroyed", map[string]any{"contextId": id})
	}, audio)
}

func (c *audioContext) AudioID() string { return c.told.id }

func (c *audioContext) AudioPage() any {
	if p := c.p; p.joint != nil && p.joint.page != nil {
		return p.joint.page
	}
	return c.p
}

func (c *audioContext) AudioState() map[string]any {
	kind, size := "offline", -1
	if c.live {
		kind, size = "realtime", soundRate/100
	}
	return map[string]any{"contextId": c.told.id, "contextType": kind, "contextState": c.told.state.Load(), "callbackBufferSize": size,
		"maxOutputChannelCount": c.channels, "sampleRate": c.g.Rate(), "renderQuantumSize": 128}
}

func (c *audioContext) AudioNow() map[string]any {
	if !c.live {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &c.told
	return map[string]any{"currentTime": c.g.Now(), "renderCapacity": t.capacity, "callbackIntervalMean": t.mean, "callbackIntervalVariance": t.variance}
}

// rendered is told of 128 frames, which began then, with mu.
func (c *audioContext) rendered(began time.Time) {
	t := &c.told
	if t.frames == 0 {
		if !t.began.IsZero() {
			took := began.Sub(t.began).Seconds()
			if took > 0 && took < 1 {
				t.capacity = t.busy.Seconds() / took
				const alpha = 0.00995 // of a second, at 100 callbacks in one
				diff := took - t.mean
				t.mean += alpha * diff
				t.variance = (1 - alpha) * (t.variance + diff*alpha*diff)
			}
		}
		t.began, t.busy = began, 0
	}
	t.busy += time.Since(began)
	if t.frames += 128; float64(t.frames) >= c.g.Rate()/100 {
		t.frames = 0
	}
}

func (n *audioNode) ident() string {
	if n.id == "" {
		n.id = NewID()
	}
	return n.id
}

func (q *audioParam) ident() string {
	if q.id == "" {
		q.id = NewID()
	}
	return q.id
}

func (c *audioContext) tell(event string, params map[string]any) {
	if audio := c.p.trace.Audio(); audio.Watched() {
		params["contextId"] = c.told.id
		audio.Tell(c.AudioPage(), c.told.id, event, params)
	}
}

func (c *audioContext) becomes(state string) {
	c.told.state.Store(state)
	if audio := c.p.trace.Audio(); audio.Watched() {
		audio.Tell(c.AudioPage(), c.told.id, "contextChanged", map[string]any{"context": c.AudioState()})
	}
}

// made tells of a new node: [its class, inputs, outputs, channels, mode, how they are
// mixed, and its parameters, each with name and rate]. They are the args from the first.
func (c *audioContext) made(n *audioNode, args []value.Value) {
	audio := c.p.trace.Audio()
	if !audio.Watched() || len(args) < 6 {
		return
	}
	kind, ok := strings.CutSuffix(args[0].Str(), "Node")
	if !ok {
		kind = "Unknown"
	}
	c.p.trace.Audio().Tell(c.AudioPage(), c.told.id, "audioNodeCreated", map[string]any{"node": map[string]any{"nodeId": n.ident(), "contextId": c.told.id, "nodeType": kind,
		"numberOfInputs": args[1].ToNumber(), "numberOfOutputs": args[2].ToNumber(), "channelCount": args[3].ToNumber(),
		"channelCountMode": args[4].Str(), "channelInterpretation": args[5].Str()}})
	ids := c.madeParams(n.ident(), args[6:])
	context, id, gone := c.told.id, n.ident(), c.told.gone
	runtime.AddCleanup(n, func(audio *trace.Audio) {
		if gone.Load() {
			return
		}
		for _, q := range ids {
			audio.Tell(nil, context, "audioParamWillBeDestroyed", map[string]any{"contextId": context, "nodeId": id, "paramId": q})
		}
		audio.Tell(nil, context, "audioNodeWillBeDestroyed", map[string]any{"contextId": context, "nodeId": id})
	}, audio)
}

// madeContext tells of c, its destination and its listener.
func (c *audioContext) madeContext(args []value.Value) {
	audio := c.p.trace.Audio()
	if !audio.Watched() || len(args) < 1 {
		return
	}
	audio.Tell(c.AudioPage(), c.told.id, "contextCreated", map[string]any{"context": c.AudioState()})
	if to, ok := args[0].Obj().Data.(*audioNode); ok {
		c.made(to, args[1:7])
	}
	c.p.trace.Audio().Tell(c.AudioPage(), c.told.id, "audioListenerCreated", map[string]any{"listener": map[string]any{"listenerId": c.told.listener, "contextId": c.told.id}})
	c.madeParams(c.told.listener, args[7:])
}

func (c *audioContext) madeParams(node string, args []value.Value) (ids []string) {
	for ; len(args) >= 3; args = args[3:] {
		q, ok := args[0].Obj().Data.(*audioParam)
		if !ok {
			return ids
		}
		kind := "Unknown"
		if l := strings.FieldsFunc(args[1].Str(), func(r rune) bool { return r == '.' }); len(l) == 2 {
			kind = l[1]
		}
		first, low, high := q.p.Range()
		c.p.trace.Audio().Tell(c.AudioPage(), c.told.id, "audioParamCreated", map[string]any{"param": map[string]any{"paramId": q.ident(), "nodeId": node, "contextId": c.told.id, "paramType": kind,
			"rate": args[2].Str(), "defaultValue": finite(first), "minValue": finite(low), "maxValue": finite(high)}})
		ids = append(ids, q.ident())
	}
	return ids
}

// finite is f as a number that JSON has.
func finite(f float32) float64 {
	return min(max(float64(f), -math.MaxFloat32), math.MaxFloat32)
}
