package devtools

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// Each frame of the page has a world of its own: an engine of its own, and so an Inspector.
// Those that are targets of their own are not among them.

// watchFrames makes the worlds of the frames in p, and follows them.
func (r *scripts) watchFrames(p *content.Page) {
	first := true
	r.unframe = p.WatchEngines(func(sub *content.Page, came bool) {
		if !came {
			r.gone(sub)
			return
		}
		r.come(sub)
		if first {
			return
		}
		for _, a := range r.aparts {
			_ = r.runApart(*a, sub)
		}
	})
	first = false
}

// come makes the world of a frame's page, before the first script there runs if it can.
func (r *scripts) come(p *content.Page) {
	if slices.ContainsFunc(r.frames, func(w *world) bool { return w.page == p }) {
		return
	}
	w := r.newWorld(p, newInspector(p.Runtime))
	r.frames = append(r.frames, w)
	if h := r.s.shared.Load(); h != nil {
		e := h.come(p)
		defer func() { // after the context has been announced
			if d := r.s.debug; d != nil && d.h == h {
				d.came(e)
			}
		}()
	}
	if r.on && !r.quiet {
		r.announce(w)
		for _, m := range r.listen(w) {
			r.said(w, m, false)
		}
	}
}

// gone ends the worlds of a frame's page.
func (r *scripts) gone(p *content.Page) {
	for _, w := range r.all() {
		if w.page != p {
			continue
		}
		if w.stop != nil {
			w.stop()
			w.stop = nil
		}
		clear(w.bound)
		if r.on {
			r.s.Event("Runtime.executionContextDestroyed", map[string]any{"executionContextId": w.id, "executionContextUniqueId": r.unique(w)})
		}
	}
	r.givesUp(p, "Execution context was destroyed.")
	if h := r.s.shared.Load(); h != nil {
		h.goesAway(p)
	}
	left := func(w *world) bool { return w.page == p }
	r.frames, r.others = slices.DeleteFunc(r.frames, left), slices.DeleteFunc(r.others, left)
}

// listen has the client told of what the scripts of w say, and returns what they have said.
func (r *scripts) listen(w *world) []*js.Message {
	before, stop := w.page.Runtime.Watch(&js.Watcher{
		Said:    func(m *js.Message) { r.said(w, m, true) },
		Cleared: r.forget,
		Revoked: func(m *js.Message) {
			r.s.Event("Runtime.exceptionRevoked", map[string]any{"reason": "Handler added to rejected promise", "exceptionId": m.ID})
		},
	})
	w.stop = stop
	if end, ok := r.kept.LoadAndDelete(w.page.Runtime); ok {
		end.(func())()
	}
	return before
}

// earlier tells of what was said before begin, in all worlds in order of time. See there for here.
func (r *scripts) earlier(here bool) {
	type line struct {
		w *world // nil: it is gone
		m *js.Message
	}
	var l []line
	for _, m := range r.w.page.Said() {
		l = append(l, line{nil, m})
	}
	for _, w := range r.mains() {
		for _, m := range r.listen(w) {
			l = append(l, line{w, m})
		}
	}
	slices.SortStableFunc(l, func(a, b line) int { return a.m.Time.Compare(b.m.Time) })
	for _, x := range l {
		if x.w == nil {
			r.saidOnce(x.m)
		} else {
			r.said(x.w, x.m, here)
		}
	}
}

// saidOnce tells of a message of a page that is gone: only its text is left.
func (r *scripts) saidOnce(m *js.Message) {
	was := &js.Runtime{DocumentURL: m.Page}
	if m.Type == "" {
		d := &exceptionDetails{ID: m.ID, Text: m.Whole, Line: max(m.Line, 0), Column: max(m.Column, 0), URL: m.URL, Stack: trace(was, m.Frames, m.Led)}
		if m.Script != nil {
			d.Script = strconv.Itoa(m.Script.ID)
		}
		if len(m.Frames) > 0 {
			d.Line, d.Column = m.Frames[0].Line, m.Frames[0].Column
		}
		r.s.Event("Runtime.exceptionThrown", map[string]any{"timestamp": ms(m.Time), "exceptionDetails": d})
		return
	}
	text, _ := json.Marshal(m.Text)
	e := map[string]any{"type": m.Type, "args": []*RemoteObject{{Type: "string", Value: text}}, "executionContextId": 0, "timestamp": ms(m.Time)}
	if t := trace(was, m.Frames, m.Led); t != nil {
		e["stackTrace"] = t
	}
	if m.Console != "" {
		e["context"] = m.Console
	}
	r.s.Event("Runtime.consoleAPICalled", e)
}

