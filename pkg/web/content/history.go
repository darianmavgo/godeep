package content

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
)

// HistoryEntry is a step of the tab's history: an address, and the state that
// the page's script gave it (history.pushState), as text.
type HistoryEntry struct {
	URL, State string
	NavEntry
}

// NavEntry is what window.navigation knows of an entry besides: the key of its
// place, which stays when a page takes the place of another, an id of its own,
// and the state that a script gave it there, as text. It has what the entry is to
// be shown like, too.
type NavEntry struct {
	Key, ID, Nav string
	Manual       bool       // history.scrollRestoration
	Scrolled     [2]float64 // where a frame was scrolled to there
}

// NewID is a random UUID, for a key or an id.
func NewID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// SameSite reports whether two addresses have the same origin, so that the pages
// may know of each other's entries.
func SameSite(a, b string) bool {
	u, err := url.Parse(a)
	v, err2 := url.Parse(b)
	return err == nil && err2 == nil && u.Host != "" && u.Scheme == v.Scheme && u.Host == v.Host
}

// History is what a page is to know of its tab's history. The entries around
// its own that belong to the same document follow each other: a step between
// them loads nothing.
type History struct {
	Before, After int // how many entries of other documents there are
	Entries       []HistoryEntry
	At            int // which of them the page is

	// Back and Forward are the entries next to these that are of other documents
	// of the site. Type is how the page has come: "push", "replace", "reload" or
	// "traverse", and From, if it isn't nil, where from in the site.
	Back, Forward []HistoryEntry
	Type          string
	From          *HistoryEntry
	NotKept       string // why a page loaded for a "traverse" had not been kept, see WhyNotKept
}

// HistoryStep is something that the page does to the tab's history: it adds the
// entry (Push), puts it in the place of the one it is at, or does Do.
type HistoryStep struct {
	HistoryEntry
	Push bool
	Do   HistoryDo
	Go   int     // for HistoryGo
	Y    float64 // how far down the page was, before a Push
}

// HistoryDo is what a HistoryStep does if it changes no entry's address.
type HistoryDo int

const (
	HistoryGo      HistoryDo = iota + 1 // go to the entry Key, or Go entries on, back if negative
	HistoryAt                           // the page is at its entry Key, whatever it was told
	HistoryNav                          // Nav is the state of the entry
	HistoryRestore                      // scroll to where the page was at the entry
	HistoryManual                       // Manual is that of the entry
)

// TakeSteps are the page's steps since the last call.
func (p *Page) TakeSteps() []HistoryStep {
	steps := p.steps
	p.steps = nil
	return steps
}

// ScrollsItself reports whether the page has come back to an entry whose script
// restores the scroll position: its fragment says nothing then.
func (p *Page) ScrollsItself() bool { return p.ScrollFree && p.cameBack() }

// cameBack reports whether the page was at its entry before.
func (p *Page) cameBack() bool {
	return p.history != nil && (p.history.Type == "traverse" || p.history.Type == "reload")
}

// scrolledBefore is where the page was scrolled to at its entry.
func (p *Page) scrolledBefore() (at [2]float64) {
	if h := p.history; h != nil && h.At < len(h.Entries) {
		at = h.Entries[h.At].Scrolled
	}
	return at
}

// historyNow is what the page's scripting knows of the history, nil if the page
// has one of its own.
func (p *Page) historyNow() any {
	if p.history == nil {
		return nil
	}
	h := *p.history
	of := func(l []HistoryEntry) [][6]string {
		out := make([][6]string, len(l))
		for i, e := range l {
			out[i] = [6]string{e.URL, e.State, e.Key, e.ID, e.Nav, map[bool]string{false: "auto", true: "manual"}[e.Manual]}
		}
		return out
	}
	now := map[string]any{"before": h.Before, "after": h.After, "at": h.At, "entries": of(h.Entries), "back": of(h.Back), "forward": of(h.Forward), "type": h.Type}
	if h.From != nil {
		now["from"] = of([]HistoryEntry{*h.From})[0]
	}
	b, err := json.Marshal(now)
	if err != nil {
		return nil
	}
	return string(b)
}

// Traverse makes the page the i-th of its entries, at the address to, as Back
// and Forward do within a document. user is for a step that the user takes. If
// a script prevents it or puts it off, a HistoryAt says where the page is.
func (p *Page) Traverse(i int, to string, user bool) {
	if p.Runtime == nil {
		p.moveTo(to)
		return
	}
	if p.iframeDepth == 0 && p.history != nil {
		p.joint.went(i - p.entryAt())
	}
	_, _ = p.Runtime.Call("__traverse", i, user)
}

// entryAt is which of its entries the page is at.
func (p *Page) entryAt() int {
	v, _ := p.Runtime.Call("__entryAt")
	return toIntAny(v)
}

// TraverseAway tells the page's scripts that the tab is about to go to an entry
// of another document of the site.
func (p *Page) TraverseAway(to HistoryEntry, user bool) {
	if p.Runtime != nil {
		_, _ = p.Runtime.Call("__traverseAway", to.Key, to.URL, user)
	}
}

// HoldsScroll reports whether a script does the scrolling after a step to an
// entry, or has it done later with a HistoryRestore.
func (p *Page) HoldsScroll() bool { return p.holdScroll }

// leads asks the page's scripts about what n, a link or a form, leads to. They
// may prevent it, or do it themselves: then it reports true.
func (p *Page) leads(to string, n *dom.Node, form, submitter *dom.Node, download *string) bool {
	if p.Runtime == nil || p.JSDOM == nil {
		return false
	}
	id := func(n *dom.Node) int {
		if n == nil {
			return 0
		}
		return p.JSDOM.ID(n)
	}
	var name any
	if download != nil {
		name = *download
	}
	v, err := p.Runtime.Call("__leads", to, id(n), p.active(), id(form), id(submitter), name)
	return err == nil && v == true
}

// moveTo changes the page's address.
func (p *Page) moveTo(next string) {
	if next == "" || next == p.URL {
		return
	}
	if p.cameFrom == nil {
		p.cameFrom = p.documentURL()
	}
	p.URL = next
	if p.win != nil {
		p.win.moved(p)
	}
	if u, err := url.Parse(next); err == nil && u.Scheme != "about" {
		p.readBase(u)
	}
	p.URLDirty = true
}

// GoToFragment shows what the address to means if it is in the page's document.
func (p *Page) GoToFragment(to string) (y *float64, ok bool) {
	frag, same := sameDocFragment(p.URL, strings.TrimSpace(to))
	if !same {
		return nil, false
	}
	if at, ok := p.goToFragment(frag, nil); ok {
		y = &at
	}
	return y, true
}

// manual is whether a script of the entry the page is at restores the scroll position.
func (h *History) manual() bool {
	return h != nil && h.At < len(h.Entries) && h.Entries[h.At].Manual
}
