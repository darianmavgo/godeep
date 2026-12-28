package content

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// The console has a place to run scripts for each frame, not only for the page of the tab.
// An engine is told of on the goroutine that has the outermost page: for a frame of the
// page's own origin that is before its first script, for others when they are shown, as
// until then they run beside the page.

// WatchEngines has fn called with the pages in the frames of p, those in frames of theirs too,
// that have an engine for scripts: at once for those there are, and with came for each that
// comes and without for each that goes, until stop is called. A frame that is a target of its
// own is left out, with those in it.
func (p *Page) WatchEngines(fn func(sub *Page, came bool)) (stop func()) {
	w := &fn
	p.engineWatch = append(p.engineWatch, w)
	var look func(at *Page)
	look = func(at *Page) {
		if len(at.framed) > 0 {
			var l []*dom.Node
			at.wholeDoc(func(n *dom.Node) {
				if at.framed[n] != nil {
					l = append(l, n)
				}
			})
			for _, n := range l {
				at.showBlank(n)
			}
		}
		for _, n := range at.shownFrames() {
			f := at.frames[n]
			if f.engine != nil {
				fn(f.engine, true)
			}
			if sub := cmp.Or(f.engine, f.page); sub != nil {
				look(sub)
			}
		}
	}
	look(p)
	return func() {
		p.engineWatch = slices.DeleteFunc(slices.Clone(p.engineWatch), func(o *func(*Page, bool)) bool { return o == w })
	}
}

// shownFrames are the iframes in the document that show something, in its order.
func (p *Page) shownFrames() (l []*dom.Node) {
	if len(p.frames) > 0 {
		p.wholeDoc(func(n *dom.Node) {
			if p.frames[n] != nil {
				l = append(l, n)
			}
		})
	}
	return l
}

// watchedBy is the page whose watchers are told of p, or nil if p isn't with it yet.
func (p *Page) watchedBy() *Page {
	for p.forFrame != nil {
		if p.inspected != nil || p.turn == nil && p.shownBy.page == nil {
			return nil
		}
		if p = p.frameOf; p.inspected != nil {
			break
		}
	}
	return p
}

// isWatched reports whether somebody is told of the engines in the frames of p.
func (p *Page) isWatched() bool {
	top := p.watchedBy()
	return top != nil && len(top.engineWatch) > 0
}

// engineCame tells of the engine of p, a page in a frame, once, and of those in it.
func (p *Page) engineCame() {
	f := p.forFrame
	if f == nil || f.gone.Load() || p.Runtime == nil {
		return
	}
	top := p.watchedBy()
	if top == nil {
		return
	}
	if f.engine != p {
		f.engineGone()
		f.engine = p
		for _, w := range top.engineWatch {
			(*w)(p, true)
		}
	}
	for _, n := range p.shownFrames() {
		if sub := p.frames[n].page; sub != nil {
			sub.engineCame()
		}
	}
}

// engineGone tells that the page in f is about to go, after those in it.
func (f *frame) engineGone() {
	p := f.engine
	if p == nil {
		return
	}
	f.engine = nil
	for _, n := range p.shownFrames() {
		p.frames[n].engineGone()
	}
	for _, in := range p.frames {
		in.engineGone()
	}
	if top := p.watchedBy(); top != nil {
		if top.frameSaid = append(top.frameSaid, p.Runtime.Told()...); len(top.frameSaid) > keptSaid {
			top.frameSaid = slices.Clone(top.frameSaid[len(top.frameSaid)-keptSaid:])
		}
		for _, w := range top.engineWatch {
			(*w)(p, false)
		}
	}
}

// readyFrame sees to it that the page in the iframe n has an engine, though it may have no
// scripts of its own.
func (p *Page) readyFrame(n *dom.Node) error {
	f := p.frames[n]
	if f == nil || f.page == nil {
		return errFrameEmpty
	}
	if p.connectFrame(n, f); f.page.Runtime == nil {
		f.page.ctx = p.frameCtx(n, f)
		if err := f.page.EnsureJS(); err != nil {
			return err
		}
	}
	f.page.engineCame()
	return nil
}

