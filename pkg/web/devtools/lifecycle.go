package devtools

import (
	"cmp"
	"errors"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// How far the loads of the page and of its frames are (Page.lifecycleEvent; frames.go has
// the other events), and Page.navigate, whose answer names the document that comes.

func init() { Join("Page", newLifecycle) }

type lifecycle struct {
	s    *Session
	stop func() // of the page's steps
	deaf func() // ends listening to requests

	mu      sync.Mutex
	told    bool // setLifecycleEventsEnabled
	page    *content.Page
	main    *stages
	frames  []*stages                              // as they came
	early   map[*content.Page][]*content.FrameStep // of pages that the tab doesn't show yet
	keeps   bool                                   // those of page too, until the client knows its worlds
	going   *going
	inside  map[string]*going // the same as going for its frames, by their ids
	holds   string            // the request whose page the commands wait for
	watches bool              // the page's steps are told, and these were there before
	steps   []content.LifeStep
	begun   map[string]bool // see begins
}

// stages is how far a document is, that of the page or of a frame.
type stages struct {
	l             *lifecycle
	frame, loader string
	steps         []content.LifeStep
	pending       map[string]bool // the requests that are open
	quiet         [2]quiet
	over          bool // another document has come
}

// quiet is a time in which a document asks for little: at most most requests at once.
type quiet struct {
	name  string
	most  int
	since time.Time
	done  bool
}

// becomesPage reports whether e is for a page to show. Page.navigate is answered when it is
// shown then, so that the commands that follow are for it, as Chromium has them wait for it.
func becomesPage(e *fetch.Answered) bool {
	kind, _, _ := strings.Cut(strings.ToLower(e.Header.Get("Content-Type")), ";")
	how, _, _ := strings.Cut(strings.ToLower(e.Header.Get("Content-Disposition")), ";")
	switch kind = strings.TrimSpace(kind); {
	case e.Status == 204 || e.Status == 205 || strings.TrimSpace(how) == "attachment":
		return false
	}
	return kind == "text/html" || kind == "application/xhtml+xml" || kind == "text/plain"
}

// quietFor is how long that has to last (IdlenessDetector).
const quietFor = 500 * time.Millisecond

// going is a Page.navigate without an answer yet.
type going struct {
	address, id string
	why         string // it failed: the page that says so is still to come
	answer      func(any, error)
}

// frameGoes is told of what becomes of a frame that Page.navigate sent somewhere, with mu.
func (l *lifecycle) frameGoes(t *content.FrameStep) {
	g := l.inside[t.Frame]
	if g == nil {
		return
	}
	switch t.Event {
	case "frameStartedNavigating":
		g.id = t.Loader
	case "frameNavigated", "frameDetached": // the latter if it is another target's from now on
		delete(l.inside, t.Frame)
		failed := ""
		if t.Event == "frameNavigated" {
			g.id = t.Info.Loader
		} else if t.Why == "remove" {
			failed = "net::ERR_ABORTED"
		}
		l.s.give(func(*content.Page) { g.answer(l.went(t.Frame, g.id, failed)) }, false) // once the client has been told
	}
}

// frameArrived is arrived for a frame of another site.
func (l *lifecycle) frameArrived() {
	frame := l.s.FrameID()
	l.mu.Lock()
	g := l.inside[frame]
	delete(l.inside, frame)
	l.mu.Unlock()
	if g != nil {
		g.answer(l.went(frame, l.s.LoaderID(), ""))
	}
}

// taken is for an answer that no page comes of: there is none, or it is to be kept as a file.
func (l *lifecycle) taken(frame string, e *fetch.Answered) (any, error) {
	return map[string]any{"frameId": frame, "loaderId": e.ID, "errorText": "net::ERR_ABORTED", "isDownload": e.Status != 204 && e.Status != 205}, nil
}

func (l *lifecycle) went(frame, loader, failed string) (any, error) {
	m := map[string]any{"frameId": frame, "isDownload": false}
	if loader != "" { // it is while another one comes before it has begun
		m["loaderId"] = loader
	}
	if failed != "" {
		m["errorText"] = failed
	}
	return m, nil
}

// navigateFrame is navigate for a frame in the page.
func (l *lifecycle) navigateFrame(c *Call, p *content.Page, frame, address string) (any, error) {
	l.listen()
	l.mu.Lock()
	before := l.inside[frame]
	if l.inside == nil {
		l.inside = map[string]*going{}
	}
	g := &going{address: address, answer: c.Later()}
	l.inside[frame] = g
	l.mu.Unlock()
	if before != nil {
		before.answer(l.went(frame, before.id, "net::ERR_ABORTED"))
	}
	loader, found := "", false
	if p != nil {
		loader, found = p.GoFrame(frame, address)
	}
	l.mu.Lock()
	if g.id == "" {
		g.id = loader
	}
	l.mu.Unlock()
	if !found || loader == "" { // the latter: to another part of its page
		l.mu.Lock()
		if l.inside[frame] == g {
			delete(l.inside, frame)
		}
		l.mu.Unlock()
	}
	if !found {
		g.answer(nil, errors.New("No frame with given id found"))
	} else if loader == "" {
		g.answer(l.went(frame, "", ""))
	}
	return nil, nil
}

func newLifecycle(s *Session) Part {
	l := &lifecycle{s: s}
	l.main = l.document(s.FrameID(), s.LoaderID(), nil)
	if s.page != nil {
		l.of(s.page, false)
	}
	s.arrives, s.begins, s.upTo = l.arrived, l.begins, l.upTo
	return Part{
		Commands: Commands{
			"disable":                   func(*Call) (any, error) { l.quietly(); return nil, nil },
			"setLifecycleEventsEnabled": l.enable,
			"navigate":                  l.navigate,
		},
		Page: l.shows,
		Close: func() {
			if l.deaf != nil {
				l.deaf()
			}
			if l.stop != nil {
				l.stop()
			}
			l.mu.Lock()
			l.forget()
			l.mu.Unlock()
		},
	}
}

// begins tells of the first step of a document, before Page.frameNavigated tells that it is
// there. The rest comes when l itself hears of it.
func (l *lifecycle) begins(frame, loader string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.told {
		l.document(frame, loader, nil).event(content.LifeStep{Name: "init", At: time.Now()})
		if l.begun == nil {
			l.begun = map[string]bool{}
		}
		l.begun[loader] = true
	}
}

// listen has requests and the frames' steps told to l from the first command on that needs them.
func (l *lifecycle) listen() {
	if l.deaf == nil {
		l.deaf = l.s.target.Watch().Listen(l.step)
	}
}

func (l *lifecycle) quietly() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.told = false
}

