package content

import (
	"cmp"
	"slices"

	"github.com/darianmavgo/gomium/web/dom"
)

// frameTrail is where a frame has been: its own part of the tab's history. It
// belongs to the goroutine of the page around the frame, and outlives the pages
// in it.
type frameTrail struct {
	steps []frameStep
	at    int
	docs  int       // the last document's number
	next  frameTurn // what the load that goes on is
	from  *HistoryEntry
	came  string // History.Type of the page
}

type frameStep struct {
	HistoryEntry
	doc    int // entries with the same number are of one document
	origin string
}

// frameTurn is how a frame gets its next document: as in History.Type, "" for
// what the state of the frame makes of it, or "stay" for the same one again.
type frameTurn struct {
	how string
	to  int // of a traversal
}

// lands puts the document at address on the trail. unfinished: the one before
// had not loaded yet, so that this takes its place.
func (t *frameTrail) lands(address, origin string, unfinished bool) (pushed bool) {
	turn := t.next
	t.next = frameTurn{}
	if turn.how == "stay" && len(t.steps) > 0 {
		return false
	}
	t.from = nil
	if len(t.steps) > 0 && t.steps[t.at].origin == origin {
		was := t.steps[t.at].HistoryEntry
		t.from = &was
	}
	t.docs++
	e := frameStep{HistoryEntry{URL: address, NavEntry: NavEntry{Key: NewID(), ID: NewID()}}, t.docs, origin}
	switch {
	case len(t.steps) == 0:
		t.came = "replace" // of the empty document that a frame begins with
		t.steps = []frameStep{e}
	case turn.how == "traverse" && turn.to < len(t.steps):
		t.came, t.at = "traverse", turn.to
		// All of the document's entries are of the new one.
		old := t.steps[t.at].doc
		for i := range t.steps {
			if t.steps[i].doc == old {
				t.steps[i].doc = t.docs
			}
		}
	case turn.how == "reload":
		t.came = "reload"
		old := t.steps[t.at]
		e.NavEntry, e.State = old.NavEntry, old.State
		t.steps[t.at] = e
	case turn.how == "replace" || turn.how == "" && (unfinished || t.steps[t.at].URL == address):
		t.came = "replace"
		if t.steps[t.at].origin == origin {
			e.Key = t.steps[t.at].Key
		}
		t.steps[t.at] = e
	default:
		t.came = "push"
		t.push(e)
		return true
	}
	return false
}

// leaves notes where page, which the frame shows no longer, is scrolled to.
func (t *frameTrail) leaves(page *Page) {
	if page != nil && t.next.how != "stay" && len(t.steps) > 0 {
		t.steps[t.at].Scrolled = [2]float64{page.scrollX, page.scrollY}
	}
}

func (t *frameTrail) push(e frameStep) {
	t.steps = append(t.steps[:t.at+1:t.at+1], e)
	t.at = len(t.steps) - 1
}

// span is the entries of the document shown.
func (t *frameTrail) span() (first, end int) {
	doc := t.steps[t.at].doc
	first, end = t.at, t.at+1
	for first > 0 && t.steps[first-1].doc == doc {
		first--
	}
	for end < len(t.steps) && t.steps[end].doc == doc {
		end++
	}
	return first, end
}

// visit is Options.Visit of the page.
func (t *frameTrail) visit() string {
	switch t.came {
	case "reload":
		return "reload"
	case "traverse":
		return "back_forward"
	}
	return ""
}

// history is what the page may know of the trail, nil for the empty document
// that a frame begins with.
func (t *frameTrail) history() *History {
	if len(t.steps) == 0 {
		return nil
	}
	first, end := t.span()
	h := &History{Before: first, After: len(t.steps) - end, At: t.at - first, Type: t.came}
	for _, s := range t.steps[first:end] {
		h.Entries = append(h.Entries, s.HistoryEntry)
	}
	here := t.steps[t.at].origin
	for i := first - 1; i >= 0 && t.steps[i].origin == here; i-- {
		h.Back = append(h.Back, t.steps[i].HistoryEntry)
	}
	slices.Reverse(h.Back)
	for i := end; i < len(t.steps) && t.steps[i].origin == here; i++ {
		h.Forward = append(h.Forward, t.steps[i].HistoryEntry)
	}
	h.From = t.from
	return h
}

// keyed is the entry with the key, -1 if there is none.
func (t *frameTrail) keyed(key string) int {
	return slices.IndexFunc(t.steps, func(s frameStep) bool { return s.Key == key })
}

// step notes what a script has done to the history. A frame's goes to the page
// around it at once, which may be the one whose script it is.
func (p *Page) step(s HistoryStep) {
	p.steps = append(p.steps, s)
	if p.onStep != nil {
		p.onStep(p)
	}
}