// frameCtx is what the page of f, in the iframe n, asks with if its scripts begin only once
// it has loaded: that of the load may have ended.
func (p *Page) frameCtx(n *dom.Node, f *frame) context.Context {
	ctx, address := p.ctxOrBG(), f.page.Address()
	if f.name != nil && f.name.target != nil {
		return fetch.WithFrame(fetch.WithInnerWatch(ctx, &f.name.target.watch), "", address)
	}
	return p.asFrame(ctx, p.framedIn(n).id, address)
}

// asFrame is ctx for what the frame id of p asks for. Who holds that finds it in p if there is
// no document of a server in the frame: it asks through what p has, as in Chromium.
func (p *Page) asFrame(ctx context.Context, id, address string) context.Context {
	if ctx = fetch.WithFrame(ctx, id, address); address == aboutBlank {
		return fetch.WithHeldAs(ctx, p.FrameID())
	}
	return ctx
}

var errFrameEmpty = errors.New("the frame shows no page")

// ReadyFrames is readyFrame for p, a page in a frame, and for those around it.
func (p *Page) ReadyFrames() error {
	if p.forFrame == nil || p.forFrame.engine == p {
		return nil
	}
	if err := p.frameOf.ReadyFrames(); err != nil {
		return err
	}
	if n := p.shownBy.at; n != nil {
		return p.frameOf.readyFrame(n)
	}
	return errFrameEmpty
}

// NodeValue is n, a node of the page of, as the scripts of p have it: null if they may not
// use it.
func (p *Page) NodeValue(ctx context.Context, n *dom.Node, of *Page) (value.Value, error) {
	return p.PartValue(ctx, n, "", of)
}

// PartValue is NodeValue for the pseudo-element of n with a tag such as ::before, or for n
// if tag is empty.
func (p *Page) PartValue(ctx context.Context, n *dom.Node, tag string, of *Page) (value.Value, error) {
	if of == nil || of.Runtime == nil {
		return value.Null(), nil
	}
	v, err := value.Null(), error(nil)
	if tag == "" {
		v, err = of.Runtime.NodeValue(ctx, n)
	} else {
		v, err = of.Runtime.PartValue(ctx, n, tag)
	}
	if err == nil && !p.across(of, func(br *js.Bridge, to int) { v = br.Into(to, v) }) {
		return value.Null(), nil
	}
	return v, err
}

// Reaches reports whether the scripts of p may use what is in of.
func (p *Page) Reaches(of *Page) bool { return p.across(of, func(*js.Bridge, int) {}) }

// across calls fn for each bridge on the way from the page of to p, with the side it goes to.
// It reports whether they are all there.
func (p *Page) across(of *Page, fn func(br *js.Bridge, to int)) bool {
	var down []*Page // from p up to a page that both are in
	for at := p; at != nil; at = at.frameOf {
		down = append(down, at)
	}
	at := of
	for !slices.Contains(down, at) {
		if at == nil || at.forFrame == nil || at.forFrame.bridge == nil {
			return false
		}
		fn(at.forFrame.bridge, 0)
		at = at.frameOf
	}
	for i := slices.Index(down, at) - 1; i >= 0; i-- {
		if down[i].forFrame.bridge == nil {
			return false
		}
		fn(down[i].forFrame.bridge, 1)
	}
	return true
}

// Said are what the scripts of frames that are gone have said, without the objects.
func (p *Page) Said() []*js.Message { return p.frameSaid }

// ForgetSaid is for a console that was cleared.
func (p *Page) ForgetSaid() { p.frameSaid = nil }

const keptSaid = 1000 // as in Chromium

// outerWatched is the page whose watchers are told of the frames in p, nil without any.
func (p *Page) outerWatched() *Page {
	top := p
	if p.inspected == nil {
		top = p.watchedBy()
	}
	if top == nil || len(top.engineWatch) == 0 {
		return nil
	}
	return top
}
