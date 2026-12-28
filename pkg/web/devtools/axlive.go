package devtools

import (
	"encoding/json"
	"slices"
	"time"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// The client goes along with the page: it is told again of the objects that it has asked
// for with getRootAXNode, getChildAXNodes and getAXNodeAndAncestors once they are
// others. Blink marks objects as its tree changes. Here the tree is made anew and
// compared with what was said.

const axPause = 250 * time.Millisecond // kNodeSyncThrottlePeriod

// asked notes that the client follows an object, as it is told of it now.
func (a *accessibility) asked(l ...fields) {
	for _, f := range l {
		a.said[f["nodeId"].(string)] = axText(f)
	}
	if a.pages == nil {
		a.watch()
	}
}

func axText(f fields) string {
	b, _ := json.Marshal(f)
	return string(b)
}

func (a *accessibility) enable() {
	if a.on {
		return
	}
	a.on = true
	a.stop = a.s.target.Watch().Listen(func(step any) {
		if t, ok := step.(*content.FrameStep); ok && t.Event == "loadEventFired" {
			a.s.target.Do(func(*content.Page) { a.loaded() })
		}
	})
	if p := a.s.page; p != nil && p.Loaded() {
		a.told = p // that was before
	}
}

func (a *accessibility) disable() {
	if a.stop != nil {
		a.stop()
		a.stop = nil
	}
	a.on, a.told = false, nil
	clear(a.said)
	a.unwatch()
}

// loaded tells of the page's root once all of it is there, for each page once.
func (a *accessibility) loaded() {
	p := a.s.page
	if !a.on || a.s.over || p == nil || p == a.told || p.Doc == nil || !p.Loaded() {
		return
	}
	a.told = p
	root, _ := p.Accessibility()
	f := a.say(root, false)
	clear(a.said)
	a.unwatch()
	a.asked(f)
	a.s.Event("Accessibility.loadComplete", fields{"root": f})
}

// watch has all pages looked at after they change.
func (a *accessibility) watch() {
	a.unwatch()
	var all func(p *content.Page)
	all = func(p *content.Page) {
		if p == nil {
			return
		}
		a.pages = append(a.pages, p)
		p.Watch(a, a.changed)
		p.Frames(func(_ *dom.Node, sub *content.Page) { all(sub) })
	}
	all(a.s.page)
}

func (a *accessibility) unwatch() {
	for _, p := range a.pages {
		p.Watch(a, nil)
	}
	a.pages = nil
}

func (a *accessibility) changed() {
	if a.waits || a.inside || len(a.said) == 0 {
		return
	}
	a.waits = true
	a.s.target.Do(func(p *content.Page) {
		if p == nil || p.Runtime == nil {
			a.waits = false
			return
		}
		p.Runtime.After(max(0, axPause-time.Since(a.last)), func() {
			a.waits = false
			if a.on && !a.s.over && a.s.page == p {
				a.s.guard("Accessibility", a.follow)
			}
		})
	})
}

// follow tells of what has changed.
func (a *accessibility) follow() {
	a.inside = true // looking at a page may lay it out
	defer func() { a.inside = false }()
	a.watch() // frames may have come or gone
	var l []fields
	for _, p := range a.pages {
		if p.Doc == nil {
			continue
		}
		root, _ := p.Accessibility()
		if !a.follows(root) {
			continue
		}
		eachAX(root, func(o *content.AXNode) {
			f := a.say(o, false)
			id := f["nodeId"].(string)
			if was, ok := a.said[id]; ok {
				if now := axText(f); now != was {
					a.said[id] = now
					l = append(l, f)
				}
			}
		})
	}
	a.last = time.Now()
	if len(l) > 0 {
		a.s.Event("Accessibility.nodesUpdated", fields{"nodes": l})
	}
}

// follows reports whether the client has asked for anything of a tree. What it opens
// begins with the root's children.
func (a *accessibility) follows(root *content.AXNode) bool {
	return a.has(root) || slices.ContainsFunc(root.Children, a.has)
}

func (a *accessibility) has(o *content.AXNode) bool {
	_, ok := a.said[axID(a.id(o))]
	return ok
}