// frameSteps takes the steps that the page of f in n has made.
func (p *Page) frameSteps(n *dom.Node, f *frame, page *Page) {
	if f.page != page && (f.page != nil || p.frames[n] != f || page.holder != p) {
		return // it is loading yet
	}
	shown := f.page
	t := &f.name.trail
	for _, s := range page.TakeSteps() {
		if len(t.steps) == 0 || f.page != shown {
			return
		}
		now := &t.steps[t.at]
		switch {
		case s.Do == HistoryGo:
			by := s.Go
			if s.Key != "" {
				i := t.keyed(s.Key)
				delta, ok := p.joint.distance(n, t.at, i)
				if !ok {
					p.Runtime.Post(func() {
						if f.page == page {
							p.frameGo(n, f, page, i)
						}
					})
					continue
				}
				by = delta
			}
			if own := p.joint.leads(by); own != 0 && p.joint != nil {
				p.joint.page.goes(own)
			}
		case s.Do == HistoryAt:
			if i := t.keyed(s.Key); i >= 0 && t.steps[i].doc == now.doc {
				t.at = i
			}
		case s.Do == HistoryNav:
			now.Nav = s.Nav
		case s.Do == HistoryManual:
			now.Manual = s.Manual
		case s.Do != 0:
		case s.Push:
			now.Scrolled = [2]float64{page.scrollX, s.Y}
			p.joint.push(jointStep{p, n, t.at, t.at + 1})
			t.push(frameStep{s.HistoryEntry, now.doc, now.origin})
		default:
			now.HistoryEntry = s.HistoryEntry
		}
	}
}

// frameGo takes the frame to the i-th entry of its trail.
func (p *Page) frameGo(n *dom.Node, f *frame, page *Page, i int) {
	t := &f.name.trail
	if i < 0 || i >= len(t.steps) || i == t.at {
		return
	}
	to := t.steps[i]
	if to.doc == t.steps[t.at].doc {
		first, _ := t.span()
		page.Traverse(i-first, to.URL, false)
		return
	}
	page.AskLeave() // the answer would need a dialog for a frame
	if t.steps[t.at].origin == to.origin {
		page.TraverseAway(to.HistoryEntry, false)
	}
	if f.page == page {
		t.next = frameTurn{"traverse", i}
		if to.URL == aboutSrcdoc {
			p.showSrcdoc(n, p.frameLoaded(n))
			return
		}
		p.goFrameFrom(n, to.URL, page.Referral(to.URL, nil))
	}
}

// leaveBlank closes what the iframe n shows, for an empty page: at once if it
// has a history, and otherwise when a script needs it (blankFrame).
func (p *Page) leaveBlank(n *dom.Node) {
	p.sent(n)
	p.tellBlank(n)
	defer p.showBlank(n)
	f := p.frames[n]
	if f == nil {
		return
	}
	if f.page != nil {
		f.page.Leave(false)
	}
	f.name.trail.leaves(f.page)
	if t := &f.name.trail; len(t.steps) > 0 {
		was := t.at
		if t.lands(cmp.Or(blankOf(n), aboutBlank), p.origin, f.asked || f.page != nil && !f.page.loaded) {
			p.joint.push(jointStep{p, n, was, was + 1})
		}
	}
	name := f.name
	p.closeFrame(n)
	if name != nil && len(name.trail.steps) > 0 {
		p.emptyFrame(n, name)
	}
}

// aboutBlank is the address of the empty page.
const aboutBlank = "about:blank"

// aboutSrcdoc is the address of what the attribute srcdoc has.
const aboutSrcdoc = "about:srcdoc"

// goes takes the page of a tab to one of its entries, delta on from here.
func (p *Page) goes(delta int) {
	if p.history != nil {
		p.step(HistoryStep{Do: HistoryGo, Go: delta})
		return
	}
	p.Runtime.Post(func() { _, _ = p.Runtime.Call("__goes", delta) })
}

// frameLeads loads what the page of f in n has asked for.
func (p *Page) frameLeads(n *dom.Node, f *frame, page *Page) {
	t := &f.name.trail
	if to := page.PendingNav; to != "" && f.page == page {
		page.PendingNav = ""
		switch {
		case page.PendingNavReplace:
			t.next = frameTurn{how: "replace"}
		case page.pendingNavPush:
			t.next = frameTurn{how: "push"}
		}
		page.PendingNavReplace, page.pendingNavPush = false, false
		p.frameWhy = page.pendingWhy
		p.goFrameFrom(n, to, page.Referral(to, nil))
		p.frameWhy = ""
	}
	if post := page.PendingPost; post != nil && f.page == page {
		page.PendingPost = nil
		p.postFrame(n, post)
	}
	if page.PendingReload && f.page == page {
		page.PendingReload = false
		if f.first { // its own page is on the way, or waits
			return
		}
		t.next = frameTurn{how: "reload"}
		if f.src.inherits && n.Get("srcdoc") != "" {
			p.showSrcdoc(n, p.frameLoaded(n))
			return
		}
		p.goFrameFrom(n, page.URL, page.Referral(page.URL, nil))
	}
}

// stop is window.stop: the page goes nowhere, nor do the frames in it, and has
// no load event if it is still loading.
func (p *Page) stop() {
	if p.loaded && p.isTab() && (p.PendingNav != "" || p.PendingPost != nil || p.PendingReload) { // Chromium has begun with that by now
		p.tellSelf("frameStartedLoading", "", "")
		p.tellSelf("frameClearedScheduledNavigation", "", "")
		p.tellSelf("frameStoppedLoading", "", "")
	}
	p.leadsAnew()
	p.halted = !p.loaded
	if n := len(p.sending); n > 0 {
		p.sending = nil
		p.Runtime.Post(func() { p.holdLoad(-n) })
	}
	for _, f := range p.frames {
		if f.page != nil && f.bridge != nil {
			f.page.stop()
		}
	}
}

// leadsAnew forgets where the page was about to go: of a reload, a form and an
// address that scripts ask for, the last one counts.
func (p *Page) leadsAnew() {
	p.PendingNav, p.PendingNavReplace, p.pendingNavPush, p.pendingBy = "", false, false, nil
	p.PendingPost, p.PendingReload = nil, false
}
