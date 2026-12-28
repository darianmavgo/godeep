package js

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"weak"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/v8"
	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// What developer tools hear of the scripts (V8's V8ConsoleMessage).

// Message is a call of console, or an error that nothing has caught.
type Message struct {
	Type    string        // of Runtime.consoleAPICalled; "" for an error
	Args    []value.Value // for an error what was thrown
	Time    time.Time
	Frames  []v8.Frame // the functions that ran, the innermost first
	Led     *v8.Chain  // to them, or nil
	Text    string     // as the log has it; for an error "Uncaught", or "Uncaught (in promise)"
	Console string     // of which console.context; "" for console itself
	Page    string     // the address of the page that said it, of one that is gone

	// Of an error:
	ID           int
	Whole        string // with what was thrown
	URL          string
	Script       *v8.Script // nil: not known
	Line, Column int        // from 0
	promise      weak.Pointer[value.JSPromise]
}

// Watcher is told of messages as they come.
type Watcher struct {
	Said    func(*Message)
	Revoked func(*Message) // an error that got a handler after all
	Cleared func()         // the console was; nil: it needn't know
}

const (
	keptMessages = 1000     // for a watcher that comes later
	keptSize     = 10 << 20 // see size
)

// StackSize is how many functions messages are kept with while somebody watches.
const StackSize = 200

// SetStackSize sets another number for StackSize.
func (r *Runtime) SetStackSize(n int) {
	if r.stackSize = n; len(r.watchers) > 0 {
		r.v8iso.KeepThrown(r.StackLimit())
	}
}

// StackLimit is that number.
func (r *Runtime) StackLimit() int {
	if r.stackSize == 0 {
		return StackSize
	}
	return max(r.stackSize, 0)
}

// size is about how many bytes the message keeps, without what its objects refer to, as
// V8 counts them.
func (m *Message) size() int {
	n := 2 * len(m.Text)
	for _, v := range m.Args {
		switch v.Kind() {
		case value.KindString:
			n += len(v.Str())
		case value.KindArray:
			n += 16 + 8*len(v.Arr().Elements)
		default:
			n += 32
		}
	}
	return n
}

// Watch has w told of what comes from now on. It returns what came before, and what
// ends that.
func (r *Runtime) Watch(w *Watcher) (before []*Message, stop func()) {
	r.watchers = append(r.watchers, w)
	r.v8iso.KeepThrown(r.StackLimit())
	return append([]*Message(nil), r.said...), func() {
		var l []*Watcher
		for _, x := range r.watchers {
			if x != w {
				l = append(l, x)
			}
		}
		r.watchers = l
		if len(l) == 0 {
			r.v8iso.KeepThrown(0)
			for _, m := range r.said {
				m.Led = nil
			}
		}
	}
}

// ForgetMessages is for a console that was cleared. Its counters begin again.
func (r *Runtime) ForgetMessages() {
	r.said, r.saidSize = nil, 0
	_, _ = r.Call("__consoleCleared")
	for _, w := range r.watchers {
		if w != nil && w.Cleared != nil {
			w.Cleared()
		}
	}
}

func (r *Runtime) say(m *Message) {
	if r.mute > 0 {
		return
	}
	// The console orders messages by their times, those of frames too, and ends its groups
	// by them.
	m.Time = r.v8iso.Now()
	if m.Type == "clear" {
		r.ForgetMessages()
	}
	for len(r.said) >= keptMessages {
		r.saidSize -= r.said[0].size()
		r.said = r.said[1:] // append moves the rest when the room is used up
	}
	r.said = append(r.said, m)
	r.saidSize += m.size()
	for r.saidSize > keptSize && len(r.said) > 0 {
		r.saidSize -= r.said[0].size()
		r.said = r.said[1:]
	}
	for _, w := range r.watchers {
		w.Said(m)
	}
}

// Mute has what fn does tell nobody of errors and messages.
func (r *Runtime) Mute(fn func()) {
	r.mute++
	defer func() { r.mute-- }()
	if d := r.v8iso.Debugging(); d != nil {
		d.Quietly(fn)
		return
	}
	fn()
}

