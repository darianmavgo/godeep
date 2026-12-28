package js

import (
	"context"
	"hash/crc32"
	"math"
	"strconv"
	"strings"
	"time"

	"godeep/board/clock"
	"godeep/pkg/web/trace"
	"godeep/pkg/web/v8"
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
	frame bool // the frame is among the data
	plain bool // without data, and of the category for details
}

func (r *Runtime) initTrace() {
	r.v8iso.Busy = func() func() {
		slow := r.Slower.Begin(r.v8iso)
		if r.Trace == nil || !r.Trace.Measured() {
			return slow
		}
		end := r.Trace.Work(trace.Script)
		return func() { slow(); end(false) }
	}
	if r.Trace == nil {
		return
	}
	r.v8iso.Compiled = func(s *v8.Script, began time.Time) {
		r.Trace.Compiled(clock.Since(began))
		if rec := r.Trace.On(); rec != nil {
			address := r.scriptAddress(s.Name)
			r.Trace.Since(rec, "v8.compile", "v8,"+trace.Timeline, began, trace.Args{"fileName": address, "worldId": 0,
				"data": trace.Args{"url": address, "scriptId": s.ID, "lineNumber": s.AtLine + 1, "columnNumber": s.AtCol + 1, "streamed": false}})
		}
	}
	r.v8iso.Adopted = func(s *v8.Script) {
		if rec := r.Trace.On(); rec != nil {
			r.rundown(rec, s)
			r.scriptCompiled(rec, s)
		}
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
		if rec := r.Trace.On(); on && rec.Wants(trace.Profiler) && (rec.Wants(trace.Scripts) || rec.Wants(trace.Sources)) { // CpuProfiler::StartProfiling
			for _, s := range r.v8iso.Scripts() {
				r.rundown(rec, s)
			}
		}
	}
}

