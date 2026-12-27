package js

import (
	"context"
	"time"

	"godeep/pkg/web/trace"
	"godeep/pkg/web/v8/value"
)

// What a recording of the Performance panel has of scripts: the timers, the frames, the
// events, the functions that the browser calls, and performance.mark. The prelude tells of
// some of it by __trace, once __record has said that there is a recording.

// mark is the begin of something that is going on.
type mark struct {
	name  string
	start time.Time
	data  trace.Args
}

func (r *Runtime) initTrace() {
	if r.Trace == nil {
		return
	}
	r.v8iso.Busy = func() func() {
		if !r.Trace.Measured() {
			return func() {}
		}
		end := r.Trace.Work(trace.Script)
		return func() { end(false) }
	}
	r.v8iso.RegisterHostFunc("__trace", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if !r.closed && len(a) > 0 {
			r.traced(a[0].ToString(), a[1:])
		}
		return value.Undefined(), nil
	})
}

// Record tells the prelude whether there is a recording.
func (r *Runtime) Record(on bool) {
	if r.Trace != nil && r.hasInternal && r.recorded != on {
		r.recorded, r.marks = on, nil
		r.callInternal("__record", value.FromBool(on))
	}
}

func (r *Runtime) traced(what string, a []value.Value) {
	rec := r.Trace.On()
	arg := func(i int) value.Value {
		if i < len(a) {
			return a[i]
		}
		return value.Undefined()
	}
	if what == "end" {
		if n := len(r.marks); n > 0 {
			m := r.marks[n-1]
			r.marks = r.marks[:n-1]
			if rec != nil && m.name != "" {
				args := trace.Args{"data": m.data}
				if m.name == "FunctionCall" {
					args = r.Trace.Data(rec, m.data)
				}
				r.Trace.Since(rec, m.name, trace.Timeline, m.start, args)
			}
		}
		return
	}
	if rec == nil {
		return
	}
	switch what {
	case "call":
		m := mark{start: time.Now()}
		if arg(0).Kind() == value.KindFunction {
			if p, ok := r.v8iso.PlaceOf(arg(0).Fn()); ok {
				m.name = "FunctionCall"
				m.data = trace.Args{"functionName": p.Function, "url": r.scriptAddress(p.Script), "lineNumber": p.Line, "columnNumber": p.Col, "scriptId": "0"}
			}
		}
		r.marks = append(r.marks, m)
	case "event":
		r.marks = append(r.marks, mark{"EventDispatch", time.Now(), trace.Args{"type": arg(0).ToString()}})
	case "mark", "measure":
		r.userTiming(rec, what, arg(0).ToString(), arg(1).ToNumber(), arg(2).ToNumber(), arg(3))
	case "timing": // an event, once its result is shown
		id, n := arg(6).ToNumber(), 0
		if id > 0 {
			if r.interaction == 0 {
				r.interaction = id
			}
			n = 1 + int(id-r.interaction)/7 // they are 7 apart
		}
		r.measures++
		e := trace.Event{Name: "EventTiming", Cat: trace.Timeline, Ph: "b", ID: "0x" + hex(r.measures), At: r.wall(arg(1).ToNumber()), Process: r.Trace.Process, Thread: trace.Main,
			Args: r.Trace.Data(rec, trace.Args{"type": arg(0).ToString(), "timeStamp": arg(1).ToNumber(), "enqueuedToMainThreadTime": arg(1).ToNumber(), "duration": arg(2).ToNumber() - arg(1).ToNumber(),
				"processingStart": arg(3).ToNumber(), "processingEnd": arg(4).ToNumber(), "cancelable": arg(5).ToString() == "true", "interactionId": id, "interactionOffset": n, "nodeId": arg(7).ToNumber()})}
		rec.Add(e)
		e.Ph, e.At, e.Args = "e", r.wall(arg(2).ToNumber()), trace.Args{}
		rec.Add(e)
	case "stamp":
		data := trace.Args{"name": arg(0).ToString(), "message": arg(0).ToString()}
		for i, k := range []string{"start", "end", "track", "trackGroup", "color"} {
			if v := arg(i + 1); v.Kind() == value.KindNumber || v.Kind() == value.KindSmi {
				data[k] = v.ToNumber()
			} else if v.Kind() == value.KindString {
				data[k] = v.Str()
			}
		}
		r.Trace.Now(rec, "TimeStamp", trace.Timeline, r.Trace.Data(rec, data))
	}
}

// userTiming is performance.mark and measure; times are the page's.
func (r *Runtime) userTiming(rec *trace.Recorder, what, name string, start, took float64, detail value.Value) {
	at := r.wall(start)
	data := trace.Args{"startTime": start, "callTime": trace.Micros(time.Now())}
	args := trace.Args{"data": data}
	if detail.Kind() == value.KindString {
		if data["detail"] = detail.Str(); what == "measure" {
			args = trace.Args{"detail": detail.Str(), "callTime": data["callTime"]}
		}
	} else if what == "measure" {
		args = trace.Args{"callTime": data["callTime"]}
	}
	e := trace.Event{Name: name, Cat: trace.UserTiming, Ph: "I", At: at, Args: args, Process: r.Trace.Process, Thread: trace.Main}
	if what == "mark" {
		rec.Add(e)
		return
	}
	r.measures++
	e.ID, e.Ph = "0x"+hex(r.measures), "b"
	rec.Add(e)
	e.Ph, e.At, e.Args = "e", r.wall(start+took), trace.Args{}
	rec.Add(e)
}

func hex(n int) string {
	const digits = "0123456789abcdef"
	s := ""
	for ; n > 0; n >>= 4 {
		s = digits[n&15:n&15+1] + s
	}
	return s
}

// wall is the time of the page's ms.
func (r *Runtime) wall(ms float64) time.Time {
	return time.Now().Add(time.Duration((ms - r.NowMS()) * float64(time.Millisecond)))
}

func (r *Runtime) scriptAddress(name string) string {
	if name == "" {
		return r.DocumentURL
	}
	return name
}

// Stack is what the page's scripts are at, as events have it; nil if none runs.
func (r *Runtime) Stack() []trace.Args {
	var l []trace.Args
	for _, p := range r.v8iso.Places(8) {
		l = append(l, trace.Args{"functionName": p.Function, "url": r.scriptAddress(p.Script), "lineNumber": p.Line, "columnNumber": p.Col, "scriptId": "0"})
	}
	return l
}

// asked records that a script has asked for something, or given it up.
func (r *Runtime) asked(name string, data trace.Args) {
	if rec := r.Trace.On(); rec != nil {
		if s := r.Stack(); s != nil {
			data["stackTrace"] = s
		}
		r.Trace.Now(rec, name, trace.Timeline, r.Trace.Data(rec, data))
	}
}

// during records what fn does.
func (r *Runtime) during(name string, data trace.Args, fn func()) {
	rec, start := r.Trace.On(), time.Now()
	fn()
	if rec != nil {
		r.Trace.Since(rec, name, trace.Timeline, start, r.Trace.Data(rec, data))
	}
}