// Warning is something that a page should do otherwise, or that took MS milliseconds.
type Warning struct {
	Kind, Text string
	MS         float64
	At         v8.Place // the function that it is about, if one is; else it is what runs
}

// Here is what runs now and what led to it, for a message of the browser.
func (r *Runtime) Here() ([]v8.Frame, *v8.Chain) {
	return r.v8iso.PageFrames(r.StackLimit()), r.v8iso.LedHere()
}

// Calls are the functions of the page that run now, the innermost first.
func (r *Runtime) Calls() []v8.Frame { return r.v8iso.PageFrames(StackSize) }

// framesFor are those that a message of that type is kept with: all if somebody
// watches, else where it comes from.
func (r *Runtime) framesFor(kind string) []v8.Frame {
	switch {
	case kind == "trace":
		return r.v8iso.PageFrames(StackSize)
	case len(r.watchers) > 0 && kind != "timeEnd":
		return r.v8iso.PageFrames(r.StackLimit())
	}
	return r.v8iso.PageFrames(1)
}

// errorFacts is what the tools can say of an error besides its text (exceptionMetaData).
type errorFacts struct {
	of    weak.Pointer[value.Object]
	facts map[string]string
}

// FactsOf returns what is known of the error v besides its text, by names of the
// protocol: the request that it came of, say.
func (r *Runtime) FactsOf(v value.Value) map[string]string {
	if len(r.facts) == 0 || v.Kind() != value.KindObject {
		return nil
	}
	for _, f := range r.facts {
		if f.of.Value() == v.Obj() {
			return f.facts
		}
	}
	return nil
}

// initFacts registers __know(error, name, value), which notes such a thing.
func (r *Runtime) initFacts() {
	r.v8iso.RegisterHostFunc("__know", func(_ context.Context, _ value.Value, a []value.Value) (v value.Value, err error) {
		if len(a) < 3 || a[0].Kind() != value.KindObject {
			return v, nil
		}
		name, is := a[1].ToString(), a[2].ToString()
		if known := r.FactsOf(a[0]); known != nil {
			known[name] = is
			return v, nil
		}
		r.facts = append(slices.DeleteFunc(r.facts, func(f errorFacts) bool { return f.of.Value() == nil }),
			errorFacts{weak.Make(a[0].Obj()), map[string]string{name: is}})
		return v, nil
	})
}

// Still has nothing of the page be called while its scripts are paused, but by a debugger.
func (r *Runtime) Still(ctx context.Context, on bool) {
	if r.stills.IsCallable() {
		_, _ = r.v8iso.Call(ctx, r.stills, value.Undefined(), []value.Value{value.FromBool(on)})
	}
}

// initChains registers what console.createTask is made of: __chain(name) gives a task,
// and __chained(task, fn) runs fn as a part of it.
func (r *Runtime) initChains() {
	type task struct{ *v8.Task }
	type sent struct{ *v8.Sent }
	r.v8iso.RegisterHostFunc("__stills", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		r.stills = a[0]
		return value.Undefined(), nil
	})
	r.v8iso.OnChains = func(on bool) { _, _ = r.Call("__chains", on) }
	r.v8iso.RegisterHostFunc("__chain", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		o := value.NewObject(r.v8iso.Shapes(), nil)
		if len(a) > 1 { // for another part of the page
			o.Data = sent{r.v8iso.LeadAway(a[0].ToString())}
		} else {
			o.Data = task{r.v8iso.Schedule(a[0].ToString(), true)}
		}
		return value.FromObject(o), nil
	})
	r.v8iso.RegisterHostFunc("__chained", func(ctx context.Context, _ value.Value, a []value.Value) (v value.Value, err error) {
		fn := func() { v, err = r.v8iso.Call(ctx, a[1], value.Value{}, nil) }
		if s, ok := a[0].Obj().Data.(sent); ok {
			r.v8iso.LedBy(s.Sent, fn)
			return v, err
		}
		t, _ := a[0].Obj().Data.(task)
		r.v8iso.Run(t.Task, fn)
		return v, err
	})
}

