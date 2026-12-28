package content

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"runtime"
	"strings"
	"sync/atomic"
	"weak"

	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/v8/value"
	"github.com/darianmavgo/puremedia/webaudio"
)

//go:embed audioworklet.js
var audioworkletJS string

// audioWorklet is the AudioWorklet of a context: a runtime of its own, like
// that of a worker, in which the page's processors compute sound. Rendering
// waits for them.
type audioWorklet struct {
	w     *worker
	of    weak.Pointer[audioContext] // it ends when nothing has the context any more
	rate  float64
	frame atomic.Int64 // that rendering has come to
	js    value.Value  // audioworklet.js; of the worklet's goroutine
	page  *Page
}

// worklet returns the worklet of c, which begins with the first script for it.
func (c *audioContext) worklet() *audioWorklet {
	if c.work != nil {
		return c.work
	}
	p := c.p
	s := &audioWorklet{of: weak.Make(c), rate: c.g.Rate(), page: p}
	p.lastWorker++
	id := p.lastWorker
	s.w = &worker{module: true, url: p.URL, hub: p.hub(), users: map[*Page]int{p: id}, audio: s, isolation: p.isolation}
	s.w.ctx, s.w.cancel = context.WithCancel(fetch.WithWorker(p.ctxOrBG()))
	if p.workers == nil {
		p.workers = map[int]*worker{}
	}
	p.workers[id] = s.w
	sub := p.workerPage(s.w)
	sub.csp = p.csp
	if p.Base != nil {
		s.w.url = p.Base.String()
	}
	p.spawn(func(context.Context) {
		if err := s.w.run(sub, "", func() {}); err != nil && s.w.ctx.Err() == nil {
			p.AddConsole("error", "worklet: "+err.Error())
		}
	})
	runtime.AddCleanup(c, func(w *worker) { w.end() }, s.w)
	c.work = s
	return s
}

// begin makes the global object that of a worklet.
func (s *audioWorklet) begin(sub *Page, tools value.Value) error {
	iso, ctx := sub.Runtime.V8(), sub.ctxOrBG()
	setup, err := iso.EvalInternal(ctx, audioworkletJS, "audioworklet.js")
	if err != nil {
		return err
	}
	host := value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		return s.host(args), nil
	})
	s.js, err = iso.Call(ctx, setup, value.Undefined(), []value.Value{host, tools})
	return err
}

// host is what audioworklet.js calls: [what, ...].
func (s *audioWorklet) host(args []value.Value) value.Value {
	if len(args) == 0 {
		return value.Undefined()
	}
	str := func(i int) string {
		if i < len(args) {
			return args[i].ToString()
		}
		return ""
	}
	switch args[0].ToString() {
	case "rate":
		return value.FromNumber(s.rate)
	case "frame":
		return value.FromNumber(float64(s.frame.Load()))
	case "registered": // [name, its parameters]
		s.say("registered", value.FromString(str(1)), value.FromString(str(2)))
	case "added": // [number, the error]
		s.said(args[1].ToNumber(), "SyntaxError", str(2))
	}
	return value.Undefined()
}

// say tells webaudio.js of something that has to do with the context.
func (s *audioWorklet) say(what string, args ...value.Value) {
	s.page.post(func() {
		if c := s.of.Value(); c != nil {
			c.h.tell(c.p, what, append([]value.Value{c.js}, args...)...)
		}
	})
}

// said ends an addModule.
func (s *audioWorklet) said(id float64, kind, why string) {
	s.say("added", value.FromNumber(id), value.FromString(kind), value.FromString(why))
}

// add loads the module at address.
func (s *audioWorklet) add(id float64, address string) {
	s.w.tell(func(sub *Page) {
		walk := sub.walkModules("", nil)
		walk.want(address, "", sub.URL, walk.from.policy, walk.from.by)
		walk.finished(nil)
		sub.spawn(func(ctx context.Context) {
			select {
			case <-walk.done:
			case <-s.w.ctx.Done():
				return
			}
			if walk.failure() == nil {
				sub.post(func() { _, _ = s.call(sub, "add", value.FromNumber(id), value.FromString(address)) })
				return
			}
			sub.modules.mu.Lock()
			f := sub.modules.m[moduleKey(address, "")]
			sub.modules.mu.Unlock()
			why := ""
			select {
			case <-f.done:
				why = notLoaded(f.err)
			default: // something it needs failed first
			}
			s.said(id, "AbortError", "Failed to load worklet module script: "+address+why)
		})
	})
}

// notLoaded is what Chromium says of why a worklet's script didn't load.
func notLoaded(err error) string {
	var status *fetch.StatusError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &status):
		return fmt.Sprintf(" (HTTP status: %d)", status.Status)
	case strings.Contains(err.Error(), "refused, its type is"):
		return " (MIME type mismatch)"
	}
	return " (a dependency or cross-origin script failed to load)"
}

