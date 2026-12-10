package gofar

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/dop251/goja"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Page scripts run with goja (github.com/dop251/goja, pure Go, ES5.1 and
// most of ES2015+) against the parsed page, before it is laid out: what a
// script writes into the DOM is what the blocks show. The DOM is a small
// one over golang.org/x/net/html's nodes: finding (getElementById,
// querySelector(All) with tag, #id, .class and descendant selectors),
// reading and changing text, HTML, attributes, classes and the tree,
// document.write, title, location, console, timers and the load events.
//
// Not there yet: layout (sizes, offsets, getComputedStyle), events after
// the load (a click runs nothing), fetch and XMLHttpRequest, ES modules,
// and anything kept between visits.
const (
	// ScriptBudget is how long a page's scripts may run in all, timers
	// included. A script still running then is stopped.
	ScriptBudget = 3 * time.Second
	// maxScriptBytes is the largest script a page may load.
	maxScriptBytes = 4 << 20
	// maxTimerRuns is how many timer callbacks a page may run.
	maxTimerRuns = 500
)

// ScriptLog is what a page's scripts did.
type ScriptLog struct {
	Ran     int      // scripts run
	Errors  []string // a line per script that threw or could not load
	Console []string // console.log and friends
	Took    time.Duration
}

// runScripts runs the <script>s of the page at root (base: the page's
// target, for relative srcs) in document order, then DOMContentLoaded,
// load and the timers they set.
func runScripts(ctx context.Context, root *html.Node, base string, load func(ctx context.Context, src string) ([]byte, error)) *ScriptLog {
	var scripts []*html.Node
	walkNodes(root, func(n *html.Node) bool {
		if n.Type == html.ElementNode && n.DataAtom == atom.Script && isClassicScript(n) {
			scripts = append(scripts, n)
		}
		return true
	})
	if len(scripts) == 0 {
		return nil
	}
	start := time.Now()
	log := &ScriptLog{}
	vm := goja.New()
	d := &dom{vm: vm, root: root, base: base, log: log, objs: map[*html.Node]*goja.Object{}}
	d.install()

	budget := time.AfterFunc(ScriptBudget, func() { vm.Interrupt("gofar: scripts ran out of time") })
	defer budget.Stop()
	stop := context.AfterFunc(ctx, func() { vm.Interrupt(ctx.Err()) })
	defer stop()

	spent := false
	for _, s := range scripts {
		if s.Parent == nil { // removed by an earlier script
			continue
		}
		name, src := "inline", textOf(s)
		if ref := attr(s, "src"); ref != "" {
			name = ref
			code, err := load(ctx, ref)
			switch {
			case err != nil:
				log.Errors = append(log.Errors, fmt.Sprintf("%s: %v", ref, err))
				continue
			case len(code) > maxScriptBytes:
				log.Errors = append(log.Errors, fmt.Sprintf("%s: %d bytes, more than %d", ref, len(code), maxScriptBytes))
				continue
			}
			src = string(code)
		}
		d.current = s
		if !d.run(name, src) {
			spent = true
			break
		}
	}
	d.current = nil
	if !spent && d.fire(d.document, "DOMContentLoaded") && d.fire(d.window, "load") {
		d.runTimers()
	}
	log.Took = time.Since(start)
	return log
}

// isClassicScript is a script GoFar runs: JavaScript, not a module (goja
// has no imports), JSON or a template.
func isClassicScript(n *html.Node) bool {
	switch strings.ToLower(strings.TrimSpace(attr(n, "type"))) {
	case "", "text/javascript", "application/javascript", "text/ecmascript", "application/ecmascript":
		return true
	}
	return false
}

// dom is the page's DOM in one goja runtime.
type dom struct {
	vm       *goja.Runtime
	root     *html.Node
	base     string
	log      *ScriptLog
	objs     map[*html.Node]*goja.Object
	current  *html.Node // the script running (document.write writes after it)
	document *goja.Object
	window   *goja.Object
	timers   []timer
	timerSeq int
	listen   map[*goja.Object]map[string][]goja.Callable
}

type timer struct {
	id, seq  int
	at       time.Duration
	fn       goja.Callable
	args     []goja.Value
	interval time.Duration // 0: once
}

// run runs one script; false when the budget is spent or ctx ended.
func (d *dom) run(name, src string) (more bool) {
	_, err := d.vm.RunScript(name, src)
	d.log.Ran++
	if err == nil {
		return true
	}
	var ie *goja.InterruptedError
	if errors.As(err, &ie) {
		d.log.Errors = append(d.log.Errors, fmt.Sprintf("%s: %v", name, ie.Value()))
		return false
	}
	d.log.Errors = append(d.log.Errors, fmt.Sprintf("%s: %v", name, firstLine(err.Error())))
	return true
}

// call calls fn; false when the budget is spent.
func (d *dom) call(fn goja.Callable, this goja.Value, args ...goja.Value) bool {
	_, err := fn(this, args...)
	if err == nil {
		return true
	}
	var ie *goja.InterruptedError
	if errors.As(err, &ie) {
		d.log.Errors = append(d.log.Errors, fmt.Sprintf("callback: %v", ie.Value()))
		return false
	}
	d.log.Errors = append(d.log.Errors, "callback: "+firstLine(err.Error()))
	return true
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}