// document is another one in a frame. Requests that are open stay so.
func (l *lifecycle) document(frame, loader string, pending map[string]bool) *stages {
	if pending == nil {
		pending = map[string]bool{}
	}
	return &stages{l: l, frame: frame, loader: loader, pending: pending, quiet: [2]quiet{{name: "networkAlmostIdle", most: 2}, {name: "networkIdle"}}}
}

// forget ends what is awaited of the page and its frames, with mu.
func (l *lifecycle) forget() {
	l.main.over = true
	for _, d := range l.frames {
		d.over = true
	}
	l.frames = nil
}

func (d *stages) event(step content.LifeStep) {
	d.l.s.Event("Page.lifecycleEvent", map[string]any{"frameId": d.frame, "loaderId": d.loader, "name": step.Name, "timestamp": Timestamp(step.At)})
}

// enable tells of the steps that the documents have come to, too.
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
	l.told = false
	if !in.Enabled {
		return nil, nil
	}
	if l.page != nil {
		l.known(l.page)
	}
	l.told = true
	if c.Page != nil {
		if i, ok := c.Page.Tab(); ok && i.Goes {
			return nil, nil // the page only stands in for the one that a new tab goes to
		}
	}
	for _, d := range append([]*stages{l.main}, l.frames...) {
		for _, s := range d.steps {
			if s.Name != "init" {
				d.event(s)
			}
		}
	}
	return nil, nil
}

