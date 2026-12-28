package devtools

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/v8"
	"github.com/darianmavgo/gomium/web/v8/ignition"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// Runtime: what runs in the page's scripts, their values, and what they say
// (V8's v8-runtime-agent-impl.cc and v8-console-message.cc).

func init() { Register("Runtime", newRuntime) }

type scripts struct {
	s        *Session
	on       bool
	w        *world // of the page shown; nil until it is needed
	worlds   int    // counts them
	objects  int
	picked   []pick // $0 to $4
	compiled map[int]*v8.Code
	bindings []binding
	frames   []*world // of the pages in its frames
	unframe  func()   // ends the watch for those
	quiet    bool     // begin tells of them all together
	formats  bool     // of setCustomObjectFormatterEnabled
	stack    int      // of setMaxCallStackSizeToCapture; 0: as many as usual
	others   []*world // isolated ones of the page shown
	aparts   []*apart // scripts for those of new documents
	size     uint64   // what heap said last, of counted, which it asks again after count
	counted  *js.Runtime
	count    time.Time
	waits    []*wait // in the order they were asked for

	early func()   // ends keep's
	whole func()   // ends that whole call stacks are told
	kept  sync.Map // of each *js.Runtime that isn't shown yet what ends its keeping
}

func newRuntime(s *Session) Part {
	r := &scripts{s: s, compiled: map[int]*v8.Code{}}
	s.run = r
	return Part{
		Commands: Commands{
			"enable":  r.enable,
			"disable": r.disable,
			"runIfWaitingForDebugger": func(*Call) (any, error) {
				s.Resume()
				if i := s.worker(); i != nil {
					i.Go()
				}
				return nil, nil
			},
			"terminateExecution":              r.terminate,
			"evaluate":                        r.evaluate,
			"callFunctionOn":                  r.callFunctionOn,
			"awaitPromise":                    r.awaitPromise,
			"getProperties":                   r.getProperties,
			"releaseObject":                   r.releaseObject,
			"releaseObjectGroup":              r.releaseGroup,
			"queryObjects":                    r.query,
			"globalLexicalScopeNames":         r.lexicalNames,
			"compileScript":                   r.compile,
			"runScript":                       r.runScript,
			"discardConsoleEntries":           r.discard,
			"getIsolateId":                    r.isolateID,
			"getHeapUsage":                    r.heap,
			"getExceptionDetails":             r.details,
			"addBinding":                      r.addBinding,
			"removeBinding":                   r.removeBinding,
			"setCustomObjectFormatterEnabled": r.customize,
			"setMaxCallStackSizeToCapture":    r.setStackSize,
			"setAsyncCallStackDepth":          func(c *Call) (any, error) { return s.debug.setDepth(c) },
		},
		Page:  r.page,
		Close: func() { r.waits = nil; r.leave(); r.keep(false) },
	}
}

// keep has new documents keep what their scripts log until begin is there to tell of it.
// Without a listener they let go of the objects in it.
func (r *scripts) keep(yes bool) {
	if r.early != nil {
		r.early()
		r.whole()
		r.early = nil
		r.kept.Clear()
	}
	if yes {
		r.whole = r.s.target.Watch().Scripts()
		none := func(*js.Message) {}
		r.early = r.s.target.Watch().Begin(func(rt any) {
			_, stop := rt.(*js.Runtime).Watch(&js.Watcher{Said: none, Revoked: none})
			r.kept.Store(rt, stop)
		})
	}
}

var errRuntimeOff = errors.New("Runtime agent is not enabled")
var errNoContext = errors.New("Cannot find default execution context")

