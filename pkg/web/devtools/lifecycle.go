package devtools

import (
	"cmp"
	"net/url"
	"slices"
	"sync"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// How far the page's load is (Page.lifecycleEvent, Page.loadEventFired and the like),
// and Page.navigate, whose answer names the document that comes.

func init() { Join("Page", newLifecycle) }

type lifecycle struct {
	s    *Session
	stop func() // of the page's steps
	deaf func() // ends listening to requests

	mu      sync.Mutex
	on      bool // Page.enable
	told    bool // setLifecycleEventsEnabled
	loader  string
	steps   []content.LifeStep
	turn    int // counts the pages
	pending map[string]bool
	quiet   [2]quiet
	going   *going
}

// quiet is a time in which the page asks for little: at most most requests at once.
type quiet struct {
	name  string
	most  int
	since time.Time
	done  bool
}

// quietFor is how long that has to last (IdlenessDetector).
const quietFor = 500 * time.Millisecond

// going is a Page.navigate without an answer yet.
type going struct {
	address, id string
	answer      func(any, error)
}

func newLifecycle(s *Session) Part {
	l := &lifecycle{s: s, pending: map[string]bool{}}
	if s.page != nil {
		l.of(s.page)
	}
	return Part{
		Commands: Commands{
			"enable":                    func(*Call) (any, error) { l.listen(); l.set(&l.on, true); return nil, nil },
			"disable":                   func(*Call) (any, error) { l.set(&l.on, false); l.set(&l.told, false); return nil, nil },
			"setLifecycleEventsEnabled": l.enable,
			"navigate":                  l.navigate,
		},
		Page: l.page,
		Close: func() {
			if l.deaf != nil {
				l.deaf()
			}
			if l.stop != nil {
				l.stop()
			}
			l.mu.Lock()
			l.turn++
			l.mu.Unlock()
		},
	}
}

// listen has requests told to l from the first command on that needs them.
func (l *lifecycle) listen() {
	if l.deaf == nil {
		l.deaf = l.s.target.Watch().Listen(l.request)
	}
}

func (l *lifecycle) set(what *bool, on bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	*what = on
}

func (l *lifecycle) event(step content.LifeStep) {
	l.s.Event("Page.lifecycleEvent", map[string]any{"frameId": l.s.FrameID(), "loaderId": l.loader, "name": step.Name, "timestamp": Timestamp(step.At)})
}

// enable tells of the steps that the page has come to, too.
func (l *lifecycle) enable(c *Call) (any, error) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := cmp.Or(need(c, "enabled"), c.Bind(&in)); err != nil {
		return nil, err
	}
	l.listen()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.told = in.Enabled; l.told {
		for _, s := range l.steps {
			l.event(s)
		}
	}
	return nil, nil
}

// of has l follow p.
func (l *lifecycle) of(p *content.Page) {
	if l.stop != nil {
		l.stop()
		l.stop = nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.turn++
	l.loader, l.steps = l.s.LoaderID(), nil
	l.quiet = [2]quiet{{name: "networkAlmostIdle", most: 2}, {name: "networkIdle"}}
	if p == nil {
		return
	}
	turn := l.turn
	steps, stop := p.WatchLife(func(s content.LifeStep) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if turn == l.turn {
			l.step(s)
		}
	})
	l.stop = stop
	if l.told {
		l.event(content.LifeStep{Name: "init", At: time.Now()})
	}
	for _, s := range steps {
		l.step(s)
	}
}

func (l *lifecycle) page(p *content.Page) {
	l.mu.Lock()
	on := l.on
	l.mu.Unlock()
	if on && p != nil {
		l.s.Event("Page.frameStartedLoading", map[string]any{"frameId": l.s.FrameID()})
	}
	l.of(p)
	l.mu.Lock()
	g := l.going
	l.going = nil
	l.mu.Unlock()
	if g != nil {
		g.answer(l.gone(l.s.LoaderID()))
	}
}