// known adds the frames in p that came before l listened, with mu.
func (l *lifecycle) known(p *content.Page) {
	p.FrameTree(func(i content.FrameInfo, sub *content.Page) {
		if l.framed(i.ID) == nil {
			d := l.document(i.ID, i.Loader, nil)
			l.frames = append(l.frames, d)
			var steps []content.LifeStep
			if sub != nil {
				steps = sub.Life()
			}
			if len(steps) == 0 { // an empty one is there with its element
				if at, ok := l.main.at("commit"); ok {
					steps = []content.LifeStep{{Name: "commit", At: at}, {Name: "DOMContentLoaded", At: at}, {Name: "load", At: at}}
				}
			}
			for _, s := range steps {
				d.step(s)
			}
			d.look(time.Now())
		}
		if sub != nil {
			l.known(sub)
		}
	})
}

func (l *lifecycle) framed(id string) *stages {
	if i := slices.IndexFunc(l.frames, func(d *stages) bool { return d.frame == id }); i >= 0 {
		return l.frames[i]
	}
	return nil
}

// of has l follow p, with then once its worlds are told.
func (l *lifecycle) of(p *content.Page, then bool) {
	if l.stop != nil {
		l.stop()
		l.stop = nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.forget()
	l.watches, l.steps = false, nil
	was, loader := l.main, l.s.LoaderID()
	l.main, l.page = l.document(l.s.FrameID(), loader, was.pending), p
	if l.early = map[*content.Page][]*content.FrameStep{p: l.early[p]}; p == nil {
		l.early, l.keeps = nil, false
		return
	}
	d := l.main
	if l.told && !kept(p) && !l.begun[loader] {
		d.event(content.LifeStep{Name: "init", At: time.Now()})
	}
	delete(l.begun, loader)
	if l.keeps = then; then {
		l.s.then = append(l.s.then, func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.main == d {
				l.catchUp(p, d)
			}
		})
		return
	}
	l.catchUp(p, d)
}

// upTo tells what the page did until t, which the client has just been told of.
func (l *lifecycle) upTo(t *content.FrameStep) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p := l.page
	if !l.keeps || kept(p) || !slices.Contains(l.early[p], t) {
		return
	}
	if !l.watches {
		l.watch(p, l.main)
	}
	for over := false; !over; {
		first := l.early[p][0]
		over = first == t
		l.early[p] = l.early[p][1:]
		l.replay(first)
	}
}

// watch has l told of the steps of p, whose document is d. Those that it has come to are l.steps
// then. It has mu.
func (l *lifecycle) watch(p *content.Page, d *stages) {
	l.watches = true
	l.steps, l.stop = p.WatchLife(func(s content.LifeStep) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if !d.over {
			d.step(s)
		}
	})
}

// replay tells of t, and before it of the page's own steps until then, with mu.
func (l *lifecycle) replay(t *content.FrameStep) {
	upTo := map[string]string{"domContentEventFired": "DOMContentLoaded", "loadEventFired": "load"}[t.Event]
	for len(l.steps) > 0 && (l.steps[0].At.Before(t.At) || l.steps[0].Name == upTo) {
		l.main.step(l.steps[0])
		l.steps = l.steps[1:]
	}
	l.inFrame(t)
}

// catchUp tells what is left of what p, whose document is d, did before l followed it, with mu.
func (l *lifecycle) catchUp(p *content.Page, d *stages) {
	if !l.watches {
		l.watch(p, d)
	}
	early := l.early[p]
	l.early, l.keeps, l.watches = nil, false, false
	if told := l.told; kept(p) { // the client has heard all this
		l.told = false
		defer func() { l.told = told }()
		for i := range d.quiet {
			d.quiet[i].done = true
		}
	}
	for _, t := range early { // among the page's own, in the order that they came
		l.replay(t)
	}
	steps := l.steps
	l.steps = nil
	for _, s := range steps {
		d.step(s)
	}
}

func (l *lifecycle) shows(p *content.Page) {
	l.of(p, true)
	l.mu.Lock()
	left := l.inside
	l.inside = nil
	l.mu.Unlock()
	for frame, g := range left {
		g.answer(l.went(frame, g.id, "net::ERR_ABORTED"))
	}
}