// initSaid registers __console(level, text, log, type, args): what the prelude's
// console says, and without a type what the browser does. A sixth argument is the name of
// a console.context. __clockMS() is the time for the console's timers. __deprecated(name)
// says that the script uses what Chromium's deprecation.json5 has under that name.
func (r *Runtime) initSaid() {
	r.v8iso.RegisterHostFunc("__clockMS", func(context.Context, value.Value, []value.Value) (value.Value, error) {
		if r.virtual != nil {
			return value.NumberValue(r.NowMS()), nil
		}
		return value.NumberValue(float64(time.Now().UnixMicro()) / 1000), nil
	})
	deprecated := func(name string) {
		if r.Deprecated != nil && r.mute == 0 {
			r.Deprecated(name)
		}
	}
	r.v8iso.OnBreakIterator = func() { deprecated("IntlV8BreakIterator") }
	r.v8iso.OnSharedMemory = func() {
		if r.OnSharing != nil && r.mute == 0 && r.shares == nil {
			r.OnSharing(false)
		}
	}
	r.v8iso.RegisterHostFunc("__deprecated", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) > 0 {
			deprecated(a[0].ToString())
		}
		return value.Value{}, nil
	})
	r.v8iso.RegisterHostFunc("__warning", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) < 3 || r.Warned == nil || r.mute > 0 {
			return value.Value{}, nil
		}
		w := Warning{Kind: a[0].ToString(), Text: a[1].ToString(), MS: a[2].ToNumber()}
		if len(a) > 3 {
			if a[3].Kind() != value.KindFunction {
				return value.Value{}, nil
			}
			var ok bool
			if w.At, ok = r.v8iso.PlaceOf(a[3].Fn()); !ok {
				return value.Value{}, nil // a function of the browser
			}
		}
		r.Warned(w)
		return value.Value{}, nil
	})
	r.v8iso.RegisterHostFunc("__console", func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if r.mute > 0 {
			return value.Value{}, nil
		}
		text := func(i int) (string, bool) {
			if i >= len(a) || a[i].IsNullish() {
				return "", false
			}
			return a[i].ToString(), true
		}
		level, ok := text(0)
		if !ok {
			level = "log"
		}
		msg, _ := text(1)
		log, ok := text(2)
		if !ok {
			log = msg
		}
		kind, ok := text(3)
		if !ok {
			if r.Notice != nil {
				r.Notice(level, msg)
			} else {
				r.console(level, msg, log)
			}
			return value.Value{}, nil
		}
		var args []value.Value
		if len(a) > 4 && a[4].Kind() == value.KindArray {
			args = append(args, a[4].Arr().Elements...)
		}
		switch kind {
		case "exception":
			if len(args) > 0 {
				r.sayError(r.v8iso.Caught(args[0]), nil)
			}
		case "rejection":
			if len(args) > 1 {
				var p *value.JSPromise
				if args[1].Kind() == value.KindObject {
					p = args[1].Obj().PromiseData()
				}
				e := *v8.Rejection(p)
				e.Val = args[0]
				r.sayError(&e, p)
			}
		default:
			name, _ := text(5)
			r.say(&Message{Type: kind, Args: args, Text: log, Frames: r.framesFor(kind), Led: r.v8iso.LedHere(), Console: name})
			if kind == "clear" {
				return value.Value{}, nil
			}
		}
		r.console(level, msg, log)
		if kind == "assert" {
			return value.Value{}, r.v8iso.Asserted(ctx)
		}
		return value.Value{}, nil
	})
}

// sayError tells of err, which nothing has caught; p is set for a rejection.
func (r *Runtime) sayError(err error, p *value.JSPromise) { r.sayFault("Uncaught", err, p) }

// SayRefused tells of an error in the condition of a breakpoint (BreakpointConditionEvaluated).
func (r *Runtime) SayRefused(err error) { r.sayFault("", err, nil) }

