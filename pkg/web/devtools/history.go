package devtools

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"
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
	Register("Inspector", func(*Session) Part { // which tells of a target that has crashed
		none := func(*Call) (any, error) { return nil, nil }
		return Part{Commands: Commands{"enable": none, "disable": none}}
	})
	Join("Browser", func(s *Session) Part { return Part{Commands: Commands{"getVersion": s.version}} })
	Join("Network", func(s *Session) Part { return Part{Commands: Commands{"clearBrowserCache": s.forgetCache}} })
	Join("Performance", newPerformance)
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
	if s.page == nil {
		return nil, errInternal
	}
	version, agent := "", s.page.UserAgent()
	if m := s.page.Mode(); m != nil {
		version = m.Get("browser_identity.version")
	}
	if version == "" {
		_, version, _ = strings.Cut(agent, "Chrome/")
		version, _, _ = strings.Cut(version, " ")
	}
	major, _, _ := strings.Cut(version, ".")
	js := map[string]string{"162": "16.2.67"}[major] // V8's v8-version.h
	if js == "" && len(major) > 1 {
		js = major[:len(major)-1] + "." + major[len(major)-1:]
	}
	return map[string]any{"protocolVersion": "1.3", "product": "Chrome/" + version, "revision": "@" + strings.Repeat("0", 40), "userAgent": agent, "jsVersion": js}, nil
}

func (s *Session) forgetCache(c *Call) (any, error) {
	if s.page == nil {
		return nil, nil
	}
	page, answer := s.page, c.Later()
	go func() { answer(nil, page.ForgetCache(context.Background())) }()
	return nil, nil
}

// performance has those of Chromium's metrics that are known here.
type performance struct {
	s  *Session
	on bool
}

func newPerformance(s *Session) Part {
	p := &performance{s: s}
	return Part{Commands: Commands{
		"enable":  func(*Call) (any, error) { p.on = true; return nil, nil },
		"disable": func(*Call) (any, error) { p.on = false; return nil, nil },
		"getMetrics": func(*Call) (any, error) {
			l := []any{}
			add := func(name string, value float64) { l = append(l, map[string]any{"name": name, "value": value}) }
			if page := s.page; p.on && page != nil {
				add("Timestamp", Timestamp(time.Now()))
				documents, nodes := page.Counters()
				add("Documents", float64(documents))
				add("Frames", float64(len(page.Tree())))
				add("Nodes", float64(nodes))
				if page.Runtime != nil {
					add("JSHeapUsedSize", float64(page.Runtime.Size()))
				}
				for _, step := range page.Life() {
					if step.Name == "DOMContentLoaded" {
						add("DomContentLoaded", Timestamp(step.At))
					}
				}
			}
			return map[string]any{"metrics": l}, nil
		},
	}}
}
