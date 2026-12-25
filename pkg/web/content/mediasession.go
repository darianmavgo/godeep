package content

import (
	"context"
	"slices"
	"sync"
	"time"
)

// MediaKeys gives the keyboard's play, back and forward keys to the page whose
// sound began last, of all pages that have the same MediaKeys (Options). As in
// Chromium, a page counts from when it is heard with something longer than 5 s
// until that has ended, also while it is paused.
type MediaKeys struct {
	mu    sync.Mutex
	pages []keyedPage // the last one gets the keys
}

type keyedPage struct {
	p     *Page
	plays bool
}

// shortSound is how long something may be and not get the keys.
const shortSound = 5 * time.Second

// see notes whether p has something for the keys, whether that plays, and
// whether it has just begun.
func (k *MediaKeys) see(p *Page, has, plays, began bool) {
	if k == nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	i := slices.IndexFunc(k.pages, func(q keyedPage) bool { return q.p == p })
	switch {
	case i < 0 && has:
		k.pages = append(k.pages, keyedPage{p, plays})
	case i < 0:
	case !has || began:
		k.pages = slices.Delete(k.pages, i, i+1)
		if has {
			k.pages = append(k.pages, keyedPage{p, plays})
		}
	default:
		k.pages[i].plays = plays
	}
}

// Plays reports whether the page that gets the keys plays now, and whether
// there is one.
func (k *MediaKeys) Plays() (plays, ok bool) {
	if k == nil {
		return false, false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.pages) == 0 {
		return false, false
	}
	return k.pages[len(k.pages)-1].plays, true
}

// Press gives the page an action: "toggle", "nexttrack" or "previoustrack".
// It doesn't wait for the page, and reports whether there is one.
func (k *MediaKeys) Press(action string) bool {
	if k == nil {
		return false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.pages) == 0 {
		return false
	}
	p := k.pages[len(k.pages)-1].p
	p.spawn(func(context.Context) { p.Runtime.Post(func() { p.mediaKey(action) }) })
	return true
}

// mediaKey does what a key asks for: what the page has set for it with
// navigator.mediaSession, else play and pause go to what is heard.
func (p *Page) mediaKey(action string) {
	h := p.mediaEls
	if h == nil {
		return // it was closed meanwhile
	}
	var keyed []int
	plays := false
	for id, pl := range h.players {
		if pl.keyed {
			keyed = append(keyed, id)
			plays = plays || !pl.paused
		}
	}
	if len(keyed) == 0 {
		return
	}
	if action == "toggle" {
		if action = "play"; plays {
			action = "pause"
		}
	}
	if has, err := p.Runtime.Call("__mediaHas", action); err == nil && has == true {
		p.use1() // it counts as a click, for the page itself
		_, _ = p.Runtime.Call("__mediaAct", action)
		return
	}
	if action != "play" && action != "pause" {
		return
	}
	slices.Sort(keyed)
	for _, id := range keyed {
		if h.players[id] != nil { // no event's script closed it
			p.fireMedia(h, id, "session", action)
		}
	}
}

// keyMedia tells MediaKeys what the page has after a tick.
func (p *Page) keyMedia(h *mediaHost) {
	if p.mediaKeys == nil {
		return
	}
	has, plays, began := false, false, false
	for _, pl := range h.players {
		pl.mu.Lock()
		on := !pl.paused && !pl.ended && pl.running
		heard := pl.audible()
		long := pl.duration < 0 || pl.duration > shortSound
		pl.mu.Unlock()
		switch {
		case pl.ended:
			pl.keyed = false
		case on && heard && long && !pl.keyed:
			pl.keyed, began = true, true
		case on && pl.keyed && !heard: // muted
			pl.keyed = false
		}
		if pl.keyed {
			began = began || !pl.paused && pl.keyPaused // it goes on
			pl.keyPaused = pl.paused
			has, plays = true, plays || !pl.paused
		}
	}
	if s := (mediaKeyed{has, plays}); began || s != p.mediaKeyed {
		p.mediaKeyed = s
		p.mediaKeys.see(p, has, plays, began)
	}
}

type mediaKeyed struct{ has, plays bool }