func (r *Runtime) sayFault(text string, err error, p *value.JSPromise) {
	if r.mute > 0 {
		return
	}
	m := &Message{Text: text}
	ctx, cancel := r.taskCtx()
	defer cancel()
	m.Whole = r.errorText(ctx, err)
	m.Script, m.Line, m.Column, m.Frames, m.Led = r.v8iso.Fault(err)
	name, _, _ := r.v8iso.Where(err)
	if m.URL = name; m.Script != nil {
		m.URL = r.URLOf(m.Script)
	}
	real, _ := r.v8iso.Thrown(err)
	var je *ignition.JSException
	var se *ast.SyntaxError
	switch {
	case r.muted(name):
		m.Whole, m.Script, m.Line, m.Column, m.Frames, m.Led, m.URL = "Script error.", nil, 0, 0, nil, nil, name
	case errors.As(real, &je):
		m.Args = []value.Value{je.Val}
	case errors.As(err, &se):
		m.Args = []value.Value{r.v8iso.MakeError("SyntaxError", se.Msg)}
	}
	if p != nil {
		m.promise = weak.Make(p)
		m.Text = "Uncaught (in promise)"
		m.Whole = m.Text + strings.TrimPrefix(m.Whole, "Uncaught")
	}
	if len(r.watchers) == 0 {
		m.Frames, m.Led = nil, nil // V8 collects them for somebody who listens
	}
	r.lastFault++
	m.ID = r.lastFault
	r.say(m)
}

// NextFault is a new number for an error that a tool is told of.
func (r *Runtime) NextFault() int { r.lastFault++; return r.lastFault }

// handled tells of a rejection that got a handler late.
func (r *Runtime) handled(p *value.JSPromise) {
	for i, m := range r.said {
		if m.promise.Value() == p {
			r.said = append(r.said[:i:i], r.said[i+1:]...)
			for _, w := range r.watchers {
				w.Revoked(m)
			}
			return
		}
	}
}

// URLOf is the address of the script s, that of the document for one inside it, and ""
// for a text that was run.
func (r *Runtime) URLOf(s *v8.Script) string {
	if s == nil {
		return ""
	}
	if u := s.Magic("sourceURL"); u != "" {
		return u
	}
	return r.AddressOf(s)
}

// AddressOf is where s came from, whatever a comment in it says.
func (r *Runtime) AddressOf(s *v8.Script) string {
	name := cmp.Or(s.From, s.Name)
	if strings.HasPrefix(name, "inline-") || strings.HasPrefix(name, "script#") {
		return r.DocumentURL
	}
	if strings.HasPrefix(name, "data:") {
		return ""
	}
	return name
}

// Do runs fn as a task of the page, with a context for the scripts in it, and what
// waits for the end of a script after it if after is set.
func (r *Runtime) Do(after bool, limit time.Duration, fn func(ctx context.Context)) {
	ctx, cancel := r.taskCtx()
	defer cancel()
	if limit > 0 {
		var end context.CancelFunc
		ctx, end = context.WithTimeout(ctx, limit)
		defer end()
	}
	r.task(func() {
		fn(ctx)
		if after {
			r.microtasks()
		}
	})
}

// NodeValue is n as scripts have it.
func (r *Runtime) NodeValue(ctx context.Context, n *dom.Node) (value.Value, error) {
	if n == nil || r.dom == nil {
		return value.Null(), nil
	}
	return r.internal(ctx, "__wrap", value.Smi(int32(r.dom.ID(n))))
}

// PartValue is the pseudo-element of n with a tag such as ::before, as scripts have it.
func (r *Runtime) PartValue(ctx context.Context, n *dom.Node, tag string) (value.Value, error) {
	if n == nil || r.dom == nil {
		return value.Null(), nil
	}
	return r.internal(ctx, "__part", value.Smi(int32(r.dom.ID(n))), value.FromString(tag))
}