// arrived answers Page.navigate, which Chromium does before it tells of anything in the page.
func (l *lifecycle) arrived() {
	if _, frame := l.s.target.(inspected); frame {
		l.frameArrived()
		return
	}
	l.mu.Lock()
	g := l.going
	l.going = nil
	l.mu.Unlock()
	switch {
	case g == nil:
	case g.why != "":
		g.answer(l.stays(g.id, g.why, false))
	case l.s.page != nil && l.s.page.Failure != nil && l.s.root.whole() != nil: // of an address that nobody was asked for
		g.answer(l.stays(l.s.LoaderID(), errorText(l.s.page.Failure), false))
	default:
		g.answer(l.gone(l.s.LoaderID()))
	}
}

// inFrame is told of what becomes of a frame in the page shown, with mu.
func (l *lifecycle) inFrame(t *content.FrameStep) {
	d := l.framed(t.Frame)
	begins := func(loader string, pending map[string]bool) {
		now := l.document(t.Frame, loader, pending)
		if d == nil {
			l.frames = append(l.frames, now)
		} else {
			d.over = true
			l.frames[slices.Index(l.frames, d)] = now
		}
		now.add(content.LifeStep{Name: "init", At: t.At}, !l.begun[loader])
		delete(l.begun, loader)
		d = now
	}
	switch t.Event {
	case "frameAttached": // with an empty document
		begins(cmp.Or(t.Loader, fetch.NewDocumentID()), nil)
	case "frameNavigated":
		var pending map[string]bool
		if d != nil {
			pending = d.pending
		}
		begins(t.Info.Loader, pending)
		d.step(content.LifeStep{Name: "commit", At: t.At})
	case "frameDetached":
		if d != nil {
			d.over = true
			l.frames = slices.DeleteFunc(l.frames, func(o *stages) bool { return o == d })
		}
	case content.FrameLife:
		if d == nil || d.loader != t.Loader {
			return
		}
		if _, ok := d.at(t.Why); !ok || t.Why == "init" {
			d.step(content.LifeStep{Name: t.Why, At: t.At})
		}
	}
}

// step is told of a step, in order, with mu.
func (d *stages) step(s content.LifeStep) {
	if s.Name == "init" { // a script writes the document anew
		d.steps = nil
		for i := range d.quiet {
			d.quiet[i].since, d.quiet[i].done = time.Time{}, false
		}
	}
	if s.Name == "firstContentfulPaint" {
		d.add(content.LifeStep{Name: "firstMeaningfulPaintCandidate", At: s.At}, true)
	}
	d.add(s, s.Name != "commit") // Chromium only tells of that later
	if s.Name == "DOMContentLoaded" {
		d.look(s.At)
	}
}

func (d *stages) add(s content.LifeStep, tell bool) {
	d.steps = append(d.steps, s)
	if tell && d.l.told {
		d.event(s)
	}
}

func (d *stages) at(name string) (time.Time, bool) {
	i := slices.IndexFunc(d.steps, func(s content.LifeStep) bool { return s.Name == name })
	if i < 0 {
		return time.Time{}, false
	}
	return d.steps[i].At, true
}

// look sees whether it is quiet since now, or has been for long enough, with mu.
func (d *stages) look(now time.Time) {
	if _, ok := d.at("DOMContentLoaded"); !ok || d.over {
		return
	}
	for i := range d.quiet {
		q := &d.quiet[i]
		switch {
		case q.done:
		case len(d.pending) > q.most:
			q.since = time.Time{}
		case q.since.IsZero():
			q.since = now
			time.AfterFunc(max(0, time.Until(now.Add(quietFor)))+time.Millisecond, func() {
				d.l.mu.Lock()
				defer d.l.mu.Unlock()
				d.look(time.Now())
			})
		case now.Sub(q.since) >= quietFor:
			q.done = true
			d.add(content.LifeStep{Name: q.name, At: q.since}, true)
			if paint, ok := d.at("firstMeaningfulPaintCandidate"); ok && q.most > 0 {
				d.add(content.LifeStep{Name: "firstMeaningfulPaint", At: paint}, true)
			}
		}
	}
}

