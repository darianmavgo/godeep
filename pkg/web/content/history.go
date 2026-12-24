package content

import (
	"encoding/json"
	"net/url"
	"strings"
)

// HistoryEntry is a step of the tab's history: an address, and the state that
// the page's script gave it (history.pushState), as text.
type HistoryEntry struct {
	URL, State string
}

// History is what a page is to know of its tab's history. The entries around
// its own that belong to the same document follow each other: a step between
// them loads nothing.
type History struct {
	Before, After int // how many entries of other documents there are
	Entries       []HistoryEntry
	At            int // which of them the page is
}

// HistoryStep is something that the page does to the tab's history: it adds the
// entry (Push), puts it in the place of the one it is at, or goes Go entries on.
type HistoryStep struct {
	HistoryEntry
	Push bool
	Go   int     // back if negative; if it isn't 0 the rest doesn't count
	Y    float64 // how far down the page was, before a Push
}

// TakeSteps are the page's steps since the last call.
func (p *Page) TakeSteps() []HistoryStep {
	steps := p.steps
	p.steps = nil
	return steps
}

// historyNow is what the page's scripting knows of the history, nil if the page
// has one of its own.
func (p *Page) historyNow() any {
	if p.history == nil {
		return nil
	}
	h := *p.history
	entries := make([][2]string, len(h.Entries))
	for i, e := range h.Entries {
		entries[i] = [2]string{e.URL, e.State}
	}
	b, err := json.Marshal(map[string]any{"before": h.Before, "after": h.After, "at": h.At, "entries": entries})
	if err != nil {
		return nil
	}
	return string(b)
}

// Traverse makes the page the i-th of its entries, at the address to, as Back
// and Forward do within a document.
func (p *Page) Traverse(i int, to string) {
	p.moveTo(to)
	if p.Runtime != nil {
		_, _ = p.Runtime.Call("__traverse", i)
	}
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
	if u, err := url.Parse(next); err == nil {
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
	if at, ok := p.goToFragment(frag); ok {
		y = &at
	}
	return y, true
}