// step is told of a step, in order, with mu.
func (l *lifecycle) step(s content.LifeStep) {
	at := map[string]any{"timestamp": Timestamp(s.At)}
	if l.on {
		switch s.Name {
		case "DOMContentLoaded":
			l.s.Event("Page.domContentEventFired", at)
		case "load":
			l.s.Event("Page.loadEventFired", at)
		}
	}
	first := s.Name == "firstContentfulPaint"
	if first {
		l.add(content.LifeStep{Name: "firstMeaningfulPaintCandidate", At: s.At}, true)
	}
	l.add(s, s.Name != "commit") // Chromium only tells of that later
	if l.on && s.Name == "load" {
		l.s.Event("Page.frameStoppedLoading", map[string]any{"frameId": l.s.FrameID()})
	}
	if s.Name == "DOMContentLoaded" {
		l.look(s.At)
	}
}

func (l *lifecycle) add(s content.LifeStep, tell bool) {
	l.steps = append(l.steps, s)
	if tell && l.told {
		l.event(s)
	}
}

func (l *lifecycle) at(name string) (time.Time, bool) {
	i := slices.IndexFunc(l.steps, func(s content.LifeStep) bool { return s.Name == name })
	if i < 0 {
		return time.Time{}, false
	}
	return l.steps[i].At, true
}

// look sees whether it is quiet since now, or has been for long enough, with mu.
func (l *lifecycle) look(now time.Time) {
	if _, ok := l.at("DOMContentLoaded"); !ok {
		return
	}
	for i := range l.quiet {
		q := &l.quiet[i]
		switch {
		case q.done:
		case len(l.pending) > q.most:
			q.since = time.Time{}
		case q.since.IsZero():
			q.since = now
			turn := l.turn
			time.AfterFunc(max(0, time.Until(now.Add(quietFor)))+time.Millisecond, func() {
				l.mu.Lock()
				defer l.mu.Unlock()
				if turn == l.turn {
					l.look(time.Now())
				}
			})
		case now.Sub(q.since) >= quietFor:
			q.done = true
			l.add(content.LifeStep{Name: q.name, At: q.since}, true)
			if paint, ok := l.at("firstMeaningfulPaintCandidate"); ok && q.most > 0 {
				l.add(content.LifeStep{Name: "firstMeaningfulPaint", At: paint}, true)
			}
		}
	}
}

// request is told of the tab's requests.
func (l *lifecycle) request(step any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	g := l.going
	switch e := step.(type) {
	case *fetch.Sent:
		l.pending[e.ID] = true
		if g != nil && g.id == "" && e.Kind == "document" && e.URL == g.address {
			g.id = e.ID
		}
		l.look(e.At)
	case *fetch.Answered:
		if g != nil && g.id == e.ID && (e.Status < 300 || e.Status > 399 || e.Header.Get("Location") == "") {
			l.going = nil
			g.answer(l.gone(e.ID))
		}
	case *fetch.Ended:
		delete(l.pending, e.ID)
		if g != nil && g.id == e.ID && e.Err != nil {
			l.going = nil
			g.answer(map[string]any{"frameId": l.s.FrameID(), "loaderId": e.ID, "errorText": errorText(e.Err), "isDownload": false}, nil)
		}
		l.look(e.At)
	}
}

func (l *lifecycle) gone(loader string) (any, error) {
	return map[string]any{"frameId": l.s.FrameID(), "loaderId": loader, "isDownload": false}, nil
}

func (l *lifecycle) navigate(c *Call) (any, error) {
	var in struct {
		URL string `json:"url"`
	}
	if err := cmp.Or(need(c, "url"), c.Bind(&in)); err != nil {
		return nil, err
	}
	u, err := url.Parse(in.URL)
	if err != nil || u.Scheme == "" {
		return nil, &Error{Code: serverError, Message: "Cannot navigate to invalid URL"}
	}
	if (u.Scheme == "http" || u.Scheme == "https") && u.Path == "" {
		u.Path = "/"
	}
	u.Fragment, u.RawFragment = "", ""
	l.listen()
	l.mu.Lock()
	before := l.going
	l.going = &going{address: u.String(), answer: c.Later()}
	l.mu.Unlock()
	if before != nil {
		before.answer(map[string]any{"frameId": l.s.FrameID(), "loaderId": before.id, "errorText": "net::ERR_ABORTED", "isDownload": false}, nil)
	}
	l.s.target.Navigate(in.URL)
	return nil, nil
}