// call calls audioworklet.js on the worklet's goroutine.
func (s *audioWorklet) call(sub *Page, what string, args ...value.Value) (value.Value, error) {
	return sub.Runtime.V8().Call(sub.ctxOrBG(), s.js, value.Undefined(), append([]value.Value{value.FromString(what)}, args...))
}

// audioFault is why a processor doesn't go on.
type audioFault struct {
	text, file string
	line, col  int
}

// fault is that of a call: what it threw, or the text it returned.
func (s *audioWorklet) fault(sub *Page, v value.Value, err error) *audioFault {
	if err != nil {
		f := &audioFault{}
		f.text, f.file, f.line, f.col = sub.Runtime.Uncaught(err)
		s.page.AddConsole("error", fmt.Sprintf("%s (%s:%d)", f.text, f.file, f.line))
		return f
	}
	if v.Kind() == value.KindString {
		return &audioFault{text: v.Str()}
	}
	return nil
}

// failed has the AudioWorkletNode js tell the page's script.
func (s *audioWorklet) failed(js value.Value, f *audioFault) {
	s.say("processor failed", js, value.FromString(f.text), value.FromString(f.file), value.FromNumber(float64(f.line)), value.FromNumber(float64(f.col)))
}

// processor makes the processor of the AudioWorkletNode js, whose sound k is.
func (c *audioContext) processor(k *webaudio.Worklet, js value.Value, name string, port float64, options string) {
	s := c.worklet()
	c.lastProcessor++
	id := value.FromNumber(float64(c.lastProcessor))
	s.w.tell(func(sub *Page) {
		v, err := s.call(sub, "create", id, value.FromString(name), value.FromNumber(port), value.FromString(options))
		if f := s.fault(sub, v, err); f != nil {
			s.failed(js, f)
		}
	})
	type result struct {
		out   [][]float32
		more  bool
		fault *audioFault
	}
	k.Run = func(in, out [][][]float32, params [][]float32) (more, ok bool) {
		var data []float32
		var counts [3][]value.Value
		for _, bus := range in {
			counts[0] = append(counts[0], value.FromNumber(float64(len(bus))))
			for _, ch := range bus {
				data = append(data, ch...)
			}
		}
		for _, bus := range out {
			counts[1] = append(counts[1], value.FromNumber(float64(len(bus))))
		}
		for _, v := range params {
			counts[2] = append(counts[2], value.FromNumber(float64(len(v))))
			data = append(data, v...)
		}
		at := c.g.Frame()
		s.frame.Store(int64(at))
		done := make(chan *result, 1)
		s.w.tell(func(sub *Page) {
			var r *result
			defer func() { done <- r }()
			iso := sub.Runtime.V8()
			args := []value.Value{id, value.FromNumber(float64(at))}
			for _, n := range counts {
				args = append(args, value.FromArray(value.NewArray(n, iso.ArrayProto())))
			}
			v, err := s.call(sub, "process", append(args, iso.NewArrayBuffer(bytesOfFloats(data)))...)
			if f := s.fault(sub, v, err); f != nil {
				r = &result{fault: f}
				return
			}
			a := v.Arr()
			if a == nil || a.Len() == 0 {
				return // there is no processor
			}
			r = &result{more: a.GetIndex(0).Truthy()}
			for i := 1; i < a.Len(); i++ {
				r.out = append(r.out, floatsOf(a.GetIndex(i)))
			}
		})
		c.mu.Unlock() // the page's script goes on meanwhile
		var r *result
		select {
		case r = <-done:
		case <-s.w.ctx.Done():
		case <-c.p.ctxOrBG().Done():
		}
		c.mu.Lock()
		if r == nil {
			return false, false
		}
		if r.fault != nil {
			s.failed(js, r.fault)
			return false, false
		}
		for _, bus := range out {
			for _, ch := range bus {
				if len(r.out) > 0 {
					if len(r.out[0]) == len(ch) { // else the script has given it away
						copy(ch, r.out[0])
					}
					r.out = r.out[1:]
				}
			}
		}
		return r.more, true
	}
}

// addWorklet is the "worklet add" of webaudio.js.
func (c *audioContext) addWorklet(id float64, address string) {
	s := c.worklet()
	if u, err := url.Parse(address); err == nil {
		if err := c.p.allowed(c.p.csp, fetch.CSPUse{Directive: "script-src-elem", URL: u, Dynamic: true}, c.p.askedAt(nil)); err != nil {
			s.said(id, "AbortError", "Failed to load worklet module script: "+address+notLoaded(err))
			return
		}
	}
	s.add(id, address)
}
