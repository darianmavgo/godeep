package content

import (
	"slices"
	"strings"
	"sync"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/v8"
)

// windowTree has the windows of a tab: that of its page and those of the frames
// in it. Every page of the tab reads it, also one of another site, whose scripts
// may run on a goroutine of their own while it loads. So nothing of a page is
// read here but what is safe from there.
type windowTree struct {
	mu   sync.Mutex
	last int
	all  map[int]*tabWindow
}

// tabWindow is a window. It stays while other pages come into the frame.
type tabWindow struct {
	tree   *windowTree
	id     int
	parent *tabWindow // nil for the tab's own
	kids   []*tabWindow
	el     *dom.Node // the iframe, in the page of parent
	name   *frameName
	page   *Page  // what is in it, once its scripts run where the parent's do
	engine *Page  // the page in it that has scripts, also before that
	origin string // of page, "null" if it is of none
}

func newWindowTree() *tabWindow {
	t := &windowTree{all: map[int]*tabWindow{}}
	return t.add(nil, nil, nil)
}

func (t *windowTree) add(parent *tabWindow, el *dom.Node, name *frameName) *tabWindow {
	t.last++
	w := &tabWindow{tree: t, id: t.last, parent: parent, el: el, name: name}
	t.all[w.id] = w
	return w
}

func (t *windowTree) drop(w *tabWindow) {
	delete(t.all, w.id)
	for _, k := range w.kids {
		t.drop(k)
	}
}

// holds says that p, whose scripts can run now, is the page of w. here reports
// that they run where those of the page around it do.
func (w *tabWindow) holds(p *Page, here bool) {
	w.tree.mu.Lock()
	defer w.tree.mu.Unlock()
	if w.engine != p {
		for _, k := range w.kids {
			w.tree.drop(k)
		}
		w.engine, w.page, w.kids = p, nil, nil
	}
	if here {
		w.page = p
	}
	w.origin = p.origin
	if p.opaque || w.origin == "" {
		w.origin = "null"
	}
}

// hasOther reports whether the page in the frame n of w's page is of another
// origin than that, from when its scripts can run.
func (w *tabWindow) hasOther(n *dom.Node) bool {
	if w == nil {
		return false
	}
	w.tree.mu.Lock()
	defer w.tree.mu.Unlock()
	for _, k := range w.kids {
		if k.el == n {
			return k.engine != nil && (k.origin == "null" || !strings.EqualFold(k.origin, w.origin))
		}
	}
	return false
}

// appears tells the page around this one, which may be on another goroutine,
// that there is a page in the frame now.
func (w *tabWindow) appears() {
	w.tree.mu.Lock()
	defer w.tree.mu.Unlock()
	if w.parent == nil || w.parent.engine == nil || w.parent.engine.Runtime == nil {
		return
	}
	around, el := w.parent.engine, w.el
	rt := around.Runtime
	rt.PostAll(func() { _, _ = rt.Call("__farFrame", around.JSDOM.ID(el)) })
}

// readFrames brings the list of the frames in the document up to date.
func (p *Page) readFrames() {
	w := p.place
	if w == nil {
		return
	}
	var els []*dom.Node
	p.Doc.Walk(func(n *dom.Node) {
		if n.Tag == "iframe" || n.Tag == "frame" {
			els = append(els, n)
		}
	})
	w.tree.mu.Lock()
	defer w.tree.mu.Unlock()
	if w.engine != p && w.engine != nil {
		return
	}
	kids := make([]*tabWindow, 0, len(els))
	for _, el := range els {
		i := slices.IndexFunc(w.kids, func(k *tabWindow) bool { return k != nil && k.el == el })
		if i < 0 {
			kids = append(kids, w.tree.add(w, el, nil))
			continue
		}
		kids = append(kids, w.kids[i])
		w.kids[i] = nil
	}
	for _, k := range w.kids {
		if k != nil {
			w.tree.drop(k)
		}
	}
	w.kids = kids
}

// windowIn is the window of the iframe n.
func (p *Page) windowIn(n *dom.Node) *tabWindow {
	if p.place == nil {
		return nil
	}
	p.readFrames()
	p.place.tree.mu.Lock()
	defer p.place.tree.mu.Unlock()
	for _, k := range p.place.kids {
		if k.el == n {
			k.name = p.nameOf(n)
			return k
		}
	}
	return nil
}

func (w *tabWindow) top() *tabWindow {
	for w != nil && w.parent != nil {
		w = w.parent
	}
	return w
}