// mains are the worlds that the pages' own scripts run in, that of the tab's page first.
func (r *scripts) mains() []*world {
	if r.w == nil {
		return nil
	}
	return append([]*world{r.w}, r.frames...)
}

// of is the world of p, the page shown or one in a frame of it.
func (r *scripts) of(p *content.Page) (*world, error) {
	w, err := r.world()
	if err == nil && w.page.Runtime == nil { // it has closed
		return nil, errNoContext
	}
	if err != nil || p == nil || p == w.page {
		return w, err
	}
	if err := p.ReadyFrames(); err != nil {
		return nil, err
	}
	for _, w := range r.frames {
		if w.page == p {
			return w, nil
		}
	}
	return nil, errNoContext
}

// frame names the frame of w, and says of what origin it is.
func (r *scripts) frameOf(w *world) (id, origin string) {
	if w.page == r.s.page {
		f := r.s.frame()
		return f.ID, f.SecurityOrigin
	}
	origin = "://"
	if u, err := url.Parse(w.page.Origin()); err == nil && u.Host != "" {
		origin = fetch.Origin(u)
	} else if err == nil && u.Scheme == "file" {
		origin = "file://"
	}
	return w.page.FrameID(), origin
}

// framed is the page in the frame with an id, or nil.
func (r *scripts) framed(id string) *content.Page {
	if _, err := r.world(); err != nil {
		return nil
	}
	for _, w := range r.mains() {
		if at, _ := r.frameOf(w); at == id {
			return w.page
		}
	}
	return nil
}

// nodeObject is n, a node of the page of, as a value in w.
func (r *scripts) nodeObject(w *world, n *dom.Node, of *content.Page, group string) (o *RemoteObject, err error) {
	w.page.Runtime.Do(false, 0, func(ctx context.Context) {
		v, e := valueOf(ctx, w, n, of)
		if err = e; err == nil {
			o, err = w.remote(v, group, idOnly)
		}
	})
	return o, err
}

// valueOf is n, a node or a pseudo-element, as the scripts of w have it.
func valueOf(ctx context.Context, w *world, n *dom.Node, of *content.Page) (value.Value, error) {
	if host, tag := PseudoOf(n); host != nil {
		return w.page.PartValue(ctx, host, tag, of)
	}
	return w.page.NodeValue(ctx, n, of)
}

// home is the world of the page that v, a value in w, is of, and v as that one has it.
func (r *scripts) home(w *world, v value.Value) (*world, value.Value) {
	iso, x := w.in.ForHome(v, v)
	for _, o := range r.mains() {
		if iso != nil && o.in.Isolate == iso {
			return o, x
		}
	}
	return w, v
}

// apartOf is the isolated world of w's page whose script made function f, or nil.
func (r *scripts) apartOf(w *world, f value.Value) *world {
	for f.Kind() == value.KindFunction && f.Fn().Bound != nil {
		f = f.Fn().Bound.Target
	}
	if f.Kind() != value.KindFunction || len(r.others) == 0 {
		return nil
	}
	if o := r.madeIn(w, f.Fn().Realm); o != w {
		return o
	}
	return nil
}

// foreign reports whether function f, taken for one of w, is of an isolated world that
// another client has made.
func (r *scripts) foreign(w *world, f value.Value) bool {
	for f.Kind() == value.KindFunction && f.Fn().Bound != nil {
		f = f.Fn().Bound.Target
	}
	return f.Kind() == value.KindFunction && f.Fn().Realm != nil && f.Fn().Realm != w.realm && r.madeIn(w, f.Fn().Realm) == w
}

// madeIn is the isolated world of w's page whose scripts are of that realm, or else w.
func (r *scripts) madeIn(w *world, realm *value.Intrinsics) *world {
	if realm != nil {
		for _, o := range r.others {
			if o.page == w.page && o.realm == realm {
				return o
			}
		}
	}
	return w
}

// worldAt is the world of page that the scripts of w belong to there: its own, or the
// isolated one of that name. A script can add listeners in another page of its origin.
func (r *scripts) worldAt(page *content.Page, w *world) *world {
	if w.page == page {
		return w
	}
	if w.own == nil {
		if o, err := r.of(page); err == nil {
			return o
		}
		return nil
	}
	for _, o := range r.others {
		if o.page == page && o.name == w.name {
			return o
		}
	}
	return nil
}
