package content

import (
	"time"

	"github.com/darianmavgo/gomium/web/dom"
)

// What a page hears when it is shown, and when it is left for another or closed:
// https://html.spec.whatwg.org/multipage/browsing-the-web.html. As in Chromium
// 162, nobody hears of unload any more.

// keptFor is how long a request with keepalive may go on without its page.
const keptFor = 30 * time.Second

// HearsLeave reports whether AskLeave has anyone to ask. Any goroutine may call it.
func (p *Page) HearsLeave() bool { return p != nil && p.leaveHeard != nil && p.leaveHeard.Load() }

// AskLeave tells the page and its frames that the tab is about to leave them. It
// reports whether the user is to be asked first: a script wants that, and the
// user has clicked in its page or pressed a key there.
func (p *Page) AskLeave() (ask bool) {
	if p == nil || p.Doc == nil {
		return false
	}
	if p.Runtime != nil {
		p.askedLeave = true
		over := p.dialogs.during("beforeunload")
		v, err := p.Runtime.Call("__askLeave")
		over()
		if err == nil && v == true {
			if ask = p.everUsed.Load(); !ask {
				p.AddNote(FromIntervention, "error", "Blocked attempt to show a 'beforeunload' confirmation panel for a frame that never had a user gesture since its load. https://www.chromestatus.com/feature/5082396709879808")
			}
		}
	}
	p.eachFrame(func(n *dom.Node, f *Page) {
		if f.AskLeave() && !modalsForbidden(n) {
			ask = true
		}
	})
	return ask
}

// Leave tells the page and its frames, once, that they are no longer shown. kept
// is whether they may be again (Keep).
func (p *Page) Leave(kept bool) {
	if p == nil || p.left {
		return
	}
	p.left = true
	if !p.askedLeave {
		p.Runtime.Unheard("beforeunload")
	}
	if p.Runtime != nil {
		over := p.dialogs.during("pagehide")
		_, _ = p.Runtime.Call("__pageTurns", "pagehide", kept)
		over()
	}
	if !p.hidden {
		p.hidden = true
		p.unseen.Store(true)
		if p.Runtime != nil {
			over := p.dialogs.during("visibilitychange")
			_, _ = p.Runtime.Call("__setHidden", true, true)
			over()
		}
	}
	if !kept {
		p.Runtime.Unheard("unload") // Chromium's recordings still have it
	}
	p.eachFrame(func(_ *dom.Node, f *Page) { f.Leave(kept) })
}

// eachFrame calls fn for the pages in p's frames, in the order of the document.
func (p *Page) eachFrame(fn func(n *dom.Node, f *Page)) {
	if len(p.frames) == 0 || p.Doc == nil {
		return
	}
	var in []*dom.Node
	p.Doc.Walk(func(n *dom.Node) {
		if f := p.frames[n]; f != nil && f.page != nil {
			in = append(in, n)
		}
	})
	for _, n := range in { // scripts may take one away
		if f := p.frames[n]; f != nil && f.page != nil {
			fn(n, f.page)
		}
	}
}