// farWindow answers what scripts ask about the other windows of the tab.
func (p *Page) farWindow(op string, id int) any {
	me := p.place
	if me == nil {
		return nil
	}
	if op == "farChild" { // the window of a frame of this page's
		if k := p.windowIn(p.JSDOM.Node(id)); k != nil {
			return k.id
		}
		return 0
	}
	if id == me.id {
		p.readFrames()
	}
	t := me.tree
	t.mu.Lock()
	defer t.mu.Unlock()
	if op == "farMe" {
		up := 0
		if me.parent != nil {
			up = me.parent.id
		}
		return []any{me.id, up, me.top().id}
	}
	w := t.all[id]
	if w == nil {
		return nil
	}
	switch op {
	case "farFrames": // the number and the name of each
		l := []any{}
		for _, k := range w.kids {
			name := ""
			if k.name != nil {
				name = k.name.get()
			} else if k.el != nil {
				name = k.el.Get("name")
			}
			l = append(l, k.id, name)
		}
		return l
	case "farParent":
		if w.parent == nil {
			return w.id
		}
		return w.parent.id
	case "farSite": // "other" if its page is not for the scripts of this one
		if w.engine != nil && (p.opaque || w.origin == "null" || !strings.EqualFold(w.origin, p.origin)) {
			return "other"
		}
		return ""
	case "farElement": // of this page's
		if w.parent == me {
			return p.JSDOM.ID(w.el)
		}
		return 0
	}
	return nil
}

// farPost gives a message to the window id, which is neither the parent nor of a
// frame of this page's.
func (p *Page) farPost(id int, data, target string) {
	me := p.place
	if me == nil {
		return
	}
	t := me.tree
	t.mu.Lock()
	defer t.mu.Unlock()
	to := t.all[id]
	if to == nil {
		p.logMessage("to another window", data, p.origin, target, "dropped: the window is gone")
		return
	}
	from := p.origin
	if p.opaque || from == "" {
		from = "null"
	}
	if target == "/" {
		target = from
	}
	led := p.Runtime.V8().Lead("postMessage")
	sent := func(in *Page) {
		p.logMessage("to another window", data, from, target, "sent")
		rt := in.Runtime
		rt.PostAll(func() { rt.V8().LedBy(led, func() { _, _ = rt.Call("__deliverFarMessage", data, from, me.id) }) })
	}
	if to.parent == nil || to.parent.engine == nil || to.parent.engine.Runtime == nil {
		if to.engine != nil && to.engine.Runtime != nil && (target == "*" || strings.EqualFold(target, to.origin)) && target != "null" {
			sent(to.engine)
		} else {
			p.logMessage("to another window", data, from, target, "dropped: the window is of "+to.origin)
		}
		return
	}
	// The page around it knows whether it is there yet.
	around, el := to.parent.engine, to.el
	around.Runtime.PostAll(func() {
		f := around.frames[el]
		switch {
		case f == nil:
			p.logMessage("to another window", data, from, target, "dropped: the frame has no page")
		case target != "*" && (target == "null" || !strings.EqualFold(target, f.told(around, el))):
			p.logMessage("to another window", data, from, target, "dropped: the frame is of "+f.told(around, el))
		case f.page != nil && f.page.Runtime != nil:
			sent(f.page)
		case len(f.early) < 1<<16:
			f.early = append(f.early, earlyMessage{data, from, me.id, led})
			p.logMessage("to another window", data, from, target, "kept until the frame has its page")
		}
	})
}

// earlyMessage is one for a frame that has no page yet. from is the window that
// has sent it, 0 for that of the page around the frame.
type earlyMessage struct {
	data, origin string
	from         int
	led          *v8.Sent
}

// near is the engine of the page in the window id if that is of this page's
// origin and both run on one goroutine, else nil: then the scripts of the two
// can use each other, though a page of another site is between them.
func (p *Page) near(id int) *js.Runtime {
	me := p.place
	if me == nil || p.opaque || p.origin == "" || p.origin == "null" {
		return nil
	}
	me.tree.mu.Lock()
	defer me.tree.mu.Unlock()
	w := me.tree.all[id]
	if w == nil || w == me || w.page == nil || me.page != p || !strings.EqualFold(w.origin, p.origin) || w.page.Runtime == nil {
		return nil
	}
	return w.page.Runtime
}

// toldOrigin is p's origin as other pages get to see it.
func (p *Page) toldOrigin() string {
	if p.opaque || p.origin == "" {
		return "null"
	}
	return p.origin
}