func (d *dom) install() {
	vm := d.vm
	d.listen = map[*goja.Object]map[string][]goja.Callable{}
	d.window = vm.GlobalObject()
	w := d.window
	_ = w.Set("window", w)
	_ = w.Set("self", w)
	_ = w.Set("globalThis", w)
	d.document = vm.NewObject()
	_ = w.Set("document", d.document)
	d.events(w)
	d.events(d.document)

	// console
	con := vm.NewObject()
	for _, lvl := range []string{"log", "info", "warn", "error", "debug"} {
		lvl := lvl
		_ = con.Set(lvl, func(c goja.FunctionCall) goja.Value {
			parts := make([]string, len(c.Arguments))
			for i, a := range c.Arguments {
				parts[i] = a.String()
			}
			line := strings.Join(parts, " ")
			if lvl != "log" && lvl != "info" {
				line = lvl + ": " + line
			}
			if len(d.log.Console) < 1000 {
				d.log.Console = append(d.log.Console, line)
			}
			return goja.Undefined()
		})
	}
	_ = w.Set("console", con)

	// timers: they run after the load, in the order they are due
	addTimer := func(c goja.FunctionCall, repeat bool) goja.Value {
		fn, ok := goja.AssertFunction(c.Argument(0))
		if !ok {
			return vm.ToValue(0)
		}
		ms := c.Argument(1).ToInteger()
		d.timerSeq++
		t := timer{id: d.timerSeq, seq: d.timerSeq, at: time.Duration(max(0, ms)) * time.Millisecond, fn: fn}
		if len(c.Arguments) > 2 {
			t.args = c.Arguments[2:]
		}
		if repeat {
			t.interval = max(time.Millisecond, t.at)
		}
		d.timers = append(d.timers, t)
		return vm.ToValue(t.id)
	}
	clearTimer := func(c goja.FunctionCall) goja.Value {
		id := int(c.Argument(0).ToInteger())
		for i, t := range d.timers {
			if t.id == id {
				d.timers = append(d.timers[:i], d.timers[i+1:]...)
				break
			}
		}
		return goja.Undefined()
	}
	_ = w.Set("setTimeout", func(c goja.FunctionCall) goja.Value { return addTimer(c, false) })
	_ = w.Set("setInterval", func(c goja.FunctionCall) goja.Value { return addTimer(c, true) })
	_ = w.Set("requestAnimationFrame", func(c goja.FunctionCall) goja.Value {
		return addTimer(goja.FunctionCall{Arguments: []goja.Value{c.Argument(0), vm.ToValue(16)}}, false)
	})
	_ = w.Set("queueMicrotask", func(c goja.FunctionCall) goja.Value {
		return addTimer(goja.FunctionCall{Arguments: []goja.Value{c.Argument(0), vm.ToValue(0)}}, false)
	})
	_ = w.Set("clearTimeout", clearTimer)
	_ = w.Set("clearInterval", clearTimer)
	_ = w.Set("cancelAnimationFrame", clearTimer)

	// atob, btoa: base64 of "binary strings" (one byte a character)
	_ = w.Set("atob", func(c goja.FunctionCall) goja.Value {
		s := strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r' {
				return -1
			}
			return r
		}, c.Argument(0).String())
		b, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "="))
		if err != nil {
			panic(vm.NewTypeError("atob: not base64"))
		}
		r := make([]rune, len(b))
		for i, x := range b {
			r[i] = rune(x)
		}
		return vm.ToValue(string(r))
	})
	_ = w.Set("btoa", func(c goja.FunctionCall) goja.Value {
		s := c.Argument(0).String()
		b := make([]byte, 0, len(s))
		for _, r := range s {
			if r > 0xff {
				panic(vm.NewTypeError("btoa: a character outside Latin-1"))
			}
			b = append(b, byte(r))
		}
		return vm.ToValue(base64.StdEncoding.EncodeToString(b))
	})

	// location, navigator, storage (for this visit only)
	loc := vm.NewObject()
	u, _ := url.Parse(d.base)
	if u == nil {
		u = &url.URL{Path: d.base}
	}
	_ = loc.Set("href", d.base)
	_ = loc.Set("protocol", u.Scheme+":")
	_ = loc.Set("host", u.Host)
	_ = loc.Set("hostname", u.Hostname())
	_ = loc.Set("pathname", u.Path)
	_ = loc.Set("search", queryPart(u))
	_ = loc.Set("hash", fragPart(u))
	_ = loc.Set("origin", u.Scheme+"://"+u.Host)
	_ = loc.Set("toString", func(goja.FunctionCall) goja.Value { return vm.ToValue(d.base) })
	_ = w.Set("location", loc)
	_ = d.document.Set("location", loc)
	nav := vm.NewObject()
	_ = nav.Set("userAgent", "GoFar/0.2 (godeep; goja)")
	_ = nav.Set("language", "en-US")
	_ = nav.Set("languages", vm.NewArray("en-US", "en"))
	_ = nav.Set("onLine", true)
	_ = w.Set("navigator", nav)
	_ = w.Set("localStorage", d.storage())
	_ = w.Set("sessionStorage", d.storage())
	_ = w.Set("innerWidth", 1280)
	_ = w.Set("innerHeight", 800)
	_ = w.Set("devicePixelRatio", 1)
	_ = w.Set("matchMedia", func(c goja.FunctionCall) goja.Value {
		m := vm.NewObject()
		_ = m.Set("matches", false)
		_ = m.Set("media", c.Argument(0).String())
		_ = m.Set("addListener", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
		_ = m.Set("addEventListener", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
		return m
	})
	_ = w.Set("getComputedStyle", func(c goja.FunctionCall) goja.Value {
		return d.style(d.node(c.Argument(0)))
	})

	// document
	doc := d.document
	find := func(sel string) *html.Node {
		var found *html.Node
		walkNodes(d.root, func(n *html.Node) bool {
			if found == nil && n.Type == html.ElementNode && matches(n, sel) {
				found = n
			}
			return found == nil
		})
		return found
	}
	_ = doc.Set("getElementById", func(c goja.FunctionCall) goja.Value {
		id := c.Argument(0).String()
		var found *html.Node
		walkNodes(d.root, func(n *html.Node) bool {
			if found == nil && n.Type == html.ElementNode && attr(n, "id") == id {
				found = n
			}
			return found == nil
		})
		return d.wrap(found)
	})
	d.queries(doc, func() *html.Node { return d.root })
	_ = doc.Set("createElement", func(c goja.FunctionCall) goja.Value {
		tag := strings.ToLower(c.Argument(0).String())
		return d.wrap(&html.Node{Type: html.ElementNode, Data: tag, DataAtom: atom.Lookup([]byte(tag))})
	})
	_ = doc.Set("createElementNS", func(c goja.FunctionCall) goja.Value {
		tag := strings.ToLower(c.Argument(1).String())
		return d.wrap(&html.Node{Type: html.ElementNode, Data: tag, DataAtom: atom.Lookup([]byte(tag))})
	})
	_ = doc.Set("createTextNode", func(c goja.FunctionCall) goja.Value {
		return d.wrap(&html.Node{Type: html.TextNode, Data: c.Argument(0).String()})
	})
	_ = doc.Set("createDocumentFragment", func(goja.FunctionCall) goja.Value {
		return d.wrap(&html.Node{Type: html.DocumentNode})
	})
	_ = doc.Set("createComment", func(c goja.FunctionCall) goja.Value {
		return d.wrap(&html.Node{Type: html.CommentNode, Data: c.Argument(0).String()})
	})
	write := func(c goja.FunctionCall) goja.Value {
		var sb strings.Builder
		for _, a := range c.Arguments {
			sb.WriteString(a.String())
		}
		d.write(sb.String())
		return goja.Undefined()
	}
	_ = doc.Set("write", write)
	_ = doc.Set("writeln", func(c goja.FunctionCall) goja.Value {
		c.Arguments = append(c.Arguments, vm.ToValue("\n"))
		return write(c)
	})
	_ = doc.Set("readyState", "loading")
	_ = doc.Set("cookie", "")
	_ = doc.DefineAccessorProperty("documentElement", d.getter(func() goja.Value { return d.wrap(find("html")) }), nil, goja.FLAG_TRUE, goja.FLAG_TRUE)
	_ = doc.DefineAccessorProperty("head", d.getter(func() goja.Value { return d.wrap(find("head")) }), nil, goja.FLAG_TRUE, goja.FLAG_TRUE)
	_ = doc.DefineAccessorProperty("body", d.getter(func() goja.Value { return d.wrap(find("body")) }), nil, goja.FLAG_TRUE, goja.FLAG_TRUE)
	_ = doc.DefineAccessorProperty("currentScript", d.getter(func() goja.Value { return d.wrap(d.current) }), nil, goja.FLAG_TRUE, goja.FLAG_TRUE)
	_ = doc.DefineAccessorProperty("title",
		d.getter(func() goja.Value {
			if t := find("title"); t != nil {
				return d.vm.ToValue(strings.TrimSpace(textOf(t)))
			}
			return d.vm.ToValue("")
		}),
		d.setter(func(v goja.Value) {
			t := find("title")
			if t == nil {
				head := find("head")
				if head == nil {
					return
				}
				t = &html.Node{Type: html.ElementNode, Data: "title", DataAtom: atom.Title}
				head.AppendChild(t)
			}
			setText(t, v.String())
		}), goja.FLAG_TRUE, goja.FLAG_TRUE)
}

func queryPart(u *url.URL) string {
	if u.RawQuery == "" {
		return ""
	}
	return "?" + u.RawQuery
}

func fragPart(u *url.URL) string {
	if u.Fragment == "" {
		return ""
	}
	return "#" + u.Fragment
}

func (d *dom) getter(fn func() goja.Value) goja.Value {
	return d.vm.ToValue(func(goja.FunctionCall) goja.Value { return fn() })
}

func (d *dom) setter(fn func(goja.Value)) goja.Value {
	return d.vm.ToValue(func(c goja.FunctionCall) goja.Value { fn(c.Argument(0)); return goja.Undefined() })
}

// storage is a localStorage for this visit.
func (d *dom) storage() *goja.Object {
	m := map[string]string{}
	s := d.vm.NewObject()
	_ = s.Set("getItem", func(c goja.FunctionCall) goja.Value {
		if v, ok := m[c.Argument(0).String()]; ok {
			return d.vm.ToValue(v)
		}
		return goja.Null()
	})
	_ = s.Set("setItem", func(c goja.FunctionCall) goja.Value {
		m[c.Argument(0).String()] = c.Argument(1).String()
		return goja.Undefined()
	})
	_ = s.Set("removeItem", func(c goja.FunctionCall) goja.Value {
		delete(m, c.Argument(0).String())
		return goja.Undefined()
	})
	_ = s.Set("clear", func(goja.FunctionCall) goja.Value { clear(m); return goja.Undefined() })
	return s
}

// events gives o addEventListener, removeEventListener and dispatchEvent.
func (d *dom) events(o *goja.Object) {
	_ = o.Set("addEventListener", func(c goja.FunctionCall) goja.Value {
		if fn, ok := goja.AssertFunction(c.Argument(1)); ok {
			if d.listen[o] == nil {
				d.listen[o] = map[string][]goja.Callable{}
			}
			typ := c.Argument(0).String()
			d.listen[o][typ] = append(d.listen[o][typ], fn)
		}
		return goja.Undefined()
	})
	_ = o.Set("removeEventListener", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	_ = o.Set("dispatchEvent", func(c goja.FunctionCall) goja.Value {
		if ev, ok := c.Argument(0).(*goja.Object); ok {
			d.fire(o, ev.Get("type").String())
		}
		return d.vm.ToValue(true)
	})
}

// fire runs o's listeners for typ and its on<typ> handler; false when the
// budget is spent.
func (d *dom) fire(o *goja.Object, typ string) bool {
	if o == d.document && typ == "DOMContentLoaded" {
		_ = d.document.Set("readyState", "interactive")
	}
	if o == d.window && typ == "load" {
		_ = d.document.Set("readyState", "complete")
	}
	ev := d.vm.NewObject()
	_ = ev.Set("type", typ)
	_ = ev.Set("target", o)
	_ = ev.Set("preventDefault", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	_ = ev.Set("stopPropagation", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	fns := append([]goja.Callable(nil), d.listen[o][typ]...)
	if h, ok := goja.AssertFunction(o.Get("on" + strings.ToLower(typ))); ok {
		fns = append(fns, h)
	}
	for _, fn := range fns {
		if !d.call(fn, o, ev) {
			return false
		}
	}
	return true
}

// runTimers runs the timers in the order they fall due, on a clock of
// their own (no waiting): a page's set-up code that waits a tick runs,
// and an interval runs a few times, not forever.
func (d *dom) runTimers() {
	now := time.Duration(0)
	for runs := 0; len(d.timers) > 0 && runs < maxTimerRuns; runs++ {
		sort.SliceStable(d.timers, func(i, j int) bool {
			if d.timers[i].at != d.timers[j].at {
				return d.timers[i].at < d.timers[j].at
			}
			return d.timers[i].seq < d.timers[j].seq
		})
		t := d.timers[0]
		d.timers = d.timers[1:]
		if t.at > 10*time.Second {
			break // far off: not part of the page as it loads
		}
		now = max(now, t.at)
		if t.interval > 0 {
			d.timerSeq++
			d.timers = append(d.timers, timer{id: t.id, seq: d.timerSeq, at: now + t.interval, fn: t.fn, args: t.args, interval: t.interval})
		}
		if !d.call(t.fn, goja.Undefined(), t.args...) {
			return
		}
	}
}

// write is document.write: the HTML goes in after the running script
// (at the end of <body> once the page has loaded).
func (d *dom) write(s string) {
	at := d.current
	parent := (*html.Node)(nil)
	if at != nil {
		parent = at.Parent
	}
	if parent == nil {
		walkNodes(d.root, func(n *html.Node) bool {
			if parent == nil && n.DataAtom == atom.Body {
				parent = n
			}
			return parent == nil
		})
		at = nil
	}
	if parent == nil {
		return
	}
	ctx := parent
	if ctx.Type != html.ElementNode {
		ctx = &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	}
	nodes, err := html.ParseFragment(strings.NewReader(s), ctx)
	if err != nil {
		return
	}
	next := (*html.Node)(nil)
	if at != nil {
		next = at.NextSibling
	}
	for _, n := range nodes {
		parent.InsertBefore(n, next)
	}
	// Written after the last one so far: the next write follows it.
	if len(nodes) > 0 && at != nil {
		d.current = nodes[len(nodes)-1]
	}
}

// node is the html.Node behind a wrapped value, or nil.
func (d *dom) node(v goja.Value) *html.Node {
	o, ok := v.(*goja.Object)
	if !ok {
		return nil
	}
	n, _ := o.Get("__node").Export().(*html.Node)
	return n
}

// wrap is n's JS object, the same one each time (so === works).
func (d *dom) wrap(n *html.Node) goja.Value {
	if n == nil {
		return goja.Null()
	}
	if o, ok := d.objs[n]; ok {
		return o
	}
	vm := d.vm
	o := vm.NewObject()
	d.objs[n] = o
	ro := func(name string, fn func() goja.Value) {
		_ = o.DefineAccessorProperty(name, d.getter(fn), nil, goja.FLAG_TRUE, goja.FLAG_TRUE)
	}
	rw := func(name string, get func() goja.Value, set func(goja.Value)) {
		_ = o.DefineAccessorProperty(name, d.getter(get), d.setter(set), goja.FLAG_TRUE, goja.FLAG_TRUE)
	}
	_ = o.DefineDataProperty("__node", vm.ToValue(n), goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_FALSE)
	ro("nodeType", func() goja.Value { return vm.ToValue(nodeType(n)) })
	ro("nodeName", func() goja.Value { return vm.ToValue(nodeName(n)) })
	ro("tagName", func() goja.Value { return vm.ToValue(nodeName(n)) })
	ro("localName", func() goja.Value { return vm.ToValue(n.Data) })
	ro("parentNode", func() goja.Value { return d.wrap(n.Parent) })
	ro("parentElement", func() goja.Value {
		if n.Parent != nil && n.Parent.Type == html.ElementNode {
			return d.wrap(n.Parent)
		}
		return goja.Null()
	})
	ro("firstChild", func() goja.Value { return d.wrap(n.FirstChild) })
	ro("lastChild", func() goja.Value { return d.wrap(n.LastChild) })
	ro("nextSibling", func() goja.Value { return d.wrap(n.NextSibling) })
	ro("previousSibling", func() goja.Value { return d.wrap(n.PrevSibling) })
	ro("ownerDocument", func() goja.Value { return d.document })
	ro("isConnected", func() goja.Value { return vm.ToValue(connected(n, d.root)) })
	ro("childNodes", func() goja.Value { return d.list(children(n, false)) })
	ro("children", func() goja.Value { return d.list(children(n, true)) })
	ro("firstElementChild", func() goja.Value { return d.wrap(first(children(n, true))) })
	ro("lastElementChild", func() goja.Value {
		c := children(n, true)
		if len(c) == 0 {
			return goja.Null()
		}
		return d.wrap(c[len(c)-1])
	})
	ro("childElementCount", func() goja.Value { return vm.ToValue(len(children(n, true))) })
	ro("nextElementSibling", func() goja.Value { return d.wrap(sibling(n, 1)) })
	ro("previousElementSibling", func() goja.Value { return d.wrap(sibling(n, -1)) })
	rw("textContent", func() goja.Value { return vm.ToValue(textOf(n)) }, func(v goja.Value) { setText(n, v.String()) })
	rw("innerText", func() goja.Value { return vm.ToValue(textOf(n)) }, func(v goja.Value) { setText(n, v.String()) })
	rw("nodeValue", func() goja.Value {
		if n.Type == html.ElementNode {
			return goja.Null()
		}
		return vm.ToValue(n.Data)
	}, func(v goja.Value) {
		if n.Type != html.ElementNode {
			n.Data = v.String()
		}
	})
	rw("data", func() goja.Value { return vm.ToValue(n.Data) }, func(v goja.Value) {
		if n.Type == html.TextNode {
			n.Data = v.String()
		}
	})
	rw("innerHTML", func() goja.Value { return vm.ToValue(innerHTML(n)) }, func(v goja.Value) { setInnerHTML(n, v.String()) })
	ro("outerHTML", func() goja.Value {
		var b bytes.Buffer
		_ = html.Render(&b, n)
		return vm.ToValue(b.String())
	})
	for _, a := range []struct{ prop, attr string }{
		{"id", "id"}, {"className", "class"}, {"href", "href"}, {"src", "src"}, {"alt", "alt"},
		{"title", "title"}, {"name", "name"}, {"type", "type"}, {"value", "value"}, {"lang", "lang"},
		{"rel", "rel"}, {"htmlFor", "for"}, {"width", "width"}, {"height", "height"},
	} {
		a := a
		rw(a.prop, func() goja.Value { return vm.ToValue(attr(n, a.attr)) }, func(v goja.Value) { setAttr(n, a.attr, v.String()) })
	}
	rw("hidden", func() goja.Value { return vm.ToValue(hasAttr(n, "hidden")) }, func(v goja.Value) {
		if v.ToBoolean() {
			setAttr(n, "hidden", "")
		} else {
			removeAttr(n, "hidden")
		}
	})
	_ = o.Set("getAttribute", func(c goja.FunctionCall) goja.Value {
		k := strings.ToLower(c.Argument(0).String())
		if !hasAttr(n, k) {
			return goja.Null()
		}
		return vm.ToValue(attr(n, k))
	})
	_ = o.Set("setAttribute", func(c goja.FunctionCall) goja.Value {
		setAttr(n, strings.ToLower(c.Argument(0).String()), c.Argument(1).String())
		return goja.Undefined()
	})
	_ = o.Set("removeAttribute", func(c goja.FunctionCall) goja.Value {
		removeAttr(n, strings.ToLower(c.Argument(0).String()))
		return goja.Undefined()
	})
	_ = o.Set("hasAttribute", func(c goja.FunctionCall) goja.Value {
		return vm.ToValue(hasAttr(n, strings.ToLower(c.Argument(0).String())))
	})
	_ = o.Set("appendChild", func(c goja.FunctionCall) goja.Value {
		d.insert(n, d.node(c.Argument(0)), nil)
		return c.Argument(0)
	})
	_ = o.Set("append", func(c goja.FunctionCall) goja.Value {
		for _, a := range c.Arguments {
			d.insert(n, d.nodeOrText(a), nil)
		}
		return goja.Undefined()
	})
	_ = o.Set("prepend", func(c goja.FunctionCall) goja.Value {
		at := n.FirstChild
		for _, a := range c.Arguments {
			d.insert(n, d.nodeOrText(a), at)
		}
		return goja.Undefined()
	})
	_ = o.Set("insertBefore", func(c goja.FunctionCall) goja.Value {
		d.insert(n, d.node(c.Argument(0)), d.node(c.Argument(1)))
		return c.Argument(0)
	})
	_ = o.Set("removeChild", func(c goja.FunctionCall) goja.Value {
		if ch := d.node(c.Argument(0)); ch != nil && ch.Parent == n {
			n.RemoveChild(ch)
		}
		return c.Argument(0)
	})
	_ = o.Set("replaceChild", func(c goja.FunctionCall) goja.Value {
		nw, old := d.node(c.Argument(0)), d.node(c.Argument(1))
		if old != nil && old.Parent == n {
			d.insert(n, nw, old)
			n.RemoveChild(old)
		}
		return c.Argument(1)
	})
	_ = o.Set("remove", func(goja.FunctionCall) goja.Value {
		if n.Parent != nil {
			n.Parent.RemoveChild(n)
		}
		return goja.Undefined()
	})
	_ = o.Set("replaceWith", func(c goja.FunctionCall) goja.Value {
		if p := n.Parent; p != nil {
			for _, a := range c.Arguments {
				d.insert(p, d.nodeOrText(a), n)
			}
			p.RemoveChild(n)
		}
		return goja.Undefined()
	})
	_ = o.Set("insertAdjacentHTML", func(c goja.FunctionCall) goja.Value {
		insertAdjacent(n, strings.ToLower(c.Argument(0).String()), c.Argument(1).String())
		return goja.Undefined()
	})
	_ = o.Set("cloneNode", func(c goja.FunctionCall) goja.Value {
		return d.wrap(cloneNode(n, c.Argument(0).ToBoolean()))
	})
	_ = o.Set("contains", func(c goja.FunctionCall) goja.Value {
		other := d.node(c.Argument(0))
		for x := other; x != nil; x = x.Parent {
			if x == n {
				return vm.ToValue(true)
			}
		}
		return vm.ToValue(false)
	})
	_ = o.Set("hasChildNodes", func(goja.FunctionCall) goja.Value { return vm.ToValue(n.FirstChild != nil) })
	_ = o.Set("matches", func(c goja.FunctionCall) goja.Value { return vm.ToValue(matches(n, c.Argument(0).String())) })
	_ = o.Set("closest", func(c goja.FunctionCall) goja.Value {
		sel := c.Argument(0).String()
		for x := n; x != nil; x = x.Parent {
			if x.Type == html.ElementNode && matches(x, sel) {
				return d.wrap(x)
			}
		}
		return goja.Null()
	})
	_ = o.Set("getBoundingClientRect", func(goja.FunctionCall) goja.Value {
		r := vm.NewObject()
		for _, k := range []string{"x", "y", "top", "left", "right", "bottom", "width", "height"} {
			_ = r.Set(k, 0)
		}
		return r
	})
	for _, k := range []string{"focus", "blur", "click", "scrollIntoView"} {
		_ = o.Set(k, func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	}
	d.queries(o, func() *html.Node { return n })
	d.events(o)
	ro("classList", func() goja.Value { return d.classList(n) })
	ro("style", func() goja.Value { return d.style(n) })
	ro("dataset", func() goja.Value {
		ds := vm.NewObject()
		for _, a := range n.Attr {
			if k, ok := strings.CutPrefix(a.Key, "data-"); ok {
				_ = ds.Set(camel(k), a.Val)
			}
		}
		return ds
	})
	return o
}

// nodeOrText is a wrapped node, or a text node of a string argument.
func (d *dom) nodeOrText(v goja.Value) *html.Node {
	if n := d.node(v); n != nil {
		return n
	}
	return &html.Node{Type: html.TextNode, Data: v.String()}
}

// insert puts c into parent before next (nil: at the end), taking it out
// of where it was; a fragment gives its children.
func (d *dom) insert(parent, c, next *html.Node) {
	if parent == nil || c == nil || c == parent {
		return
	}
	for x := parent; x != nil; x = x.Parent {
		if x == c {
			return // a node can't go inside itself
		}
	}
	if next != nil && next.Parent != parent {
		next = nil
	}
	if c.Type == html.DocumentNode { // a fragment
		for ch := c.FirstChild; ch != nil; {
			nx := ch.NextSibling
			c.RemoveChild(ch)
			parent.InsertBefore(ch, next)
			ch = nx
		}
		return
	}
	if c.Parent != nil {
		c.Parent.RemoveChild(c)
	}
	parent.InsertBefore(c, next)
}

func (d *dom) queries(o *goja.Object, scope func() *html.Node) {
	all := func(sel string, one bool) []*html.Node {
		var out []*html.Node
		root := scope()
		walkNodes(root, func(n *html.Node) bool {
			if n != root && n.Type == html.ElementNode && matches(n, sel) {
				out = append(out, n)
			}
			return !one || len(out) == 0
		})
		return out
	}
	_ = o.Set("querySelector", func(c goja.FunctionCall) goja.Value {
		return d.wrap(first(all(c.Argument(0).String(), true)))
	})
	_ = o.Set("querySelectorAll", func(c goja.FunctionCall) goja.Value {
		return d.list(all(c.Argument(0).String(), false))
	})
	_ = o.Set("getElementsByTagName", func(c goja.FunctionCall) goja.Value {
		return d.list(all(strings.ToLower(c.Argument(0).String()), false))
	})
	_ = o.Set("getElementsByClassName", func(c goja.FunctionCall) goja.Value {
		sel := ""
		for _, k := range strings.Fields(c.Argument(0).String()) {
			sel += "." + k
		}
		return d.list(all(sel, false))
	})
}

// list is a NodeList: an array (with item and forEach, as arrays have).
func (d *dom) list(ns []*html.Node) goja.Value {
	items := make([]any, len(ns))
	for i, n := range ns {
		items[i] = d.wrap(n)
	}
	a := d.vm.NewArray(items...)
	_ = a.Set("item", func(c goja.FunctionCall) goja.Value {
		i := int(c.Argument(0).ToInteger())
		if i < 0 || i >= len(ns) {
			return goja.Null()
		}
		return d.wrap(ns[i])
	})
	return a
}

func (d *dom) classList(n *html.Node) goja.Value {
	vm := d.vm
	cl := vm.NewObject()
	classes := func() []string { return strings.Fields(attr(n, "class")) }
	has := func(k string) bool {
		for _, c := range classes() {
			if c == k {
				return true
			}
		}
		return false
	}
	set := func(cs []string) { setAttr(n, "class", strings.Join(cs, " ")) }
	add := func(k string) {
		if !has(k) {
			set(append(classes(), k))
		}
	}
	remove := func(k string) {
		var out []string
		for _, c := range classes() {
			if c != k {
				out = append(out, c)
			}
		}
		set(out)
	}
	_ = cl.Set("add", func(c goja.FunctionCall) goja.Value {
		for _, a := range c.Arguments {
			add(a.String())
		}
		return goja.Undefined()
	})
	_ = cl.Set("remove", func(c goja.FunctionCall) goja.Value {
		for _, a := range c.Arguments {
			remove(a.String())
		}
		return goja.Undefined()
	})
	_ = cl.Set("contains", func(c goja.FunctionCall) goja.Value { return vm.ToValue(has(c.Argument(0).String())) })
	_ = cl.Set("toggle", func(c goja.FunctionCall) goja.Value {
		k := c.Argument(0).String()
		on := !has(k)
		if len(c.Arguments) > 1 {
			on = c.Argument(1).ToBoolean()
		}
		if on {
			add(k)
		} else {
			remove(k)
		}
		return vm.ToValue(on)
	})
	_ = cl.DefineAccessorProperty("length", d.getter(func() goja.Value { return vm.ToValue(len(classes())) }), nil, goja.FLAG_TRUE, goja.FLAG_TRUE)
	return cl
}

// style reads and writes the style attribute, one property at a time
// (camelCase or with dashes). display: none hides the element.
func (d *dom) style(n *html.Node) goja.Value {
	if n == nil {
		return d.vm.NewObject()
	}
	vm := d.vm
	props := func() ([]string, map[string]string) {
		var keys []string
		m := map[string]string{}
		for _, decl := range strings.Split(attr(n, "style"), ";") {
			k, v, ok := strings.Cut(decl, ":")
			if !ok {
				continue
			}
			k = strings.TrimSpace(strings.ToLower(k))
			if _, dup := m[k]; !dup {
				keys = append(keys, k)
			}
			m[k] = strings.TrimSpace(v)
		}
		return keys, m
	}
	put := func(k, v string) {
		keys, m := props()
		if _, ok := m[k]; !ok {
			keys = append(keys, k)
		}
		m[k] = v
		var parts []string
		for _, k := range keys {
			if m[k] != "" {
				parts = append(parts, k+": "+m[k])
			}
		}
		setAttr(n, "style", strings.Join(parts, "; "))
	}
	s := vm.NewObject()
	for _, k := range []string{"display", "visibility", "color", "background", "backgroundColor", "width", "height",
		"margin", "padding", "fontSize", "fontWeight", "opacity", "position", "top", "left", "transform", "border"} {
		css := dashed(k)
		_ = s.DefineAccessorProperty(k,
			d.getter(func() goja.Value { _, m := props(); return vm.ToValue(m[css]) }),
			d.setter(func(v goja.Value) { put(css, v.String()) }), goja.FLAG_TRUE, goja.FLAG_TRUE)
	}
	_ = s.Set("setProperty", func(c goja.FunctionCall) goja.Value {
		put(strings.ToLower(c.Argument(0).String()), c.Argument(1).String())
		return goja.Undefined()
	})
	_ = s.Set("getPropertyValue", func(c goja.FunctionCall) goja.Value {
		_, m := props()
		return vm.ToValue(m[strings.ToLower(c.Argument(0).String())])
	})
	_ = s.Set("removeProperty", func(c goja.FunctionCall) goja.Value {
		put(strings.ToLower(c.Argument(0).String()), "")
		return goja.Undefined()
	})
	_ = s.DefineAccessorProperty("cssText",
		d.getter(func() goja.Value { return vm.ToValue(attr(n, "style")) }),
		d.setter(func(v goja.Value) { setAttr(n, "style", v.String()) }), goja.FLAG_TRUE, goja.FLAG_TRUE)
	return s
}

func dashed(camelCase string) string {
	var sb strings.Builder
	for _, r := range camelCase {
		if r >= 'A' && r <= 'Z' {
			sb.WriteByte('-')
			r += 'a' - 'A'
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

func camel(dashedName string) string {
	parts := strings.Split(dashedName, "-")
	for i := 1; i < len(parts); i++ {
		if parts[i] != "" {
			parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
		}
	}
	return strings.Join(parts, "")
}

// ---- html.Node helpers

// walkNodes visits n and its descendants in document order while fn
// returns true.
func walkNodes(n *html.Node, fn func(*html.Node) bool) bool {
	if n == nil {
		return true
	}
	if !fn(n) {
		return false
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if !walkNodes(c, fn) {
			return false
		}
	}
	return true
}

func textOf(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var sb strings.Builder
	walkNodes(n, func(x *html.Node) bool {
		if x.Type == html.TextNode {
			sb.WriteString(x.Data)
		}
		return true
	})
	return sb.String()
}

func setText(n *html.Node, s string) {
	if n.Type == html.TextNode {
		n.Data = s
		return
	}
	for c := n.FirstChild; c != nil; c = n.FirstChild {
		n.RemoveChild(c)
	}
	if s != "" {
		n.AppendChild(&html.Node{Type: html.TextNode, Data: s})
	}
}

func innerHTML(n *html.Node) string {
	var b bytes.Buffer
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		_ = html.Render(&b, c)
	}
	return b.String()
}

func fragment(ctx *html.Node, s string) []*html.Node {
	if ctx.Type != html.ElementNode {
		ctx = &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	}
	nodes, err := html.ParseFragment(strings.NewReader(s), ctx)
	if err != nil {
		return nil
	}
	return nodes
}

func setInnerHTML(n *html.Node, s string) {
	for c := n.FirstChild; c != nil; c = n.FirstChild {
		n.RemoveChild(c)
	}
	for _, c := range fragment(n, s) {
		n.AppendChild(c)
	}
}

func insertAdjacent(n *html.Node, where, s string) {
	switch where {
	case "beforebegin", "afterend":
		p := n.Parent
		if p == nil {
			return
		}
		next := n
		if where == "afterend" {
			next = n.NextSibling
		}
		for _, c := range fragment(p, s) {
			p.InsertBefore(c, next)
		}
	case "afterbegin":
		first := n.FirstChild
		for _, c := range fragment(n, s) {
			n.InsertBefore(c, first)
		}
	default: // beforeend
		for _, c := range fragment(n, s) {
			n.AppendChild(c)
		}
	}
}

func cloneNode(n *html.Node, deep bool) *html.Node {
	c := &html.Node{Type: n.Type, Data: n.Data, DataAtom: n.DataAtom, Namespace: n.Namespace,
		Attr: append([]html.Attribute(nil), n.Attr...)}
	if deep {
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			c.AppendChild(cloneNode(ch, true))
		}
	}
	return c
}

func children(n *html.Node, elementsOnly bool) []*html.Node {
	var out []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if !elementsOnly || c.Type == html.ElementNode {
			out = append(out, c)
		}
	}
	return out
}

func first(ns []*html.Node) *html.Node {
	if len(ns) == 0 {
		return nil
	}
	return ns[0]
}

func sibling(n *html.Node, dir int) *html.Node {
	for {
		if dir > 0 {
			n = n.NextSibling
		} else {
			n = n.PrevSibling
		}
		if n == nil || n.Type == html.ElementNode {
			return n
		}
	}
}

func connected(n, root *html.Node) bool {
	for x := n; x != nil; x = x.Parent {
		if x == root {
			return true
		}
	}
	return false
}

func nodeType(n *html.Node) int {
	switch n.Type {
	case html.ElementNode:
		return 1
	case html.TextNode:
		return 3
	case html.CommentNode:
		return 8
	case html.DocumentNode:
		return 11 // a fragment: the document itself is not wrapped
	}
	return 0
}

func nodeName(n *html.Node) string {
	switch n.Type {
	case html.ElementNode:
		return strings.ToUpper(n.Data)
	case html.TextNode:
		return "#text"
	case html.CommentNode:
		return "#comment"
	}
	return "#document-fragment"
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return true
		}
	}
	return false
}

func setAttr(n *html.Node, key, val string) {
	for i, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			n.Attr[i].Val = val
			return
		}
	}
	n.Attr = append(n.Attr, html.Attribute{Key: key, Val: val})
}

func removeAttr(n *html.Node, key string) {
	out := n.Attr[:0]
	for _, a := range n.Attr {
		if !strings.EqualFold(a.Key, key) {
			out = append(out, a)
		}
	}
	n.Attr = out
}

// matches is a small CSS selector match: a comma list of compound
// selectors (tag, #id, .class, [attr], [attr=value], *) joined by
// descendant (space) or child (>) combinators.
func matches(n *html.Node, sel string) bool {
	for _, alt := range strings.Split(sel, ",") {
		if parts := selectorParts(strings.TrimSpace(alt)); len(parts) > 0 && matchChain(n, parts) {
			return true
		}
	}
	return false
}

// selectorParts splits "div > p.x a" into compounds and combinators:
// ["div", ">", "p.x", " ", "a"].
func selectorParts(s string) []string {
	var parts []string
	var cur strings.Builder
	depth := 0
	flush := func() {
		if cur.Len() > 0 {
			parts = append(parts, cur.String())
			cur.Reset()
		}
	}
	for _, r := range s {
		switch {
		case r == '[':
			depth++
			cur.WriteRune(r)
		case r == ']':
			depth--
			cur.WriteRune(r)
		case depth == 0 && (r == ' ' || r == '>'):
			flush()
			if r == '>' {
				if n := len(parts); n > 0 && parts[n-1] == " " {
					parts[n-1] = ">"
				} else {
					parts = append(parts, ">")
				}
			} else if n := len(parts); n > 0 && parts[n-1] != " " && parts[n-1] != ">" {
				parts = append(parts, " ")
			}
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	for len(parts) > 0 && (parts[len(parts)-1] == " " || parts[len(parts)-1] == ">") {
		parts = parts[:len(parts)-1]
	}
	return parts
}

func matchChain(n *html.Node, parts []string) bool {
	last := len(parts) - 1
	if !matchCompound(n, parts[last]) {
		return false
	}
	if last == 0 {
		return true
	}
	comb, rest := parts[last-1], parts[:last-1]
	if len(rest) == 0 {
		return false
	}
	for p := n.Parent; p != nil && p.Type == html.ElementNode; p = p.Parent {
		if matchChain(p, rest) {
			return true
		}
		if comb == ">" {
			return false
		}
	}
	return false
}

func matchCompound(n *html.Node, c string) bool {
	if n.Type != html.ElementNode {
		return false
	}
	i := 0
	// The tag comes first, if there is one.
	for i < len(c) && c[i] != '#' && c[i] != '.' && c[i] != '[' && c[i] != ':' {
		i++
	}
	if tag := strings.ToLower(c[:i]); tag != "" && tag != "*" && tag != n.Data {
		return false
	}
	for i < len(c) {
		kind := c[i]
		j := i + 1
		if kind == '[' {
			end := strings.IndexByte(c[i:], ']')
			if end < 0 {
				return false
			}
			j = i + end + 1
			if !matchAttr(n, c[i+1:i+end]) {
				return false
			}
			i = j
			continue
		}
		for j < len(c) && c[j] != '#' && c[j] != '.' && c[j] != '[' && c[j] != ':' {
			j++
		}
		name := c[i+1 : j]
		switch kind {
		case '#':
			if attr(n, "id") != name {
				return false
			}
		case '.':
			found := false
			for _, k := range strings.Fields(attr(n, "class")) {
				found = found || k == name
			}
			if !found {
				return false
			}
		case ':':
			// Pseudo-classes: only the ones true of a page that just loaded.
			switch name {
			case "first-child":
				if sibling(n, -1) != nil {
					return false
				}
			case "last-child":
				if sibling(n, 1) != nil {
					return false
				}
			default:
				return false
			}
		}
		i = j
	}
	return true
}

func matchAttr(n *html.Node, expr string) bool {
	k, v, hasVal := strings.Cut(expr, "=")
	k = strings.TrimSpace(k)
	if !hasVal {
		return hasAttr(n, k)
	}
	v = strings.Trim(strings.TrimSpace(v), `"'`)
	return hasAttr(n, k) && attr(n, k) == v
}
