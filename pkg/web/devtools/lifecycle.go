package devtools

import (
	"cmp"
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

	mu     sync.Mutex
	told   bool // setLifecycleEventsEnabled
	page   *content.Page
	main   *stages
	frames []*stages                              // as they came
	early  map[*content.Page][]*content.FrameStep // of pages that the tab doesn't show yet
	going  *going
	inside map[string]*going // of frames in the page
	shown  bool              // of is called for a page that comes, not for the one that is there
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

// saves reports whether e is for a file and not for the tab.
func saves(e *fetch.Answered) bool {
	kind, _, _ := strings.Cut(strings.ToLower(e.Header.Get("Content-Type")), ";")
	how, _, _ := strings.Cut(strings.ToLower(e.Header.Get("Content-Disposition")), ";")
	return strings.TrimSpace(how) == "attachment" || strings.TrimSpace(kind) == "application/octet-stream"
}

// quietFor is how long that has to last (IdlenessDetector).
const quietFor = 500 * time.Millisecond

// going is a Page.navigate without an answer yet.
type going struct {
	frame, address, id string
	failed             string // why it did, until the page that says so is there
	answer             func(any, error)
}

// leads reports whether a request for address can be that of g: the browser may have made it
// a safer one.
func (g *going) leads(address string) bool {
	bare := func(s string) string {
		s, _, _ = strings.Cut(s, "#")
		return strings.TrimPrefix(s, "http://")
	}
	if safe, ok := strings.CutPrefix(address, "https://"); ok && strings.HasPrefix(g.address, "http://") {
		address = safe
	}
	return bare(address) == bare(g.address)
}

func (g *going) ends(errorText string, download bool) {
	g.answer(map[string]any{"frameId": g.frame, "loaderId": g.id, "errorText": errorText, "isDownload": download}, nil)
}

// gets reports whether p is the page that g is for.
func (g *going) gets(p *content.Page) bool {
	switch {
	case p == nil:
		return false
	case p.Failure != nil:
		return g.failed != "" || g.id == "" && g.leads(p.URL)
	case p.Request() != "":
		return p.Request() == g.id
	}
	switch fetch.SchemeOf(p.URL) {
	case "http", "https", "data", "about", "file", "blob":
		return g.leads(p.URL)
	}
	return true // one of the browser's own may be at another address than was asked for
}

func newLifecycle(s *Session) Part {
	l := &lifecycle{s: s}
	l.main = l.document(s.FrameID(), s.LoaderID(), nil)
	if s.page != nil {
		l.of(s.page)
	}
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

// of has l follow p.
func (l *lifecycle) of(p *content.Page) {
	if l.stop != nil {
		l.stop()
		l.stop = nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.forget()
	was, loader := l.main, l.s.LoaderID()
	l.main, l.page = l.document(l.s.FrameID(), loader, was.pending), p
	early := l.early[p]
	l.early = nil
	if p == nil {
		return
	}
	d := l.main
	steps, stop := p.WatchLife(func(s content.LifeStep) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if !d.over {
			d.step(s)
		}
	})
	l.stop = stop
	if told := l.told; kept(p) { // the client has heard all this
		l.told = false
		defer func() { l.told = told }()
	}
	if l.told {
		d.event(content.LifeStep{Name: "init", At: time.Now()})
	}
	shown := l.shown && !kept(p)
	waits := false // once one step does, those after it do too
	tell := func(fn func()) {
		if !waits {
			fn()
			return
		}
		l.s.afterShown(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if !d.over {
				fn()
			}
		})
	}
	loaded := func(s content.LifeStep) {
		waits = waits || shown && (s.Name == "DOMContentLoaded" || s.Name == "load")
		tell(func() { d.step(s) })
	}
	for _, t := range early { // among the page's own, in the order that they came
		upTo := map[string]string{"domContentEventFired": "DOMContentLoaded", "loadEventFired": "load"}[t.Event]
		for len(steps) > 0 && (steps[0].At.Before(t.At) || steps[0].Name == upTo) {
			loaded(steps[0])
			steps = steps[1:]
		}
		tell(func() { l.inFrame(t) })
	}
	for _, s := range steps {
		loaded(s)
	}
}

func (l *lifecycle) shows(p *content.Page) {
	l.shown = true
	l.of(p)
	l.mu.Lock()
	g, inside := l.going, l.inside
	if l.inside = nil; g != nil && g.gets(p) {
		l.going = nil
	} else {
		g = nil
	}
	l.mu.Unlock()
	switch {
	case g == nil:
	case p.Failure != nil:
		g.ends(cmp.Or(g.failed, errorText(p.Failure)), false)
	default:
		g.answer(l.gone(l.s.LoaderID()))
	}
	for _, g := range inside {
		g.ends("net::ERR_ABORTED", false)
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
		now.add(content.LifeStep{Name: "init", At: t.At}, true)
		d = now
	}
	switch t.Event {
	case "frameAttached": // with an empty document
		begins(fetch.NewID(), nil)
	case "frameNavigated":
		var pending map[string]bool
		if d != nil {
			pending = d.pending
		}
		begins(t.Info.Loader, pending)
		d.step(content.LifeStep{Name: "commit", At: t.At})
		if g := l.inside[t.Frame]; g != nil && g.id == t.Info.Loader {
			delete(l.inside, t.Frame)
			if t.Info.Failed != "" {
				g.ends(cmp.Or(g.failed, "net::ERR_FAILED"), false)
			} else {
				g.answer(map[string]any{"frameId": g.frame, "loaderId": g.id, "isDownload": false}, nil)
			}
		}
	case "navigatedWithinDocument":
		if g := l.inside[t.Frame]; g != nil && g.leads(t.URL) {
			delete(l.inside, t.Frame)
			g.answer(map[string]any{"frameId": g.frame, "isDownload": false}, nil)
		}
	case "frameDetached":
		if g := l.inside[t.Frame]; g != nil { // it may have become a target of its own
			delete(l.inside, t.Frame)
			if t.Why == "swap" {
				g.answer(map[string]any{"frameId": g.frame, "loaderId": g.id, "isDownload": false}, nil)
			} else {
				g.ends("net::ERR_ABORTED", false)
			}
		}
		if d != nil {
			d.over = true
			l.frames = slices.DeleteFunc(l.frames, func(o *stages) bool { return o == d })
		}
	case content.FrameLife:
		if d == nil || d.loader != t.Loader {
			return
		}
		if _, ok := d.at(t.Why); !ok {
			d.step(content.LifeStep{Name: t.Why, At: t.At})
		}
	}
}

// step is told of a step, in order, with mu.
func (d *stages) step(s content.LifeStep) {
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
		switch {
		case e.Of == l.page:
			l.inFrame(e)
		case l.told:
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
		switch {
		case g == nil || e.Frame != "" || e.Kind != "document" || e.ID == g.id:
		case (g.id == "" || g.failed != "") && g.leads(e.URL):
			g.id, g.failed = e.ID, ""
		case g.id != "": // the tab goes elsewhere now
			l.going = nil
			g.ends("net::ERR_ABORTED", false)
		}
		d.look(e.At)
	case *fetch.Answered:
		if g != nil && g.id == e.ID && (e.Status < 300 || e.Status > 399 || e.Header.Get("Location") == "") && !becomesPage(e) {
			l.going = nil
			if saved := saves(e); saved || e.Status == 204 || e.Status == 205 {
				g.ends("net::ERR_ABORTED", saved)
			} else {
				g.answer(l.gone(e.ID))
			}
		}
	case *fetch.Ended:
		if g != nil && g.id == e.ID && e.Err != nil {
			if g.failed = errorText(e.Err); g.failed == "net::ERR_ABORTED" { // there won't be a page
				l.going = nil
				l.s.target.Do(func(*content.Page) { g.ends(g.failed, false) }) // after what others say of the request
			}
		}
		for _, d := range append([]*stages{l.main}, l.frames...) {
			if d.pending[e.ID] {
				delete(d.pending, e.ID)
				d.look(e.At)
			}
		}
	}
}

func (l *lifecycle) gone(loader string) (any, error) {
	return map[string]any{"frameId": l.s.FrameID(), "loaderId": loader, "isDownload": false}, nil
}

func (l *lifecycle) navigate(c *Call) (any, error) {
	var in struct {
		URL      string `json:"url"`
		Referrer string `json:"referrer"`
		FrameID  string `json:"frameId"`
	}
	if err := cmp.Or(need(c, "url"), c.Bind(&in)); err != nil {
		return nil, err
	}
	if at, err := content.NormalizeURL(in.URL); err == nil && fetch.SchemeOf(in.URL) != "" {
		in.URL = at
	}
	u, err := url.Parse(in.URL)
	if err != nil || u.Scheme == "" {
		return nil, &Error{Code: serverError, Message: "Cannot navigate to invalid URL"}
	}
	address := in.URL
	if u.Opaque == "" && u.Host+u.Path != "" { // without dots, as Chromium writes it
		u = fetch.Resolve(u, u)
		address = u.String()
	}
	u.Fragment, u.RawFragment = "", ""
	l.listen()
	g := &going{frame: cmp.Or(in.FrameID, l.s.FrameID()), address: u.String()}
	if g.frame != l.s.FrameID() {
		return l.navigateFrame(c, g, address, in.Referrer)
	}
	g.answer = c.Later()
	l.mu.Lock()
	before := l.going
	l.going = g
	l.mu.Unlock()
	if before != nil {
		before.ends("net::ERR_ABORTED", false)
	}
	t, ok := l.s.target.(Traveler)
	if !ok {
		l.s.target.Navigate(address)
		return nil, nil
	}
	t.Travel(Trip{Address: address, Referrer: in.Referrer, None: func(within bool) {
		l.mu.Lock()
		mine := l.going == g
		if mine {
			l.going = nil
		}
		l.mu.Unlock()
		switch {
		case !mine:
		case within:
			g.answer(map[string]any{"frameId": g.frame, "isDownload": false}, nil)
		default:
			g.ends("net::ERR_ABORTED", false)
		}
	}})
	return nil, nil
}

// navigateFrame sends a frame in the page on.
func (l *lifecycle) navigateFrame(c *Call, g *going, address, referrer string) (any, error) {
	if c.Page == nil || !c.Page.HasFrame(g.frame) {
		return nil, &Error{Code: serverError, Message: "No frame for given id found"}
	}
	g.answer = c.Later()
	l.mu.Lock()
	before := l.inside[g.frame]
	if l.inside == nil {
		l.inside = map[string]*going{}
	}
	l.inside[g.frame] = g
	l.mu.Unlock()
	if before != nil {
		before.ends("net::ERR_ABORTED", false)
	}
	c.Page.GoFrame(g.frame, address, referrer, func(loader string) {
		l.mu.Lock()
		g.id = loader
		l.mu.Unlock()
	})
	return nil, nil
}