// step is told of the tab's requests and frames.
func (l *lifecycle) step(step any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	g := l.going
	switch e := step.(type) {
	case *content.FrameStep:
		l.frameGoes(e)
		switch {
		case e.Of == l.page && !l.keeps:
			l.inFrame(e)
		case l.told || l.keeps && e.Of == l.page:
			if l.early == nil {
				l.early = map[*content.Page][]*content.FrameStep{}
			}
			l.early[e.Of] = append(l.early[e.Of], e)
		}
	case *fetch.Sent:
		d := l.main
		if e.Frame != "" {
			if d = l.framed(e.Frame); d == nil {
				return
			}
		}
		d.pending[e.ID] = true
		if g != nil && g.id == "" && e.Frame == "" && e.Kind == "document" && e.URL == g.address {
			g.id = e.ID
		}
		if _, frame := l.s.target.(inspected); frame && e.Frame == "" && e.Kind == "document" { // it may end before GoFrame returns
			if g := l.inside[l.s.FrameID()]; g != nil && g.id == "" && e.URL == g.address {
				g.id = e.ID
			}
		}
		d.look(e.At)
	case *fetch.Answered:
		if g != nil && g.id == e.ID && (e.Status < 300 || e.Status > 399 || e.Header.Get("Location") == "") && !becomesPage(e) {
			l.going = nil
			if saved := saves(e); saved || e.Status == 204 || e.Status == 205 { // which leave the page as it is
				g.answer(l.stays(e.ID, "net::ERR_ABORTED", saved))
				break
			}
			l.s.keepsFor()
			l.holds = e.ID
			g.answer(l.gone(e.ID))
		}
		if e.Status < 300 && !becomesPage(e) {
			for frame, g := range l.inside {
				if g.id == e.ID {
					delete(l.inside, frame)
					g.answer(l.taken(frame, e))
				}
			}
		}
	case *fetch.Ended:
		for frame, g := range l.inside {
			if g.id == e.ID && e.Err != nil {
				delete(l.inside, frame)
				g.answer(l.went(frame, e.ID, errorText(e.Err)))
			}
		}
		if e.Err != nil && e.ID == l.holds {
			l.s.resumes()
		}
		if g != nil && g.id == e.ID && e.Err != nil {
			why := errorText(e.Err)
			if why != "net::ERR_ABORTED" && l.s.root.whole() != nil {
				g.why = why
				break
			}
			l.going = nil
			l.s.target.Do(func(*content.Page) { g.answer(l.stays(e.ID, why, false)) }) // after what others say of the request
		}
		for _, d := range append([]*stages{l.main}, l.frames...) {
			if d.pending[e.ID] {
				delete(d.pending, e.ID)
				d.look(e.At)
			}
		}
	}
}

// saves reports whether e is for a file and not for the tab.
func saves(e *fetch.Answered) bool {
	kind, _, _ := strings.Cut(strings.ToLower(e.Header.Get("Content-Type")), ";")
	how, _, _ := strings.Cut(strings.ToLower(e.Header.Get("Content-Disposition")), ";")
	return strings.TrimSpace(how) == "attachment" || strings.TrimSpace(kind) == "application/octet-stream"
}

// stays is the answer when no page comes of it.
func (l *lifecycle) stays(loader, why string, saved bool) (any, error) {
	return map[string]any{"frameId": l.s.FrameID(), "loaderId": loader, "errorText": why, "isDownload": saved}, nil
}

func (l *lifecycle) gone(loader string) (any, error) {
	return map[string]any{"frameId": l.s.FrameID(), "loaderId": loader, "isDownload": false}, nil
}

var referrerPolicies = []string{"noReferrer", "noReferrerWhenDowngrade", "origin", "originWhenCrossOrigin", "sameOrigin", "strictOrigin", "strictOriginWhenCrossOrigin", "unsafeUrl"}