// PartBehind is the element and the tag of v if that is a pseudo-element.
func (r *Runtime) PartBehind(ctx context.Context, v value.Value) (n *dom.Node, tag string) {
	if v.Kind() != value.KindObject || r.dom == nil {
		return nil, ""
	}
	s, err := r.internal(ctx, "__partOf", v)
	if err != nil || s.Kind() != value.KindString {
		return nil, ""
	}
	id, tag, _ := strings.Cut(s.Str(), " ")
	if nr, err := strconv.Atoi(id); err == nil {
		return r.dom.Node(nr), tag
	}
	return nil, ""
}

// MotionValue is the Animation with an id of the host's, as scripts have it.
func (r *Runtime) MotionValue(ctx context.Context, id int) (value.Value, error) {
	return r.internal(ctx, "__motionObject", value.Smi(int32(id)))
}

// DatabaseRow is a record of indexedDB as scripts have it: key, primary key and value.
func (r *Runtime) DatabaseRow(ctx context.Context, key, primary, val string) (row [3]value.Value, err error) {
	l, err := r.internal(ctx, "__idbRow", goToV8Value(r.v8iso, key), goToV8Value(r.v8iso, primary), goToV8Value(r.v8iso, val))
	if err != nil {
		return row, err
	}
	for i, name := range []string{"key", "primary", "value"} {
		row[i], _ = l.Obj().Get(name)
	}
	return row, nil
}

// NodeOf is the node that v is, or nil.
func NodeOf(v value.Value) *dom.Node {
	if v.Kind() != value.KindObject || v.Obj() == nil {
		return nil
	}
	n, _ := v.Obj().Data.(*dom.Node)
	return n
}

// NodeName is n's nodeName, but an element's as it is written.
func NodeName(n *dom.Node) (name string, doctype bool) {
	switch nodeType(n) {
	case 1, 7:
		return n.Tag, false
	case 3:
		return "#text", false
	case 4:
		return "#cdata-section", false
	case 8:
		return "#comment", false
	case 9:
		return "#document", false
	case 10:
		return n.Tag, true
	}
	return "#document-fragment", false
}

// Told are the messages that there are, for when r is gone: without the objects in them.
func (r *Runtime) Told() []*Message {
	l := make([]*Message, 0, len(r.said))
	for _, m := range r.said {
		t := &Message{Type: m.Type, Time: m.Time, Console: m.Console, Page: r.DocumentURL, Frames: m.Frames, Script: m.Script, Text: m.Text, ID: m.ID, Whole: m.Whole, URL: m.URL, Line: m.Line, Column: m.Column}
		if t.Type != "" {
			t.Args = []value.Value{value.FromString(m.Text)}
		}
		l = append(l, t)
	}
	return l
}

// NodeBehind is the node that v is, or that of a frame's page that it stands for, or nil.
func (r *Runtime) NodeBehind(v value.Value) (n *dom.Node) {
	if n = NodeOf(v); n == nil && r.dom != nil && v8.IsFar(v) {
		r.Do(false, 0, func(ctx context.Context) { n = r.dom.behind(ctx, v) })
	}
	return n
}

// Blob is what the Blob v holds, and its name: the given one if it had none before. A v
// that is no Blob gives false.
func (r *Runtime) Blob(v value.Value, given string) (name, kind string, b []byte, ok bool) {
	r.Do(false, 0, func(ctx context.Context) {
		of, err := r.internal(ctx, "__blobOf", v, value.FromString(given))
		if err != nil || of.Kind() != value.KindString {
			return
		}
		if l := strings.SplitN(of.Str(), "\n", 3); len(l) == 3 {
			name, kind = l[0], l[1]
			b, err = base64.StdEncoding.DecodeString(l[2])
			ok = err == nil
		}
	})
	return name, kind, b, ok
}

// FilePath is where the file that v is was chosen, "" if that isn't known. A v that is no
// File gives false.
func (r *Runtime) FilePath(v value.Value) (path string, ok bool) {
	r.Do(false, 0, func(ctx context.Context) {
		if at, err := r.internal(ctx, "__filePath", v); err == nil && at.Kind() == value.KindString {
			path, ok = at.Str(), true
		}
	})
	return path, ok
}