func (r *scripts) setStackSize(c *Call) (any, error) {
	var in struct {
		Size int `json:"size"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.Size < 0 {
		return nil, errors.New("maxCallStackSizeToCapture should be non-negative")
	}
	if !r.on {
		return nil, errRuntimeOff
	}
	if r.stack = in.Size; r.stack == 0 {
		r.stack = -1
	}
	for _, w := range r.mains() {
		w.page.Runtime.SetStackSize(r.stack)
	}
	if h := r.s.shared.Load(); h != nil {
		h.chain()
	}
	return nil, nil
}

// world is that of the page shown.
func (r *scripts) world() (*world, error) {
	p := r.s.page
	if p == nil {
		return nil, errNoContext
	}
	if r.w != nil && r.w.page == p {
		return r.w, nil
	}
	if err := p.EnsureJS(); err != nil {
		return nil, err
	}
	if h := r.s.shared.Load(); h != nil {
		h.come(p)
	}
	r.w = r.newWorld(p, newInspector(p.Runtime))
	r.watchFrames(p)
	return r.w, nil
}

func (r *scripts) leave() {
	if r.unframe != nil {
		r.unframe()
		r.unframe = nil
	}
	r.deaf()
	for _, w := range r.all() {
		clear(w.bound)
	}
	r.w, r.frames, r.others, r.counted = nil, nil, nil, nil
}

// deaf ends what listen began.
func (r *scripts) deaf() {
	for _, w := range r.mains() {
		if w.stop != nil {
			w.stop()
			w.stop = nil
		}
	}
}

func (r *scripts) page(*content.Page) {
	r.givesUp(nil, navigated)
	r.leave()
	clear(r.compiled)
	r.picked = nil
	if r.on {
		r.s.Event("Runtime.executionContextsCleared", nil)
		r.begin(true)
	}
	if r.s.page == nil {
		return
	}
	for _, a := range r.aparts {
		for _, w := range append([]*world{nil}, r.frames...) {
			p := r.s.page
			if w != nil {
				p = w.page
			}
			_ = r.runApart(*a, p)
		}
	}
}

func (r *scripts) enable(*Call) (any, error) {
	if !r.on {
		r.on = true
		r.keep(true)
		r.begin(false)
	}
	return nil, nil
}

func (r *scripts) disable(*Call) (any, error) {
	if r.on {
		r.on, r.formats, r.bindings = false, false, nil
		r.keep(false)
		clear(r.compiled)
		r.deaf()
		if r.stack != 0 {
			r.stack = 0
			for _, w := range r.mains() {
				w.page.Runtime.SetStackSize(0)
			}
		}
		for _, w := range r.all() {
			clear(w.objects)
			clear(w.groups)
			clear(w.bound)
			w.last = value.Undefined()
		}
	}
	return nil, nil
}

// begin tells of the page's world, and of what its scripts have said. here is whether it was
// said while the client listened, which is told with previews of the objects in it.
func (r *scripts) begin(here bool) {
	r.quiet = true
	_, err := r.world()
	if err == nil && r.s.page != nil {
		r.s.page.FillFrames()
	}
	if r.quiet = false; err != nil {
		return
	}
	for _, w := range slices.Backward(r.all()) {
		r.announce(w)
	}
	r.earlier(here)
}

func (r *scripts) unique(w *world) string { return r.s.LoaderID() + "." + strconv.Itoa(w.id) }

func ms(t time.Time) float64 { return float64(t.UnixMicro()) / 1000 }

// said tells of what a script has said, or of an error.
func (r *scripts) said(w *world, m *js.Message, previewed bool) {
	if len(m.Frames) > 0 {
		w = r.madeIn(w, m.Frames[0].Script.Realm)
	} else if m.Script != nil {
		w = r.madeIn(w, m.Script.Realm)
	}
	rt := w.page.Runtime
	rt.Mute(func() {
		if m.Type == "" {
			d := &exceptionDetails{ID: m.ID, Text: m.Text, Line: max(m.Line, 0), Column: max(m.Column, 0), URL: m.URL, Stack: trace(rt, m.Frames, m.Led), World: w.id}
			if strings.HasPrefix(d.URL, "data:") { // V8ConsoleMessage::setLocation
				d.URL = ""
			}
			if m.Script != nil {
				d.Script = strconv.Itoa(m.Script.ID)
			}
			if len(m.Frames) > 0 { // where the error was made, not where it was thrown
				d.Line, d.Column, d.Script = m.Frames[0].Line, m.Frames[0].Column, strconv.Itoa(m.Frames[0].Script.ID)
			}
			if len(m.Args) > 0 {
				d.Exception, _ = w.remote(m.Args[0], "console", wrapAs(false, previewed))
				d.Facts = rt.FactsOf(m.Args[0])
			} else {
				d.Text = m.Whole
			}
			r.s.Event("Runtime.exceptionThrown", map[string]any{"timestamp": ms(m.Time), "exceptionDetails": d})
			return
		}
		args := []*RemoteObject{}
		if m.Type == "table" && previewed && len(m.Args) > 0 && m.Args[0].IsObject() {
			var columns []string
			if len(m.Args) > 1 {
				switch c := m.Args[1]; c.Kind() {
				case value.KindString:
					columns = []string{c.Str()}
				case value.KindArray:
					for _, x := range c.Arr().Elements {
						if x.Kind() == value.KindString {
							columns = append(columns, x.Str())
						}
					}
				}
			}
			a, err := w.table(m.Args[0], columns)
			if err != nil || a.Preview == nil { // a function, for example
				a, err = w.remote(value.FromString(m.Text), "console", idOnly)
			}
			if err == nil {
				args = append(args, a)
			}
		} else {
			for _, v := range m.Args {
				a, err := w.remote(v, "console", wrapAs(false, previewed))
				if err != nil {
					break
				}
				args = append(args, a)
			}
		}
		e := map[string]any{"type": m.Type, "args": args, "executionContextId": w.id, "timestamp": ms(m.Time)}
		if t := trace(rt, m.Frames, m.Led); t != nil {
			switch m.Type {
			case "assert", "error", "trace", "warning":
			default: // the client can ask for the rest
				if t = trace(rt, m.Frames, nil); m.Led != nil && rt.V8().ChainDepth() > 0 {
					t = chained(rt, m.Frames, "", m.Led, 0)
				}
			}
			e["stackTrace"] = t
		}
		if m.Console != "" {
			e["context"] = m.Console
		}
		r.s.Event("Runtime.consoleAPICalled", e)
	})
}

// in finds the world that a command names.
func (r *scripts) in(id *int, unique *string) (*world, error) {
	w, err := r.world()
	switch {
	case id != nil && unique != nil:
		return nil, &Error{Code: invalidParams, Message: "contextId and uniqueContextId are mutually exclusive"}
	case err != nil:
		return nil, err
	case id != nil:
		if w = r.at(*id); w == nil {
			return nil, errors.New("Cannot find context with specified id")
		}
	case unique != nil:
		i := slices.IndexFunc(r.all(), func(w *world) bool { return r.unique(w) == *unique })
		if i < 0 {
			return nil, &Error{Code: invalidParams, Message: "uniqueContextId not found"}
		}
		w = r.all()[i]
	}
	return w, nil
}

// object finds the value with an id.
func (r *scripts) object(id string) (*world, object, error) {
	of, n, err := cutID(id)
	if err != nil {
		return nil, object{}, err
	}
	if _, err := r.world(); err != nil { // the first command may be about something of another client
		return nil, object{}, err
	}
	w := r.at(of)
	if w == nil {
		return nil, object{}, errors.New("Cannot find context with specified id")
	}
	o, ok := w.objects[n]
	if !ok {
		return nil, object{}, errors.New("Could not find object with given id")
	}
	return w, o, nil
}

// answer is the result of a command that has run a script.
type answer struct {
	Result    *RemoteObject     `json:"result"`
	Exception *exceptionDetails `json:"exceptionDetails,omitempty"`
}

// wrapped answers with v, or with err, which a script threw.
// wrappedPure is wrapped for what may have no side effect: to show it may have one too.
func (r *scripts) wrappedPure(w *world, v value.Value, err error, group string, as wrap) (any, error) {
	check := func(show func() error) (thrown bool, err error) {
		_, err = w.in.Purely(func() (value.Value, error) { return value.Undefined(), show() })
		var je *ignition.JSException
		return errors.As(err, &je), err
	}
	var a answer
	thrown := err != nil
	if !thrown {
		if thrown, err = check(func() (err error) { a.Result, err = w.remote(v, group, as); return err }); err == nil {
			if group == "console" {
				w.last = v
			}
			return a, nil
		}
		if !thrown {
			return nil, err
		}
	}
	show := func() (e error) { a.Result, a.Exception, e = w.thrown(err, group); return e }
	thrown, e := check(show)
	if thrown {
		err = e
		if _, e = check(show); a.Result != nil {
			e = nil
		}
	}
	if e != nil {
		return nil, e
	}
	return a, nil
}

func (r *scripts) wrapped(w *world, v value.Value, err error, group string, as wrap) (any, error) {
	if err != nil {
		o, d, e := w.thrown(err, group)
		if e != nil {
			return nil, e
		}
		return answer{o, d}, nil
	}
	o, err := w.remote(v, group, as)
	if err != nil {
		return nil, err
	}
	if group == "console" {
		w.last = v
	}
	return answer{Result: o}, nil
}

// wait is a command that waits for a promise of w.
type wait struct {
	w    *world
	done func(result any, err error)
}

// givesUp answers the commands that wait for a promise of p, which has gone; all of them, for nil.
func (r *scripts) givesUp(p *content.Page, why string) {
	r.waits = slices.DeleteFunc(r.waits, func(x *wait) bool {
		if p != nil && x.w.page != p {
			return false
		}
		x.done(nil, errors.New(why))
		return true
	})
}

// settle answers c once v, a promise, has settled. pick says which value it is.
func (r *scripts) settle(c *Call, w *world, v value.Value, group string, as wrap, typed bool) {
	x := &wait{w, c.Later()}
	r.waits = append(r.waits, x)
	iso := w.in.Isolate
	if v.IsObject() && (v.Kind() != value.KindObject || v.Obj().PromiseData() == nil) { // one of a frame's, or anything with a then
		v = iso.NewResolvedPromise(v)
	}
	tell := func(result any, err error) (value.Value, error) {
		r.waits = slices.DeleteFunc(r.waits, func(y *wait) bool { return x == y })
		x.done(result, err)
		return value.Undefined(), nil
	}
	iso.AttachPromiseHandlers(v, func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		x := first(a)
		if typed && x.Kind() == value.KindArray {
			x = first(x.Arr().Elements)
		}
		return tell(r.wrapped(w, x, nil, group, as))
	}, func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		return tell(w.refused(v, first(a), group, as, typed))
	})
}

func first(a []value.Value) value.Value {
	if len(a) == 0 {
		return value.Undefined()
	}
	return a[0]
}

// limitOf is the time that ms gives a script; 0, for nil, is no limit.
func limitOf(ms *float64) time.Duration {
	if ms == nil {
		return 0
	}
	return max(1, time.Duration(*ms*float64(time.Millisecond)))
}

// do runs a script for the person at the tools, then the callbacks that wait, and
// then the rest, which tells of the outcome.
func (w *world) do(silent bool, limit time.Duration, run func(ctx context.Context), rest func()) error {
	return w.page.ForTools(func(rt *js.Runtime) {
		all := func() {
			rt.Do(true, limit, run)
			rt.Do(true, 0, func(context.Context) { rest() })
		}
		if silent {
			rt.Mute(all)
		} else {
			all()
		}
	})
}

type how struct {
	Group   *string `json:"objectGroup"`
	Silent  bool    `json:"silent"`
	ByValue bool    `json:"returnByValue"`
	Preview bool    `json:"generatePreview"`
	Await   bool    `json:"awaitPromise"`
	Pure    bool    `json:"throwOnSideEffect"`
	API     bool    `json:"includeCommandLineAPI"`
	User    bool    `json:"userGesture"`
	Unique  *string `json:"uniqueContextId"`
}

// begin makes the page believe that the user has just used it, if the call asks for that.
func (h *how) begin(w *world) {
	if h.User && w.page != nil {
		w.page.UsedByTools()
	}
}

func (h *how) group() string {
	if h.Group == nil {
		return ""
	}
	return *h.Group
}

// terminate ends the script that runs, or else the next one. The answer comes when it has.
func (r *scripts) terminate(c *Call) (any, error) {
	h := r.s.shared.Load()
	if h == nil {
		return nil, nil
	}
	all := h.all()
	if slices.ContainsFunc(all, func(e *engine) bool { return e.iso.Terminating() }) {
		return nil, errors.New("There is current termination request in progress")
	}
	answer := c.Later()
	for _, e := range all {
		e.iso.Terminate(func() {
			for _, e := range all {
				e.iso.Spare()
			}
			answer(nil, nil)
		})
	}
	return nil, nil
}

func (r *scripts) evaluate(c *Call) (result any, err error) {
	var in struct {
		how
		Expression source       `json:"expression" need:""`
		World      *int         `json:"contextId"`
		Timeout    *float64     `json:"timeout"`
		Unbroken   bool         `json:"disableBreaks"`
		Repl       bool         `json:"replMode"`
		Unsafe     *bool        `json:"allowUnsafeEvalBlockedByCSP"`
		Deep       *deepOptions `json:"serializationOptions"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	w, err := r.in(in.World, in.Unique)
	if err != nil {
		return nil, err
	}
	as, err := wrapFor(in.Deep, in.ByValue, in.Preview)
	if err != nil {
		return nil, err
	}
	var v value.Value
	var failed error
	later := false
	e := w.do(in.Silent || in.Pure, limitOf(in.Timeout), func(ctx context.Context) {
		in.begin(w)
		if in.Unsafe != nil && !*in.Unsafe {
			w.page.EvalAsPage()
		}
		if in.API {
			defer r.lend(ctx, w)()
		}
		if in.Pure {
			v, failed = w.in.Purely(func() (v value.Value, err error) {
				v, later, err = w.run(ctx, string(in.Expression), in.Repl)
				return v, err
			})
			if failed == nil && (later || in.Await && !in.Repl) {
				if v, failed = w.in.Fulfilled(v); later && v.Kind() == value.KindArray {
					v = first(v.Arr().Elements)
				}
			}
			return
		}
		run := func() { v, later, failed = w.run(ctx, string(in.Expression), in.Repl) }
		if d := w.in.Debugging(); d != nil && in.Unbroken {
			d.Unbroken(run)
		} else {
			run()
		}
	}, func() {
		if in.Pure {
			result, err = r.wrappedPure(w, v, failed, in.group(), as)
			return
		}
		r.s.Nodes().Ran()
		if failed == nil && (later || in.Await) {
			r.settle(c, w, v, in.group(), as, later)
			return
		}
		result, err = r.wrapped(w, v, failed, in.group(), as)
	})
	if e != nil {
		return nil, e
	}
	return result, err
}

func (r *scripts) callFunctionOn(c *Call) (result any, err error) {
	var in struct {
		how
		Function string         `json:"functionDeclaration"`
		Object   *string        `json:"objectId"`
		World    *int           `json:"executionContextId"`
		Args     []callArgument `json:"arguments"`
		Deep     *deepOptions   `json:"serializationOptions"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n := 0
	for _, has := range []bool{in.Object != nil, in.World != nil, in.Unique != nil} {
		if has {
			n++
		}
	}
	if n > 1 {
		return nil, &Error{Code: invalidParams, Message: "ObjectId, executionContextId and uniqueContextId must mutually exclude each other"}
	}
	if n < 1 {
		return nil, &Error{Code: invalidParams, Message: "Either objectId or executionContextId or uniqueContextId must be specified"}
	}
	var w *world
	var this value.Value
	group := in.group()
	if in.Object != nil {
		var o object
		if w, o, err = r.object(*in.Object); err != nil {
			return nil, err
		}
		if this = o.v; in.Group == nil {
			group = o.group
		}
	} else {
		if w, err = r.in(in.World, in.Unique); err != nil {
			return nil, err
		}
		this = w.self()
	}
	var v value.Value
	var failed error
	notFunction := false
	as, err := wrapFor(in.Deep, in.ByValue, in.Preview)
	if err != nil {
		return nil, err
	}
	e := w.do(in.Silent || in.Pure, 0, func(ctx context.Context) {
		in.begin(w)
		var args []value.Value
		for _, a := range in.Args {
			var x value.Value
			if x, err = r.argument(ctx, w, a); err != nil {
				return
			}
			args = append(args, x)
		}
		var f value.Value
		if f, _, failed = w.run(ctx, "("+in.Function+")", false); failed != nil {
			as = idOnly
			return
		}
		if notFunction = !f.IsCallable(); !notFunction {
			call := func() (value.Value, error) { return w.in.Call(ctx, f, this, args) }
			if in.Pure {
				if v, failed = w.in.Purely(call); failed == nil && in.Await {
					v, failed = w.in.Fulfilled(v)
				}
			} else {
				v, failed = call()
			}
		}
	}, func() {
		if !in.Pure {
			r.s.Nodes().Ran()
		}
		switch {
		case err != nil:
		case notFunction:
			err = errors.New("Given expression does not evaluate to a function")
		case in.Pure:
			result, err = r.wrappedPure(w, v, failed, group, as)
		case failed == nil && in.Await:
			r.settle(c, w, v, group, as, false)
		default:
			result, err = r.wrapped(w, v, failed, group, as)
		}
	})
	if e != nil {
		return nil, e
	}
	return result, err
}

type callArgument struct {
	Value          json.RawMessage `json:"value"`
	Unserializable *string         `json:"unserializableValue"`
	Object         *string         `json:"objectId"`
}

func (r *scripts) argument(ctx context.Context, w *world, a callArgument) (value.Value, error) {
	src := ""
	switch {
	case a.Object != nil:
		of, n, err := cutID(*a.Object)
		if err != nil {
			return value.Value{}, err
		}
		if of != w.id {
			return value.Value{}, errors.New("Argument should belong to the same JavaScript world as target object")
		}
		o, ok := w.objects[n]
		if !ok {
			return value.Value{}, errors.New("Could not find object with given id")
		}
		return o.v, nil
	case a.Unserializable != nil:
		if src = *a.Unserializable; src == "NaN" || src == "Infinity" || src == "-Infinity" {
			src = `Number("` + src + `")`
		}
	case len(a.Value) > 0:
		src = "(" + string(a.Value) + ")"
	default:
		return value.Undefined(), nil
	}
	v, err := w.in.EvalOnce(ctx, src)
	if err != nil {
		return v, errors.New("Couldn't parse value object in call argument")
	}
	return v, nil
}

func (r *scripts) awaitPromise(c *Call) (any, error) {
	var in struct {
		how
		Promise string `json:"promiseObjectId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	w, o, err := r.object(in.Promise)
	if err != nil {
		return nil, err
	}
	if o.v.Kind() != value.KindObject || o.v.Obj().PromiseData() == nil {
		return nil, errors.New("Could not find promise with given id")
	}
	return nil, w.do(false, 0, func(context.Context) {
		r.settle(c, w, o.v, o.group, wrapAs(in.ByValue, in.Preview), false)
	}, func() {})
}

type property struct {
	Name         string        `json:"name"`
	Value        *RemoteObject `json:"value,omitempty"`
	Writable     *bool         `json:"writable,omitempty"`
	Get          *RemoteObject `json:"get,omitempty"`
	Set          *RemoteObject `json:"set,omitempty"`
	Configurable *bool         `json:"configurable,omitempty"`
	Enumerable   *bool         `json:"enumerable,omitempty"`
	Thrown       bool          `json:"wasThrown,omitempty"`
	Own          bool          `json:"isOwn,omitempty"`
	Symbol       *RemoteObject `json:"symbol,omitempty"`
}

func (r *scripts) getProperties(c *Call) (result any, err error) {
	var in struct {
		Object     string `json:"objectId" need:""`
		Own        bool   `json:"ownProperties"`
		Accessors  bool   `json:"accessorPropertiesOnly"`
		Preview    bool   `json:"generatePreview"`
		NotIndexed bool   `json:"nonIndexedPropertiesOnly"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	w, o, err := r.object(in.Object)
	if err != nil {
		return nil, err
	}
	if !o.v.IsObject() {
		return nil, errors.New("Value with given id is not an object")
	}
	e := w.do(true, 0, func(ctx context.Context) {
		as := wrapAs(false, in.Preview)
		tell := func(v value.Value, as wrap) *RemoteObject {
			x, e := w.remote(v, o.group, as)
			if e != nil && err == nil {
				err = e
			}
			return x
		}
		all, failed := w.in.Properties(ctx, o.v, v8.PropertiesOf{Own: in.Own, Accessors: in.Accessors, NotIndexed: in.NotIndexed})
		out := map[string]any{"result": []property{}}
		result = out
		if failed != nil {
			var d *exceptionDetails
			if _, d, err = w.thrown(failed, o.group); err == nil {
				out["exceptionDetails"] = d
			}
			return
		}
		l := make([]property, 0, len(all))
		for i := range all {
			x := &all[i]
			p := property{Name: x.Name, Configurable: &x.Configurable, Enumerable: &x.Enumerable, Own: x.Own}
			if x.HasValue {
				p.Value, p.Writable = tell(x.Value, as), &x.Writable
			}
			if x.Unavailable {
				p.Writable = &x.Writable
			}
			if x.HasGet {
				p.Get = tell(x.Get, as)
			}
			if x.HasSet {
				p.Set = tell(x.Set, as)
			}
			if x.Symbol.Kind() == value.KindSymbol {
				p.Symbol = tell(x.Symbol, as)
			}
			if x.Err != nil {
				if p.Value, _, _ = w.thrown(x.Err, o.group); p.Value != nil {
					p.Thrown = true
				}
			}
			l = append(l, p)
		}
		out["result"] = l
		if !in.Accessors {
			var inner []property
			for _, x := range w.in.Inside(ctx, o.v) {
				p := property{Name: x.Name}
				if x.At != nil {
					at, _ := json.Marshal(map[string]any{"scriptId": strconv.Itoa(x.At.Script), "lineNumber": x.At.Line, "columnNumber": x.At.Column})
					p.Value = &RemoteObject{Type: "object", Subtype: "internal#location", Value: at, Description: "Object"}
				} else {
					p.Value = tell(x.Value, idOnly)
				}
				inner = append(inner, p)
			}
			if inner != nil {
				out["internalProperties"] = inner
			}
		}
		var private []property
		for _, x := range w.in.Private(o.v, in.Accessors) {
			p := property{Name: x.Name}
			if x.HasValue {
				p.Value = tell(x.Value, idOnly)
			}
			if x.HasGet {
				p.Get = tell(x.Get, idOnly)
			}
			if x.HasSet {
				p.Set = tell(x.Set, idOnly)
			}
			private = append(private, p)
		}
		if private != nil {
			out["privateProperties"] = private
		}
	}, func() {})
	if e != nil {
		err = e
	}
	return result, err
}

func (r *scripts) releaseObject(c *Call) (any, error) {
	var in struct {
		Object string `json:"objectId" need:""`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	w, _, err := r.object(in.Object)
	if err != nil {
		return nil, err
	}
	_, n, _ := cutID(in.Object)
	delete(w.objects, n)
	return nil, nil
}

func (r *scripts) releaseGroup(c *Call) (any, error) {
	var in struct {
		Group string `json:"objectGroup" need:""`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	for _, w := range r.all() {
		w.release(in.Group)
	}
	return nil, nil
}

// query answers with an array of all objects that have a prototype.
func (r *scripts) query(c *Call) (any, error) {
	var in struct {
		Proto string  `json:"prototypeObjectId" need:""`
		Group *string `json:"objectGroup"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	w, o, err := r.object(in.Proto)
	if err != nil {
		return nil, err
	}
	if !o.v.IsObject() {
		return nil, errors.New("Prototype should be instance of Object")
	}
	if in.Group == nil {
		in.Group = &o.group
	}
	var held []value.Value
	for _, a := range r.all() {
		if a.page == w.page {
			for _, x := range a.objects {
				held = append(held, x.v)
			}
		}
	}
	x, err := w.remote(w.page.Runtime.Having(w.in, o.v, held), *in.Group, idOnly)
	if err != nil {
		return nil, err
	}
	return map[string]any{"objects": x}, nil
}

func (r *scripts) lexicalNames(c *Call) (any, error) {
	var in struct {
		World *int `json:"executionContextId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	w, err := r.in(in.World, nil)
	if err != nil {
		return nil, err
	}
	return map[string]any{"names": append([]string{}, w.in.LexicalNames()...)}, nil
}

func (r *scripts) compile(c *Call) (result any, err error) {
	var in struct {
		Expression source `json:"expression"`
		URL        string `json:"sourceURL"`
		Persist    bool   `json:"persistScript"`
		World      *int   `json:"executionContextId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if !r.on {
		return nil, errRuntimeOff
	}
	w, err := r.in(in.World, nil)
	if err != nil {
		return nil, err
	}
	back := w.within()
	code, failed := w.in.CompileAt(string(in.Expression), in.URL, false)
	back()
	if failed != nil {
		_, d, err := w.thrown(failed, "")
		if err != nil {
			return nil, err
		}
		return map[string]any{"exceptionDetails": d}, nil
	}
	if !in.Persist {
		return nil, nil
	}
	id := code.Script().ID
	r.compiled[id] = code
	return map[string]any{"scriptId": strconv.Itoa(id)}, nil
}

func (r *scripts) runScript(c *Call) (result any, err error) {
	var in struct {
		how
		Script string `json:"scriptId"`
		World  *int   `json:"executionContextId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if !r.on {
		return nil, errRuntimeOff
	}
	id, _ := strconv.Atoi(in.Script)
	code := r.compiled[id]
	if code == nil {
		return nil, errors.New("No script with given id")
	}
	w, err := r.in(in.World, nil)
	if err != nil {
		return nil, err
	}
	delete(r.compiled, id)
	var v value.Value
	var failed error
	as := wrapAs(in.ByValue, in.Preview)
	e := w.do(in.Silent, 0, func(ctx context.Context) {
		if in.API {
			defer r.lend(ctx, w)()
		}
		defer w.within()()
		v, _, failed = w.in.RunCode(ctx, code)
	}, func() {
		if failed == nil && in.Await {
			r.settle(c, w, v, in.group(), as, false)
			return
		}
		result, err = r.wrapped(w, v, failed, in.group(), as)
	})
	if e != nil {
		err = e
	}
	return result, err
}

// forget lets go of what the console had: V8 does in each session once one of them, or the
// page, has cleared it.
func (r *scripts) forget() {
	for _, w := range r.all() {
		w.release("console")
	}
}

func (r *scripts) discard(*Call) (any, error) {
	r.forget()
	if r.s.page != nil && r.s.page.Runtime != nil {
		r.s.page.Runtime.ForgetMessages()
		r.s.page.ForgetSaid()
		for _, w := range r.frames {
			w.page.Runtime.ForgetMessages()
		}
	}
	return nil, nil
}

// heap tells how much the page's scripts and its document hold. To count that takes
// longer the more there is, so it is done again only after a rest.
func (r *scripts) heap(*Call) (any, error) {
	if p := r.s.page; p == nil || p.Runtime == nil {
		r.size = 0
	} else if start := time.Now(); r.counted != p.Runtime || start.After(r.count) {
		r.size, r.counted = p.Runtime.Size(), p.Runtime
		for _, w := range r.frames {
			r.size += w.page.Runtime.Size()
		}
		r.count = start.Add(20 * time.Since(start))
	}
	return map[string]any{"usedSize": r.size, "totalSize": r.size, "embedderHeapUsedSize": 0, "backingStorageSize": 0}, nil
}

func (r *scripts) details(c *Call) (any, error) {
	var in struct {
		Error string `json:"errorObjectId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	w, o, err := r.object(in.Error)
	if err != nil {
		return nil, err
	}
	if o.v.Kind() != value.KindObject || !o.v.Obj().IsError {
		return nil, errors.New("errorObjectId is not a JS error object")
	}
	x, d, err := w.thrown(w.in.Caught(o.v), o.group)
	if err != nil {
		return nil, err
	}
	s, _, _ := strings.Cut(x.Description, "\n    at ")
	d.Text = "Uncaught " + s
	d.Facts = w.page.Runtime.FactsOf(o.v)
	return map[string]any{"exceptionDetails": d}, nil
}

func (r *scripts) addBinding(c *Call) (any, error) {
	var in struct {
		Name  string  `json:"name"`
		World *int    `json:"executionContextId"`
		In    *string `json:"executionContextName"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.World != nil && in.In != nil {
		return nil, &Error{Code: invalidParams, Message: "executionContextName is mutually exclusive with executionContextId"}
	}
	if in.World != nil {
		w := r.at(*in.World)
		if w == nil {
			return nil, &Error{Code: invalidParams, Message: "Cannot find execution context with given executionContextId"}
		}
		r.bind(w, in.Name)
		return nil, nil
	}
	b := binding{name: in.Name}
	if in.In != nil {
		b.world = *in.In
	}
	if !slices.Contains(r.bindings, b) {
		r.bindings = append(r.bindings, b)
	}
	if _, err := r.world(); err != nil {
		return nil, nil // it waits for the page
	}
	for _, w := range r.all() {
		if w.name == b.world {
			r.bind(w, in.Name)
		}
	}
	return nil, nil
}

// bind gives scripts a function that tells the client what it is called with.
func (r *scripts) bind(w *world, name string) {
	if w.bound[name] != nil {
		return
	}
	bound := w.bound // all that the page keeps of the session
	bound[name] = func(s string) {
		r.s.Event("Runtime.bindingCalled", map[string]any{"name": name, "payload": s, "executionContextId": w.id})
	}
	iso := w.in.Isolate
	w.put(name, iso.NewFunction(name, 0, func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) != 1 || a[0].Kind() != value.KindString {
			return value.Undefined(), iso.ThrowError("Error", "Invalid arguments: should be exactly one string.")
		}
		if tell := bound[name]; tell != nil {
			tell(a[0].Str())
		}
		return value.Undefined(), nil
	}))
}

func (r *scripts) removeBinding(c *Call) (any, error) {
	var in struct {
		Name string `json:"name"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	r.bindings = slices.DeleteFunc(r.bindings, func(b binding) bool { return b.name == in.Name })
	for _, w := range r.all() {
		delete(w.bound, in.Name)
	}
	return nil, nil
}

//go:embed console.js
var consoleAPI string

// lend gives scripts the functions of the console, such as $ and copy, but for the
// names that the page has taken. The function it returns takes them back.
func (r *scripts) lend(ctx context.Context, w *world) func() {
	iso := w.in.Isolate
	if !w.api.IsObject() {
		make, err := iso.EvalInternal(ctx, consoleAPI, "devtools-console")
		if err != nil {
			return func() {}
		}
		host := iso.NewFunction("", 0, func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
			return r.asked(ctx, w, a), nil
		})
		if w.api, err = iso.Call(ctx, make, value.Undefined(), []value.Value{host}); err != nil {
			return func() {}
		}
		for _, name := range w.api.Obj().OwnKeys(true) {
			if f, _ := w.api.Obj().Get(name); f.Kind() == value.KindFunction {
				iso.MarkBuiltin(f.Fn(), name)
			}
		}
	}
	g := iso.Global()
	has := func(name string) bool {
		_, has := g.Get(name)
		return has || iso.Cells()[name] != nil
	}
	if w.own != nil {
		g = w.own
		has = func(name string) bool { return g.GetOwnDescriptor(name) != nil }
	}
	lent := map[string]*value.Function{}
	api := w.api.Obj()
	for _, name := range api.OwnKeys(true) {
		if has(name) {
			continue
		}
		v, _ := api.Get(name)
		called := len(name) == 2 && name[0] == '$' && name != "$$" && name != "$x" // $_ and $0 to $4 are values
		get := iso.NewFunction("get "+name, 0, func(ctx context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
			if !harmless[name] { // IsUnsafeCommandLineAPIFn: to read it counts as a side effect
				if err := iso.SideEffect(); err != nil {
					return value.Undefined(), err
				}
			}
			if called {
				if name == "$_" {
					return r.asked(ctx, w, []value.Value{value.FromString("last")}), nil
				}
				return r.asked(ctx, w, []value.Value{value.FromString("node"), value.NumberValue(float64(name[1] - '0'))}), nil
			}
			return v, nil
		})
		// What a script gives the name becomes the page's.
		set := iso.NewFunction("set "+name, 1, func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
			g.Delete(name)
			g.DefineProperty(name, value.PropDesc{HasValue: true, Value: first(a), Writable: true, Enumerable: true, Configurable: true})
			g.Moved()
			return value.Undefined(), nil
		})
		g.DefineProperty(name, value.PropDesc{HasGet: true, Get: get, HasSet: true, Set: set, Configurable: true})
		lent[name] = get.Fn()
	}
	g.Moved()
	return func() {
		for name, get := range lent {
			if d := g.GetOwnDescriptor(name); d != nil && d.IsAccessor() && d.Get.Fn() == get {
				g.Delete(name)
			}
		}
		g.Moved()
	}
}

// asked is what a function of the console wants of the browser.
// harmless are the functions of the console that have no side effect.
var harmless = map[string]bool{"keys": true, "values": true, "$": true, "$$": true, "$x": true, "getEventListeners": true,
	"$_": true, "$0": true, "$1": true, "$2": true, "$3": true, "$4": true}

func (r *scripts) asked(ctx context.Context, w *world, a []value.Value) value.Value {
	if len(a) == 0 {
		return value.Undefined()
	}
	arg := func(i int) value.Value {
		if i < len(a) {
			return a[i]
		}
		return value.Undefined()
	}
	switch what := a[0].ToString(); what {
	case "last":
		return w.last
	case "node":
		if i := int(arg(1).ToNumber()); i < len(r.picked) {
			v := r.picked[i](ctx, w)
			return v
		}
	case "name", "role":
		if arg(2).Truthy() {
			_, w.heard = w.page.Accessibility()
		}
		n := js.NodeOf(arg(1))
		if n == nil || n.Type != dom.TypeElement || !w.page.Renders(n) {
			break
		}
		o := w.heard(n)
		switch {
		case o == nil:
			return value.FromString("")
		case what == "name":
			s, _, _ := o.Name()
			return value.FromString(s)
		}
		s, own, _ := content.AXRole(o.Role)
		if own {
			s = ""
		}
		return value.FromString(s)
	case "listeners":
		var l []js.Heard
		w.in.Unchecked(func() { l, _ = w.page.Runtime.HeardAt(ctx, arg(1)) })
		for _, h := range l {
			of, f := r.home(w, h.Func)
			if x := r.apartOf(of, f); x != nil {
				of = x
			}
			if of == w && f.IsCallable() {
				w.in.Call(ctx, arg(2), value.Undefined(), []value.Value{value.FromString(h.Type), h.Given, value.FromBool(h.Capture), value.FromBool(h.Passive), value.FromBool(h.Once)})
			}
		}
	case "debug", "undebug", "monitor", "unmonitor":
		if d := r.s.debug; d.on && d.h != nil && arg(1).Kind() == value.KindFunction {
			d.command(w, what, arg(1).Fn(), arg(2))
		}
	case "inspect", "copy", "queryObjects":
		if !r.on {
			break
		}
		o, err := w.remote(arg(1), "", idOnly)
		if err != nil {
			break
		}
		hints := map[string]any{}
		switch {
		case what == "copy":
			hints["copyToClipboard"] = true
		case what == "queryObjects":
			hints["queryObjects"] = true
		case arg(2).Truthy():
			hints["omitFocus"] = true
		}
		r.s.Event("Runtime.inspectRequested", map[string]any{"object": o, "hints": hints, "executionContextId": w.id})
	}
	return value.Undefined()
}

// InspectNode makes n what $0 is in the console.
func (s *Session) InspectNode(n *dom.Node) {
	s.inspect(func(ctx context.Context, w *world) value.Value {
		v, _ := valueOf(ctx, w, n, s.Nodes().Page(n))
		return v
	})
}

// pick is something that the user picked in a panel, looked up when the console asks.
type pick func(ctx context.Context, w *world) value.Value

func (s *Session) inspect(p pick) {
	r := s.run
	r.picked = append([]pick{p}, r.picked[:min(len(r.picked), 4)]...)
}

// NodeObject is n as a value of the scripts of its page, for commands such as
// DOM.resolveNode. The object belongs to the group.
func (s *Session) NodeObject(n *dom.Node, group string) (o *RemoteObject, err error) {
	w, err := s.run.of(s.Nodes().Page(n))
	if err != nil {
		return nil, err
	}
	return s.run.nodeObject(w, n, w.page, group)
}

// Wrap is v as the protocol has it, with a preview if wanted. An object gets an id, which
// is good until group is released.
func (s *Session) Wrap(v value.Value, group string, preview bool) (o *RemoteObject, err error) {
	w, err := s.run.world()
	if err != nil {
		return nil, err
	}
	w.page.Runtime.Do(false, 0, func(context.Context) { o, err = w.remote(v, group, wrapAs(false, preview)) })
	return o, err
}

// ReleaseGroup forgets the objects of a group.
func (s *Session) ReleaseGroup(group string) {
	for _, w := range s.run.all() {
		w.release(group)
	}
}

// FunctionPlace is where v, a function, is written: the script's id, the line and the
// column, both from 0. It is not ok for one that no script has.
func (s *Session) FunctionPlace(v value.Value) (script string, line, column int, ok bool) {
	w, err := s.run.world()
	if err != nil || v.Kind() != value.KindFunction {
		return "", 0, 0, false
	}
	at := w.in.LocationOf(v.Fn())
	if at == nil {
		return "", 0, 0, false
	}
	return strconv.Itoa(at.Script), at.Line, at.Column, true
}

// ObjectNode is the node that has the object's id, or an error as Chromium's.
func (s *Session) ObjectNode(id string) (*dom.Node, error) {
	w, o, err := s.run.object(id)
	if err != nil {
		return nil, err
	}
	n := w.page.Runtime.NodeBehind(o.v)
	if n == nil {
		var tag string
		w.page.Runtime.Do(false, 0, func(ctx context.Context) { n, tag = w.page.Runtime.PartBehind(ctx, o.v) })
		if n != nil {
			for _, p := range s.Nodes().pseudos(n) {
				if p.Tag == tag {
					return p, nil
				}
			}
		}
		return nil, errors.New("Object id doesn't reference a Node")
	}
	return n, nil
}

// ObjectValue is the value with the object's id, and the page's engine.
func (s *Session) ObjectValue(id string) (value.Value, *v8.Inspector, error) {
	w, o, err := s.run.object(id)
	if err != nil {
		return value.Value{}, nil, err
	}
	return o.v, w.in, nil
}