// Unheard says in a recording that the page got an event which no script hears.
func (r *Runtime) Unheard(typ string) {
	if r != nil && !r.closed && r.Trace != nil && r.Trace.On() != nil {
		r.traced("event", []value.Value{value.FromString(typ)})
		r.traced("end", nil)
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
			switch {
			case rec == nil || m.name == "":
			case m.plain:
				r.Trace.Since(rec, m.name, "disabled-by-default-"+trace.Timeline, m.start, trace.Args{})
			default:
				args := trace.Args{"data": m.data}
				if m.frame {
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
		m := mark{start: clock.Now()}
		if arg(0).Kind() == value.KindFunction {
			if p, ok := r.v8iso.PlaceOf(arg(0).Fn()); ok {
				m.name, m.frame = "FunctionCall", true
				m.data = trace.Args{"functionName": p.Function, "url": r.scriptAddress(p.Script), "lineNumber": p.Line, "columnNumber": p.Col, "scriptId": strconv.Itoa(p.ID), "isolate": r.isolateName(), "sampleTraceId": trace.Sample()}
			}
		}
		r.marks = append(r.marks, m)
	case "event":
		data := trace.Args{"type": arg(0).ToString()}
		r.Trail(data)
		r.marks = append(r.marks, mark{name: "EventDispatch", start: clock.Now(), data: data})
	case "plain":
		r.marks = append(r.marks, mark{name: arg(0).ToString(), start: clock.Now(), plain: true})
	case "time", "timeEnd": // console.time
		label, ph := arg(0).ToString(), "b"
		if what == "timeEnd" {
			ph = "e"
		}
		rec.Add(trace.Event{Name: label, Cat: trace.Console, Ph: ph, ID: "0x" + strconv.FormatUint(uint64(r.Trace.Process)<<32|uint64(crc32.ChecksumIEEE([]byte(label))), 16), At: clock.Now(),
			Process: r.Trace.Process, Thread: r.Trace.Thread})
	case "begin", "asked": // its name, and then the names and values of what it says
		data := trace.Args{}
		for i := 1; i+1 < len(a); i += 2 {
			data[a[i].ToString()] = v8ValueToGo(a[i+1])
		}
		if name := arg(0).ToString(); name == "SchedulePostMessage" { // whose frame isn't said, nor that of its end
			r.Trail(data)
			r.Trace.Now(rec, name, trace.Timeline, trace.Args{"data": data})
		} else if what == "asked" {
			r.asked(name, data)
		} else {
			if name == "XHRReadyStateChange" || name == "AbortPostTaskCallback" {
				r.Trail(data)
			}
			r.marks = append(r.marks, mark{name: name, start: clock.Now(), data: data, frame: name != "HandlePostMessage"})
		}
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
		e := trace.Event{Name: "EventTiming", Cat: trace.Timeline, Ph: "b", ID: "0x" + hex(r.measures), At: r.wall(arg(1).ToNumber()), Process: r.Trace.Process, Thread: r.Trace.Thread,
			Args: r.Trace.Data(rec, trace.Args{"type": arg(0).ToString(), "timeStamp": arg(1).ToNumber(), "enqueuedToMainThreadTime": arg(1).ToNumber(), "duration": arg(2).ToNumber() - arg(1).ToNumber(),
				"processingStart": arg(3).ToNumber(), "processingEnd": arg(4).ToNumber(), "cancelable": arg(5).ToString() == "true", "interactionId": id, "interactionOffset": n, "nodeId": r.Trace.Node(r.dom.Node(int(arg(7).ToNumber())))})}
		rec.Add(e)
		e.Ph, e.At, e.Args = "e", r.wall(arg(2).ToNumber()), trace.Args{}
		rec.Add(e)
	case "stamp": // inspector_time_stamp_event::Data
		data := trace.Args{"message": arg(0).ToString(), "sampleTraceId": trace.Sample()}
		for i, k := range []string{"name", "start", "end", "track", "trackGroup", "color", "devtools"} {
			switch v := arg(i); v.Kind() {
			case value.KindUndefined, value.KindNull:
			case value.KindNumber, value.KindSmi:
				if data[k] = v.ToNumber(); i == 1 || i == 2 {
					data[k] = trace.Micros(r.wall(v.ToNumber()))
				}
			case value.KindString:
				data[k] = v.Str()
			default:
				data[k] = ""
			}
		}
		if r.Trace.Thread >= trace.FirstWorker {
			data["worker"] = "0x" + hex(r.Trace.Thread)
		}
		r.Trace.Now(rec, "TimeStamp", trace.Timeline, r.Trace.Data(rec, data))
	}
}

// userTiming is performance.mark and measure; times are the page's.
func (r *Runtime) userTiming(rec *trace.Recorder, what, name string, start, took float64, detail value.Value) {
	at := r.wall(start)
	called := clock.Now()
	data := trace.Args{"startTime": start, "callTime": trace.Micros(called)}
	if detail.Kind() == value.KindString {
		data["detail"] = detail.Str()
	}
	args := data
	if what == "mark" {
		if data["sampleTraceId"] = trace.Sample(); r.Trace.Navigation != "" {
			data["navigationId"] = r.Trace.Navigation
		}
		args = trace.Args{"data": data}
	}
	e := trace.Event{Name: name, Cat: trace.UserTiming, Ph: "I", At: at, Args: args, Process: r.Trace.Process, Thread: r.Trace.Thread}
	if what == "mark" {
		rec.Add(e)
		return
	}
	r.measures++
	args["traceId"] = r.measures
	r.Trace.Since(rec, "UserTiming::Measure", trace.Timeline, called, trace.Args{"traceId": r.measures, "sampleTraceId": r.measures})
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
	if c, ok := r.clock.(wallClock); ok {
		// The same ms is the same time, whenever it is asked.
		return c.start.Add(time.Duration(math.Round(ms*1000)) * time.Microsecond)
	}
	return clock.Now().Add(time.Duration((ms - r.NowMS()) * float64(time.Millisecond)))
}

func (r *Runtime) scriptAddress(name string) string {
	if name == "" || strings.HasPrefix(name, "script#") {
		return r.DocumentURL
	}
	return name
}

// Stack is what the page's scripts are at, as events have it; nil if none runs.
func (r *Runtime) Stack() []trace.Args {
	var l []trace.Args
	for _, p := range r.v8iso.Places(8) {
		l = append(l, trace.Args{"functionName": p.Function, "url": r.scriptAddress(p.Script), "lineNumber": p.Line, "columnNumber": p.Col, "scriptId": strconv.Itoa(p.ID)})
	}
	return l
}

// Trail adds to data what the page's scripts are at, if that is asked for.
func (r *Runtime) Trail(data trace.Args) {
	if r.Trace.On().Wants(trace.Stacks) {
		data["sampleTraceId"] = trace.Sample()
		if s := r.Stack(); s != nil {
			data["stackTrace"] = s
		}
	}
}

// asked records that a script has asked for something, or given it up.
func (r *Runtime) asked(name string, data trace.Args) {
	if rec := r.Trace.On(); rec != nil {
		r.Trail(data)
		r.Trace.Now(rec, name, trace.Timeline, r.Trace.Data(rec, data))
	}
}

// during records what fn does.
func (r *Runtime) during(name string, data trace.Args, fn func()) {
	rec, start := r.Trace.On(), clock.Now()
	fn()
	if rec != nil {
		r.Trace.Since(rec, name, trace.Timeline, start, r.Trace.Data(rec, data))
	}
}
