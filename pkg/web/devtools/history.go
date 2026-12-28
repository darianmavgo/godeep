package devtools

import (
	"cmp"
	"context"
	"errors"
)

// The history of the tab, the browser itself, and small commands of several domains.

// HistoryEntry is a place in the history of a tab.
type HistoryEntry struct {
	ID         int    `json:"id"` // stays its own while it is there
	URL        string `json:"url"`
	Typed      string `json:"userTypedURL"` // "": a page led there
	Title      string `json:"title"`
	Transition string `json:"transitionType"`
}

// Historian is a Target with a history. Both functions may be called from any goroutine;
// done is, too.
type Historian interface {
	History(done func(at int, entries []HistoryEntry))
	// Traverse goes to the entry with the ID, and tells done whether there is one.
	Traverse(id int, done func(found bool))
	// Forget leaves only the entry of the page that is shown. It tells done false if
	// there is none, or another is being loaded.
	Forget(done func(ok bool))
}

func init() {
	Join("Page", func(s *Session) Part {
		return Part{Commands: Commands{"getNavigationHistory": s.history, "navigateToHistoryEntry": s.traverse, "resetNavigationHistory": s.forgetHistory, "bringToFront": s.toFront}}
	})
	Join("Browser", func(s *Session) Part {
		return Part{Commands: Commands{"getVersion": s.version, "getWindowForTarget": s.window}}
	})
	Join("Network", func(s *Session) Part { return Part{Commands: Commands{"clearBrowserCache": s.forgetCache}} })
}

// window is getWindowForTarget. Gomium's windows have no numbers.
func (s *Session) window(c *Call) (any, error) {
	if b := s.whole(); b != nil {
		return b.window(c)
	}
	if c.Page == nil {
		return nil, errors.New("No web contents in the target")
	}
	if w, ok := s.target.(Whole); ok && s.seat != nil && w.Browser() != nil {
		return s.placer(c, func(h Placer) (any, error) {
			p, ok := h.WindowOf(0, s.seat)
			if !ok {
				return nil, ErrNoWindow
			}
			return map[string]any{"windowId": p.ID, "bounds": p.bounds()}, nil
		})
	}
	a := c.Page.Place()
	return map[string]any{"windowId": 1, "bounds": map[string]any{"left": int(a.X), "top": int(a.Y), "width": int(a.W), "height": int(a.H), "windowState": "normal"}}, nil
}

func (s *Session) history(c *Call) (any, error) {
	result := func(at int, l []HistoryEntry) (any, error) {
		return map[string]any{"currentIndex": at, "entries": l}, nil
	}
	h, ok := s.target.(Historian)
	if !ok {
		if s.page == nil {
			return nil, errors.New("Not attached to an active page")
		}
		return result(0, []HistoryEntry{{ID: 1, URL: s.page.URL, Typed: s.page.URL, Title: s.page.Title, Transition: "typed"}})
	}
	answer := c.Later()
	h.History(func(at int, l []HistoryEntry) { answer(result(at, l)) })
	return nil, nil
}

// steps goes that far in the tab's history, if it goes on there, as the buttons at the side
// of a mouse do.
func steps(h Historian, by int, done func()) {
	h.History(func(at int, l []HistoryEntry) {
		if at += by; at >= 0 && at < len(l) {
			h.Traverse(l[at].ID, func(bool) { done() })
			return
		}
		done()
	})
}

func (s *Session) forgetHistory(c *Call) (any, error) {
	h, ok := s.target.(Historian)
	if !ok {
		return nil, nil // it has one entry
	}
	answer := c.Later()
	h.Forget(func(ok bool) {
		if ok {
			answer(nil, nil)
		} else {
			answer(nil, errors.New("History cannot be pruned"))
		}
	})
	return nil, nil
}

func (s *Session) toFront(*Call) (any, error) {
	if f, ok := s.target.(Fronter); ok {
		f.Front()
	}
	return nil, nil
}

func (s *Session) traverse(c *Call) (any, error) {
	var in struct {
		ID int `json:"entryId"`
	}
	if err := cmp.Or(need(c, "entryId"), c.Bind(&in)); err != nil {
		return nil, err
	}
	none := invalid("No entry with passed id")
	h, ok := s.target.(Historian)
	if !ok {
		return nil, none
	}
	answer := c.Later()
	h.Traverse(in.ID, func(found bool) {
		if found {
			answer(nil, nil)
		} else {
			answer(nil, none)
		}
	})
	return nil, nil
}

func (s *Session) version(*Call) (any, error) {
	var i Identity
	switch b := s.whole(); {
	case b != nil:
		i = b.Identity()
	case s.page == nil:
		return nil, errInternal
	default:
		i = IdentityOf(s.page.Mode(), s.page.UserAgent())
	}
	return map[string]any{"protocolVersion": "1.3", "product": i.Product, "revision": i.Revision, "userAgent": i.UserAgent, "jsVersion": i.V8}, nil
}

func (s *Session) forgetCache(c *Call) (any, error) {
	if s.page == nil {
		return nil, nil
	}
	page, answer := s.page, c.Later()
	go func() { answer(nil, page.ForgetCache(context.Background())) }()
	return nil, nil
}