func (l *lifecycle) navigate(c *Call) (any, error) {
	var in struct {
		URL        string  `json:"url"`
		FrameID    string  `json:"frameId"`
		Transition string  `json:"transitionType"`
		Policy     *string `json:"referrerPolicy"`
		Referrer   string  `json:"referrer"`
	}
	if err := cmp.Or(need(c, "url"), c.Bind(&in)); err != nil {
		return nil, err
	}
	in.URL = fetch.FileAddress(in.URL)
	if at, err := content.NormalizeURL(in.URL); err == nil && fetch.SchemeOf(in.URL) != "" {
		in.URL = at
	}
	u, err := url.Parse(in.URL)
	if err != nil || u.Scheme == "" {
		return nil, &Error{Code: serverError, Message: "Cannot navigate to invalid URL"}
	}
	address := in.URL
	if u.Opaque == "" && u.Host+u.Path != "" { // without dots, and as it is asked for
		u = fetch.Resolve(u, u)
		address = u.String()
	}
	if in.FrameID != "" && in.FrameID != l.s.FrameID() {
		return l.navigateFrame(c, c.Page, in.FrameID, address)
	}
	if in.Policy != nil && !slices.Contains(referrerPolicies, *in.Policy) {
		return nil, invalid("Invalid referrerPolicy")
	}
	if in.Transition == "auto_subframe" || in.Transition == "manual_subframe" {
		return nil, invalid("Subframe transitionType cannot be used for a main frame")
	}
	if _, frame := l.s.target.(inspected); frame { // of another site: the page around it sends it
		return l.navigateFrame(c, l.s.from.page, l.s.FrameID(), address)
	}
	u.Fragment, u.RawFragment = "", ""
	if p := l.s.page; p != nil {
		at, _, _ := strings.Cut(p.URL, "#")
		if _, _, part := strings.Cut(address, "#"); part && at == u.String() { // the page tells the rest
			l.s.Event("Page.frameStartedNavigating", map[string]any{"frameId": l.s.FrameID(), "url": address, "loaderId": fetch.NewDocumentID(), "navigationType": "sameDocument"})
			l.s.target.Navigate(address)
			return map[string]any{"frameId": l.s.FrameID(), "isDownload": false}, nil
		}
	}
	switch strings.TrimSuffix(address, "/") {
	case "chrome://crash", "chrome://kill": // which do that to the page there is: no other one comes
		l.s.Event("Page.frameStartedLoading", map[string]any{"frameId": l.s.FrameID()})
		l.s.target.Navigate(address)
		return map[string]any{"frameId": l.s.FrameID(), "errorText": "net::ERR_ABORTED"}, nil
	}
	l.listen()
	l.mu.Lock()
	before := l.going
	l.going = &going{address: u.String(), answer: c.Later()}
	l.mu.Unlock()
	if before != nil {
		before.answer(map[string]any{"frameId": l.s.FrameID(), "loaderId": before.id, "errorText": "net::ERR_ABORTED", "isDownload": false}, nil)
	}
	stays := false
	if p := l.s.page; p != nil {
		at, _, _ := strings.Cut(p.URL, "#")
		stays = at == u.String()
	}
	if !stays {
		l.s.leaving.Load().begins(address)
	}
	if d := l.s.device; d != nil && d.time.clock != nil {
		d.time.clock.Soon()
	}
	if t, ok := l.s.target.(Referred); ok {
		if from := referrerOf(in.Referrer, in.Policy, u); from != "" {
			t.NavigateFrom(address, from)
			return nil, nil
		}
	}
	l.s.target.Navigate(address)
	return nil, nil
}

// referrerOf is what a page at from sends along to the address to, by the policy.
func referrerOf(from string, policy *string, to *url.URL) string {
	u, err := url.Parse(from)
	if from == "" || err != nil {
		return ""
	}
	by := ""
	if policy != nil {
		for _, c := range *policy {
			if c >= 'A' && c <= 'Z' {
				by += "-"
			}
			by += strings.ToLower(string(c))
		}
	}
	return fetch.ReferrerForPolicy(by, u, to)
}
