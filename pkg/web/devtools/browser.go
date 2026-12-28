package devtools

import (
	"cmp"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime/metrics"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// The browser as a whole as a target: a client with a session for it finds all tabs and
// workers, opens and closes tabs, attaches to them, on its own or by itself as they come, and
// lends permissions (content/browser/devtools/browser_devtools_agent_host.cc and
// protocol/target_handler.cc and browser_handler.cc in Chromium). Package attach has
// what listens for such clients, if the browser is started so.

// Host is what has the tabs.
type Host interface {
	// Do has fn run on the goroutine that the other functions are called on, in order.
	// Before each fn the host does what content.Windows.Take has. Any goroutine may call it.
	Do(fn func())
	// NewProfile makes one with nothing in it, and EndProfile closes its tabs and forgets it.
	NewProfile() (*Profile, error)
	EndProfile(*Profile)
	// Open opens a tab. What it loads waits for content.Window.WhenFree.
	Open(*Profile, TabWish) (*content.Window, error)
	// Tab is the target for a tab, nil if there is none. Tabs have the ID of their window.
	Tab(*content.Window) Target
}

// Profile is what Chromium calls a browser context.
type Profile struct {
	Windows WindowList
	Bus     *content.BroadcastBus
	Fetcher *fetch.Fetcher
	persons bool // see AddProfile
}

// TabWish is what a client wants of a new tab.
type TabWish struct {
	URL        string
	Background bool // not to the front
	NewWindow  bool // in a window of its own
	Hidden     bool // not shown anywhere, and its page takes itself for visible
}

// Browser is what the sessions with one browser share.
type Browser struct {
	host     Host
	profiles []*Profile // the first is that of the person
	sessions []*wholeTargets
	on       map[string]int        // how many of the sessions' own there are with a target
	hidden   map[string]bool       // tabs that nobody sees
	made     map[*Session][]string // the hidden tabs of clients: they end with the session
	exposed  map[string]bool       // tabs whose page has a client: see expose
	gpc      *bool                 // Global Privacy Control as a client wants it, or nil
	begins   string                // the browser target that a client is about to come to
	joined   []string              // the browser targets of sessions that others began

	holdMu  sync.Mutex
	holding []*paused // who holds the requests of all tabs
}

// Whole is a Target whose client may ask what the browser is asked for: its Browser may be nil.
type Whole interface{ Browser() *Browser }

// NewBrowser is the browser of h, whose tabs are in p.
func NewBrowser(h Host, p *Profile) *Browser {
	return &Browser{host: h, profiles: []*Profile{p}, on: map[string]int{}, hidden: map[string]bool{}, made: map[*Session][]string{}, exposed: map[string]bool{}}
}

// NewSession connects a client to the browser, as devtools.NewSession does to a tab.
func (b *Browser) NewSession(send func(message []byte)) *Session {
	return NewSession(&entire{b: b, id: browserID()}, send)
}

// entire is the Target of a session with the browser.
type entire struct {
	b     *Browser
	id    string
	watch fetch.Watch
}

func (w *entire) Do(fn func(*content.Page)) { w.b.host.Do(func() { fn(nil) }) }
func (w *entire) Navigate(string)           {}
func (w *entire) Reload(bool)               {}
func (w *entire) Watch() *fetch.Watch       { return &w.watch }
func (w *entire) ID() string                { return w.id }
func (w *entire) Browser() *Browser         { return w.b }

// whole is the browser if s is with that.
func (s *Session) whole() *Browser {
	if w, ok := s.target.(*entire); ok {
		return w.b
	}
	return nil
}

// ofBrowser are the domains that a session with the browser has.
var ofBrowser = []string{"Browser", "Fetch", "IO", "Security", "SystemInfo", "Target"}

func (b *Browser) profile(id string) *Profile {
	if id == "" {
		return b.profiles[0]
	}
	for _, p := range b.profiles {
		if p.Bus.ID() == id {
			return p
		}
	}
	return nil
}

// tab finds a tab, by the id of the page in it or by its own.
func (b *Browser) tab(id string) (w *content.Window, p *Profile, itself bool) {
	name, itself := id, false
	if len(id) > 4 && id[:4] == "tab-" {
		name, itself = id[4:], true
	}
	for _, p := range b.profiles {
		if w := p.Windows.Tab(name); w != nil {
			return w, p, itself
		}
	}
	return nil, nil, false
}

// wholeTargets is Target of a session with the browser. All runs on the host's goroutine,
// but holds, which knows only what is atomic.
type wholeTargets struct {
	s        *Session
	b        *Browser
	stops    map[*Profile]func()
	filter   []filterEntry // nil: nothing is attached by itself
	discover []filterEntry // nil: off
	holds    atomic.Bool   // new pages or tabs wait
	waits    bool
	nested   bool            // the session that begins now has its messages inside of others
	told     map[string]bool // by targetCreated
	with     []*linked
	workers  []*staff
	over     bool
	comes    *content.TabInfo // a tab that they are told of now, as it was when it came
	comesAs  *[2]string       // the same for a frame or worker: its address and title
	near     []filterEntry    // of autoAttachRelated; nil: off
	related  map[string]*related
}

// linked is a session that this one began.
type linked struct {
	*Session
	target string
	auto   bool
	owes   func() // lets the target go on
}

// staff is a worker that there is.
type staff struct {
	*content.Inspected
	in    *Profile
	ahead bool // see knows
}

func newWholeTargets(s *Session, b *Browser) Part {
	t := &wholeTargets{s: s, b: b, stops: map[*Profile]func(){}, told: map[string]bool{}, related: map[string]*related{}}
	b.sessions = append(b.sessions, t)
	for _, p := range b.profiles {
		t.watch(p)
	}
	return Part{Close: t.close, Commands: Commands{
		"setAutoAttach":         t.setAutoAttach,
		"autoAttachRelated":     t.autoAttachRelated,
		"setDiscoverTargets":    t.setDiscover,
		"getTargets":            t.all,
		"getTargetInfo":         t.info,
		"attachToTarget":        t.attachTo,
		"attachToBrowserTarget": t.attachToBrowser,
		"detachFromTarget":      t.detachFrom,
		"sendMessageToTarget": func(c *Call) (any, error) {
			return passOn(c, func(yield func(string, *Session)) {
				for _, j := range t.with {
					yield(j.target, j.Session)
				}
			})
		},
		"activateTarget":         t.activate,
		"createTarget":           b.create(s),
		"closeTarget":            b.closes,
		"loadTarget":             b.loads,
		"createBrowserContext":   t.newProfile,
		"getBrowserContexts":     t.getProfiles,
		"disposeBrowserContext":  t.endProfile,
		"exposeDevToolsProtocol": t.expose,
		"setRemoteLocations":     func(*Call) (any, error) { return nil, errors.New("Not supported") },
	}}
}

func (t *wholeTargets) watch(p *Profile) {
	do := func(fn func()) {
		t.b.host.Do(func() {
			if !t.over {
				fn()
			}
		})
	}
	first := p.Windows.Watch(&content.TabWatcher{
		Holds: func(content.TabInfo) bool { return t.holds.Load() },
		Came: func(i content.TabInfo) {
			t.b.host.Do(func() {
				w := p.Windows.Tab(i.ID)
				var owes func()
				if w != nil && i.Held && t.holds.Load() {
					owes = w.Resume
				}
				t.comes = &i
				t.came(w, i.Held, owes)
				t.comes = nil
			})
		},
		Changed: func(i content.TabInfo) {
			do(func() {
				if w := p.Windows.Tab(i.ID); w != nil && !i.Held {
					t.changed(w)
				}
			})
		},
		Went: func(id string) { do(func() { t.went(id); t.went("tab-" + id) }) },
	})
	second := p.Bus.WatchWorkers(&content.Watcher{
		Wait: true, // Came says whether it does
		Came: func(i *content.Inspected, held bool) bool {
			t.b.host.Do(func() { t.hired(&staff{Inspected: i, in: p}, held) })
			return true
		},
		Changed: func(i *content.Inspected) { do(func() { t.tell("targetInfoChanged", i.ID()) }) },
		Went: func(i *content.Inspected) {
			do(func() { t.left(i) })
		},
	})
	part := func(i *content.Inspected) { t.b.host.Do(func() { t.parts(&staff{Inspected: i, in: p}) }) }
	third := p.Bus.WatchParts(&content.Watcher{
		Came:    func(i *content.Inspected, _ bool) bool { part(i); return true },
		Comes:   part,
		Changed: part,
		Went:    func(i *content.Inspected) { do(func() { t.left(i) }) },
	})
	t.stops[p] = func() { first(); second(); third() }
}

// describe says what a target is, nil if it is gone.
func (t *wholeTargets) describe(id string) map[string]any {
	if w, p, itself := t.b.tab(id); w != nil {
		i := w.Info()
		if t.comes != nil && t.comes.ID == i.ID {
			i = *t.comes
		}
		m := tabInfo(i, t.b.on[id] > 0)
		if itself {
			m["type"] = "tab"
		}
		m["targetId"], m["browserContextId"] = id, p.Bus.ID()
		return m
	}
	for _, w := range t.workers {
		if w.ID() == id {
			address, title := w.Describe()
			if t.comesAs != nil {
				address, title = t.comesAs[0], t.comesAs[1]
			}
			m := map[string]any{"targetId": id, "type": w.Kind(), "title": title, "url": address, "attached": t.b.on[id] > 0, "canAccessOpener": false, "browserContextId": w.in.Bus.ID()}
			if parent := w.Parent(); parent != "" {
				m["parentId"] = parent
				if w.Kind() == "iframe" {
					m["parentFrameId"] = cmp.Or(w.Within(), parent)
				} else if frame := cmp.Or(w.FrameID(), w.Tab()); frame != "" {
					m["parentFrameId"] = frame
				}
			}
			return m
		}
	}
	if slices.Contains(t.b.entire(), id) {
		return map[string]any{"targetId": id, "type": "browser", "title": "", "url": "", "attached": t.b.begins != id, "canAccessOpener": false}
	}
	return nil
}

// ids are those of all targets: the browser's, then the oldest tab first.
func (t *wholeTargets) ids() (l []string) {
	l = t.b.entire()
	for _, p := range t.b.profiles {
		p.Windows.Watch(&content.TabWatcher{Came: func(i content.TabInfo) { l = append(l, i.ID, "tab-"+i.ID) }})()
	}
	for _, w := range t.workers {
		l = append(l, w.ID())
	}
	return l
}

func (t *wholeTargets) tell(event, id string) {
	if !t.told[id] && !slices.ContainsFunc(t.with, func(j *linked) bool { return j.auto && j.target == id }) {
		return
	}
	if m := t.describe(id); m != nil {
		t.s.Event("Target."+event, map[string]any{"targetInfo": m})
	}
}

// find tells of a target that the client wants to know of and doesn't yet.
func (t *wholeTargets) find(id string) {
	m := t.describe(id)
	if m == nil || t.told[id] || t.discover == nil || !fits(t.discover, m["type"].(string)) {
		return
	}
	t.told[id] = true
	t.s.Event("Target.targetCreated", map[string]any{"targetInfo": m})
}

func (t *wholeTargets) changed(w *content.Window) {
	for _, id := range []string{w.ID(), "tab-" + w.ID()} {
		t.tell("targetInfoChanged", id)
	}
}

// came is for a tab that there is. owes is what it waits for.
func (t *wholeTargets) came(w *content.Window, held bool, owes func()) {
	if w == nil {
		return
	}
	free := func() {
		if owes != nil {
			owes()
		}
	}
	if t.over {
		free()
		return
	}
	for _, id := range []string{w.ID(), "tab-" + w.ID()} {
		t.find(id)
	}
	kind, id := "page", w.ID()
	if fits(t.filter, "tab") {
		kind, id = "tab", "tab-"+id
	}
	if !fits(t.filter, kind) || t.attach(id, true, held, owes) == nil {
		free()
	}
}

// hired is for a worker.
func (t *wholeTargets) hired(w *staff, held bool) {
	if t.over {
		if held {
			w.Resume()
		}
		return
	}
	if is, _ := t.listed(w); !is {
		t.workers = append(t.workers, w)
		t.find(w.ID())
	}
	if t.updated(w, held) {
		return
	}
	var owes func()
	if held {
		owes = w.Resume
	}
	if waits := held && t.waits; !fits(t.filter, w.Kind()) || t.attach(w.ID(), true, waits, owes) == nil || !waits {
		if held {
			t.freed(w.ID())
			w.Resume()
		}
	}
}

// parts is for a frame or a dedicated worker, which this session attaches to only when its
// client says so (BrowserAutoAttacher). It is new, or has changed.
func (t *wholeTargets) parts(w *staff) {
	if t.over {
		return
	}
	if is, ahead := t.listed(w); is {
		if !ahead {
			t.tell("targetInfoChanged", w.ID())
		}
		return
	}
	t.workers = append(t.workers, w)
	t.find(w.ID())
}

func (t *wholeTargets) left(i *content.Inspected) {
	t.workers = slices.DeleteFunc(t.workers, func(w *staff) bool { return w.Inspected == i })
	t.went(i.ID())
}

// freed forgets that the client owes a target something.
func (t *wholeTargets) freed(id string) {
	for _, j := range t.with {
		if j.auto && j.target == id {
			j.owes, j.Session.resume = nil, nil
		}
	}
}

// Crashed tells that the page of a tab has crashed, on any goroutine.
func (b *Browser) Crashed(w *content.Window, status string, code int) {
	b.host.Do(func() {
		for _, t := range b.sessions {
			if t.told[w.ID()] {
				t.s.Event("Target.targetCrashed", map[string]any{"targetId": w.ID(), "status": status, "errorCode": code})
			}
		}
	})
}

// went is for a target that is gone.
func (t *wholeTargets) went(id string) {
	t.forgets(id)
	for _, j := range slices.Clone(t.with) {
		if j.target == id {
			t.detach(j)
		}
	}
	if t.told[id] {
		delete(t.told, id)
		t.s.Event("Target.targetDestroyed", map[string]any{"targetId": id})
	}
}

// attach begins a session with a target. It is nil if that is gone.
func (t *wholeTargets) attach(id string, auto, waits bool, owes func()) *linked {
	var of Target
	w, _, itself := t.b.tab(id)
	if w != nil {
		of = t.b.host.Tab(w)
	}
	for _, k := range t.workers {
		if k.ID() == id {
			of = inspected{k.Inspected}
		}
	}
	if of == nil && slices.Contains(t.b.entire(), id) {
		of = &entire{b: t.b, id: id}
		t.b.joined = append(t.b.joined, id)
	}
	if of == nil {
		return nil
	}
	return t.join(id, of, itself, auto, waits, owes)
}

func (t *wholeTargets) join(id string, of Target, tab, auto, waits bool, owes func()) *linked {
	var resume func(*Session)
	if owes != nil {
		resume = func(*Session) { owes() }
	}
	c := t.s.attach(of, newSessionID(), resume, insideOf(id, t.nested))
	if c == nil {
		return nil
	}
	c.tab = tab
	if w, p, _ := t.b.tab(id); w != nil {
		c.seat, c.context = w, p.Bus.ID()
	}
	j := &linked{Session: c, target: id, auto: auto, owes: owes}
	t.with = append(t.with, j)
	t.b.on[id]++
	if v, ok := of.(Visited); ok {
		v.Joined(c)
	}
	c.begin()
	info := t.describe(id)
	if info == nil { // another browser target
		info = map[string]any{"targetId": id, "type": "browser", "title": "", "url": "", "attached": true, "canAccessOpener": false}
	}
	t.b.tells(id)
	t.s.Event("Target.attachedToTarget", map[string]any{"sessionId": c.id, "targetInfo": info, "waitingForDebugger": waits})
	if auto {
		c.hearsRun()
	} else { // the client first gets to know what it is, as the answer
		t.b.host.Do(c.hearsRun)
	}
	return j
}

// tells has all sessions know that a client came to a target or left it.
func (b *Browser) tells(id string) {
	for _, t := range b.sessions {
		if t.told[id] {
			t.tell("targetInfoChanged", id)
		}
	}
}

// detach ends a session that this one began.
func (t *wholeTargets) detach(j *linked) {
	i := slices.Index(t.with, j)
	if i < 0 {
		return
	}
	t.with = slices.Delete(t.with, i, i+1)
	t.leaves(j)
	if end := j.endPages.Load(); end != nil {
		(*end)()
	}
	t.s.Event("Target.detachedFromTarget", map[string]any{"sessionId": j.id, "targetId": j.target})
	j.Close()
	if w, _, _ := t.b.tab(j.target); w != nil {
		t.b.tells(j.target)
	}
}

// entire are the browser's own targets, one for each client that came to it without naming one.
func (b *Browser) entire() (l []string) {
	for _, o := range b.sessions {
		if id := o.s.FrameID(); !slices.Contains(l, id) {
			l = append(l, id)
		}
	}
	for _, id := range b.joined {
		if !slices.Contains(l, id) {
			l = append(l, id)
		}
	}
	return l
}

// parts is told that a session with that browser target ends.
func (b *Browser) parts(id string) {
	if i := slices.Index(b.joined, id); i >= 0 {
		b.joined = slices.Delete(b.joined, i, i+1)
	}
	if !slices.Contains(b.entire(), id) {
		for _, o := range b.sessions {
			o.went(id)
		}
	}
}

func (t *wholeTargets) leaves(j *linked) {
	if slices.Contains(t.b.joined, j.target) {
		defer t.b.parts(j.target)
	}
	if t.b.on[j.target]--; t.b.on[j.target] <= 0 {
		delete(t.b.on, j.target)
	}
}

func (t *wholeTargets) setAutoAttach(c *Call) (any, error) {
	var in struct {
		AutoAttach bool          `json:"autoAttach"`
		Wait       bool          `json:"waitForDebuggerOnStart"`
		Flatten    bool          `json:"flatten"`
		Filter     []filterEntry `json:"filter"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	switch {
	case !in.AutoAttach && len(in.Filter) > 0:
		return nil, invalid("Target filter should be empty when disabling auto-attach")
	case !in.Flatten:
		return nil, invalid("Only flatten protocol is supported with browser level auto-attach")
	}
	var filter []filterEntry
	if in.AutoAttach {
		filter = filterOr(in.Filter)
	}
	if fits(filter, "tab") && fits(filter, "page") {
		return nil, invalid(`Filter should not simultaneously allow "tab" and "page", page targets are attached via tab targets`)
	}
	t.unrelate()
	t.filter, t.waits = filter, in.Wait
	t.holds.Store(in.Wait && (fits(filter, "tab") || fits(filter, "page")))
	for _, j := range slices.Clone(t.with) {
		if m := t.describe(j.target); j.auto && (m == nil || !fits(filter, m["type"].(string))) {
			t.detach(j)
		}
	}
	if !in.Wait {
		for _, j := range slices.Clone(t.with) {
			if j.auto && j.owes != nil {
				j.owes = nil
				j.Resume()
			}
		}
	}
	for _, id := range t.ids() { // what there is waits for nobody
		if fits(filter, t.describe(id)["type"].(string)) && !slices.ContainsFunc(t.with, func(j *linked) bool { return j.auto && j.target == id }) {
			t.attach(id, true, false, nil)
		}
	}
	return nil, nil
}

func (t *wholeTargets) setDiscover(c *Call) (any, error) {
	var in struct {
		Discover bool          `json:"discover"`
		Filter   []filterEntry `json:"filter"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if !in.Discover && len(in.Filter) > 0 {
		return nil, invalid("Filter should not be present with `discover` is off")
	}
	if !in.Discover {
		t.discover = nil
		clear(t.told)
		return nil, nil
	}
	t.discover = filterOr(in.Filter)
	for _, id := range t.ids() {
		t.find(id)
	}
	return nil, nil
}

func (t *wholeTargets) all(c *Call) (any, error) {
	var in struct {
		Filter []filterEntry `json:"filter"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	filter := in.Filter
	if len(filter) == 0 {
		filter = filterOr(t.discover)
	}
	l := []map[string]any{}
	for _, id := range t.ids() {
		if m := t.describe(id); m != nil && fits(filter, m["type"].(string)) {
			l = append(l, m)
		}
	}
	return map[string]any{"targetInfos": l}, nil
}

type targetWish struct {
	Target  string `json:"targetId"`
	Flatten bool   `json:"flatten"`
}

func (t *wholeTargets) info(c *Call) (any, error) {
	var in targetWish
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	m := t.describe(cmp.Or(in.Target, t.s.FrameID()))
	if m == nil {
		return nil, noTarget
	}
	return map[string]any{"targetInfo": m}, nil
}

func (t *wholeTargets) attachTo(c *Call) (any, error) {
	var in targetWish
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	t.nested = !in.Flatten
	j := t.attach(in.Target, false, false, nil)
	t.nested = false
	if j == nil {
		return nil, noTarget
	}
	return map[string]any{"sessionId": j.id}, nil
}

func (t *wholeTargets) attachToBrowser(*Call) (any, error) {
	id := browserID()
	t.b.begins, t.b.joined = id, append(t.b.joined, id)
	for _, o := range t.b.sessions {
		o.find(id)
	}
	t.b.begins = ""
	j := t.join(id, &entire{b: t.b, id: id}, false, false, false, nil)
	if j == nil {
		t.b.parts(id)
		return nil, notAllowed
	}
	return map[string]any{"sessionId": j.id}, nil
}

func (t *wholeTargets) detachFrom(c *Call) (any, error) {
	var in struct {
		Session *string `json:"sessionId"`
		Target  *string `json:"targetId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	var l []*linked
	for _, j := range t.with {
		if in.Session != nil && j.id == *in.Session || in.Session == nil && in.Target != nil && j.target == *in.Target {
			l = append(l, j)
		}
	}
	switch {
	case in.Session == nil && in.Target == nil:
		return nil, invalid("Session id must be specified")
	case len(l) == 0 && in.Session != nil:
		return nil, invalid("No session with given id")
	case len(l) == 0:
		return nil, invalid("No session for given target id")
	case len(l) > 1:
		return nil, errors.New("Multiple sessions attached, specify id.")
	}
	t.detach(l[0])
	return nil, nil
}

func (t *wholeTargets) activate(c *Call) (any, error) {
	var in targetWish
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if t.describe(in.Target) == nil {
		return nil, noTarget
	}
	if w, _, _ := t.b.tab(in.Target); w != nil && !t.b.hidden[w.ID()] {
		w.Show()
	}
	return nil, nil
}

func (t *wholeTargets) close() {
	t.over = true
	t.holds.Store(false)
	t.unrelate()
	t.b.sessions = slices.DeleteFunc(t.b.sessions, func(o *wholeTargets) bool { return o == t })
	for _, stop := range t.stops {
		stop()
	}
	l := t.with
	t.with = nil
	for _, j := range l {
		t.leaves(j)
		j.Close()
	}
	for _, j := range l {
		t.b.tells(j.target)
	}
	t.b.parts(t.s.FrameID())
}

// tabNow is the id of the tab that the target of s is in.
func (s *Session) tabNow() string {
	if i, ok := s.target.(inspected); ok {
		return cmp.Or(s.outer(), i.Tab())
	}
	return s.FrameID()
}

// closeHidden ends the hidden tabs that the client of s has made.
func (b *Browser) closeHidden(s *Session) {
	b.host.Do(func() {
		for _, id := range b.made[s] {
			if w, _, _ := b.tab(id); w != nil {
				w.Close()
			}
		}
		delete(b.made, s)
	})
}

// create is createTarget for the client of s.
func (b *Browser) create(s *Session) Command {
	return func(c *Call) (any, error) {
		var in struct {
			URL        string `json:"url"`
			Left       *int   `json:"left"`
			Top        *int   `json:"top"`
			Width      *int   `json:"width"`
			Height     *int   `json:"height"`
			State      string `json:"windowState"`
			Focus      *bool  `json:"focus"`
			Context    string `json:"browserContextId"`
			NewWindow  bool   `json:"newWindow"`
			Background *bool  `json:"background"`
			ForTab     bool   `json:"forTab"`
			Hidden     bool   `json:"hidden"`
		}
		if err := c.Bind(&in); err != nil {
			return nil, err
		}
		if in.Hidden {
			switch {
			case in.ForTab:
				return nil, invalid("Hidden target cannot be created for tab")
			case in.NewWindow:
				return nil, invalid("Hidden target cannot be created in a new window")
			case in.Background != nil && !*in.Background:
				return nil, invalid("Hidden target can be created only in background")
			}
		}
		if s.whole() == nil && in.Context != "" {
			return nil, invalid("browserContextId is only allowed for Browser target")
		}
		answer := c.Later()
		b.host.Do(func() {
			p := b.profile(in.Context)
			if s.whole() == nil {
				if _, own, _ := b.tab(s.tabNow()); own != nil {
					p = own
				}
			}
			if p == nil {
				answer(nil, invalid("Failed to find browser context with id %s", in.Context))
				return
			}
			moves := in.Left != nil || in.Top != nil || in.Width != nil || in.Height != nil
			behind := in.Background != nil && *in.Background || in.Focus != nil && !*in.Focus
			opens, err := in.NewWindow || !p.open(), error(nil)
			switch {
			case behind && in.Focus != nil && *in.Focus:
				err = invalid("Can't focus a target in the background. Use background=false instead.")
			case moves && !opens:
				err = invalid("Target position can only be set for new windows")
			case in.State != "" && !opens:
				err = invalid("Target window state can only be set for new windows")
			case in.State != "" && !slices.Contains(windowStates, in.State):
				err = invalid("Invalid target window state: %s", in.State)
			default:
				err = inRange("Window", in.Left, in.Top, in.Width, in.Height, 0, 0, 0)
			}
			if err != nil {
				answer(nil, err)
				return
			}
			address := cmp.Or(in.URL, "about:blank")
			if at, err := content.NormalizeURL(address); err == nil {
				address = at
			}
			w, err := b.host.Open(p, TabWish{URL: address, NewWindow: in.NewWindow, Background: behind, Hidden: in.Hidden})
			if err != nil {
				answer(nil, err)
				return
			}
			if h, ok := b.host.(Placer); ok && (moves || in.State != "" && in.State != "normal") {
				at, _ := h.WindowOf(0, w)
				at.State = "normal"
				at.put(in.Left, in.Top, in.Width, in.Height)
				if moves {
					err = h.PutWindow(at.ID, at, true)
				}
				if at.State = cmp.Or(in.State, "normal"); err == nil && at.State != "normal" {
					err = h.PutWindow(at.ID, at, false)
				}
				if err != nil {
					answer(nil, err)
					return
				}
			}
			id := w.ID()
			if in.Hidden {
				b.hidden[id] = true
				b.made[s] = append(b.made[s], id)
				s.root.mu.Lock()
				over := s.closed
				s.root.mu.Unlock()
				if over {
					b.closeHidden(s)
				}
			}
			if in.ForTab {
				id = "tab-" + id
			}
			b.host.Do(func() { answer(map[string]any{"targetId": id}, nil) }) // after what the clients are told of it
		})
		return nil, nil
	}
}

// closes is closeTarget.
func (b *Browser) closes(c *Call) (any, error) {
	var in targetWish
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	answer := c.Later()
	b.host.Do(func() {
		w, _, _ := b.tab(in.Target)
		if w == nil {
			answer(nil, b.without(in.Target, "closing"))
			return
		}
		w.Close()
		answer(map[string]any{"success": true}, nil)
	})
	return nil, nil
}

// without is the error for a target that there is or isn't, but which isn't for doing.
func (b *Browser) without(id, doing string) error {
	for _, t := range b.sessions {
		if t.describe(id) != nil {
			return invalid("Specified target doesn't support %s", doing)
		}
	}
	return noTarget
}

// loads is loadTarget, for tabs that were discarded. Gomium's always are there.
func (b *Browser) loads(c *Call) (any, error) {
	var in targetWish
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	answer := c.Later()
	b.host.Do(func() {
		switch w, _, itself := b.tab(in.Target); {
		case w != nil && itself:
			answer(nil, nil)
		case w != nil:
			answer(nil, invalid("Specified target doesn't support loading"))
		default:
			answer(nil, b.without(in.Target, "loading"))
		}
	})
	return nil, nil
}

func (t *wholeTargets) newProfile(*Call) (any, error) {
	p, err := t.b.host.NewProfile()
	if err != nil {
		return nil, err
	}
	t.b.profiles = append(t.b.profiles, p)
	p.Fetcher.PrivacyControl.Store(t.b.gpc)
	for _, o := range t.b.sessions {
		o.watch(p)
	}
	t.b.holdMu.Lock()
	holding := slices.Clone(t.b.holding)
	t.b.holdMu.Unlock()
	for _, h := range holding {
		h.mu.Lock()
		if h.lets != nil {
			h.holdAll(p)
		}
		h.mu.Unlock()
	}
	return map[string]any{"browserContextId": p.Bus.ID()}, nil
}

func (t *wholeTargets) getProfiles(*Call) (any, error) {
	l := []string{}
	for _, p := range t.b.profiles[1:] {
		if !p.persons {
			l = append(l, p.Bus.ID())
		}
	}
	return map[string]any{"browserContextIds": l, "defaultBrowserContextId": t.b.profiles[0].Bus.ID()}, nil
}

func (t *wholeTargets) endProfile(c *Call) (any, error) {
	var in struct {
		Context string `json:"browserContextId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	p := t.b.profile(in.Context)
	switch {
	case p == nil || in.Context == "" || p.persons:
		return nil, errors.New("Failed to find context with id " + in.Context)
	case p == t.b.profiles[0]:
		return nil, errors.New("Cannot dispose default browser context.")
	}
	t.b.host.EndProfile(p)
	answer := c.Later()
	t.b.host.Do(func() { // the clients know by now that its tabs are gone
		t.b.forget(p)
		answer(nil, nil)
	})
	return nil, nil
}

func (b *Browser) forget(p *Profile) {
	for _, o := range b.sessions {
		if stop := o.stops[p]; stop != nil {
			stop()
			delete(o.stops, p)
		}
		for _, w := range slices.Clone(o.workers) {
			if w.in == p {
				o.went(w.ID())
			}
		}
		o.workers = slices.DeleteFunc(o.workers, func(w *staff) bool { return w.in == p })
	}
	b.profiles = slices.DeleteFunc(b.profiles, func(o *Profile) bool { return o == p })
}

// expose is exposeDevToolsProtocol: the page of a tab is a client of the browser itself, by
// an object with send and onmessage (BrowserToPageConnector).
func (t *wholeTargets) expose(c *Call) (any, error) {
	var in struct {
		Target string  `json:"targetId"`
		Name   *string `json:"bindingName"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	b, name := t.b, "cdp"
	if in.Name != nil {
		name = *in.Name
	}
	w, p, itself := b.tab(in.Target)
	switch {
	case t.describe(in.Target) == nil:
		return nil, noTarget
	case b.exposed[in.Target]:
		return nil, fmt.Errorf("Target with id %s is already granted remote debugging bindings.", in.Target)
	case w == nil || itself:
		return nil, errors.New("RemoteDebuggingBinding can be granted only to page targets")
	}
	of := b.host.Tab(w)
	if of == nil {
		return nil, noTarget
	}
	b.exposed[in.Target] = true
	answer := c.Later()
	var page, client *Session
	last := 0
	ask := func(method string, params map[string]any) {
		m, _ := json.Marshal(map[string]any{"id": last, "method": method, "params": params})
		last++
		page.Receive(m)
	}
	page = NewSession(of, func(m []byte) {
		var said struct {
			ID     *int   `json:"id"`
			Method string `json:"method"`
			Params struct{ Name, Payload string }
		}
		if json.Unmarshal(m, &said) != nil {
			return
		}
		if said.ID != nil && *said.ID == 3 {
			answer(nil, nil)
		}
		if said.Method == "Runtime.bindingCalled" && said.Params.Name == name {
			client.Receive([]byte(said.Params.Payload))
		}
	})
	client = b.NewSession(func(m []byte) {
		text := base64.StdEncoding.EncodeToString(m)
		b.host.Do(func() {
			ask("Runtime.evaluate", map[string]any{"expression": "try { window." + name + `.onmessage(atob("` + text + `")); } catch(e) { console.error(e); }`})
		})
	})
	if v, ok := of.(Visited); ok {
		v.Joined(page)
	}
	ask("Page.enable", nil)
	ask("Runtime.enable", nil)
	ask("Runtime.addBinding", map[string]any{"name": name, "executionContextName": ""})
	ask("Page.addScriptToEvaluateOnNewDocument", map[string]any{"worldName": "", "runImmediately": true, "source": fmt.Sprintf(exposing, name)})
	var stop func()
	stop = p.Windows.Watch(&content.TabWatcher{Came: func(content.TabInfo) {}, Changed: func(content.TabInfo) {}, Went: func(id string) {
		if id != in.Target {
			return
		}
		b.host.Do(func() {
			stop()
			delete(b.exposed, id)
			page.Close()
			client.Close()
		})
	}})
	return nil, nil
}

// exposing makes the object of the function that Runtime.addBinding gave.
const exposing = `
  (function() {
    const bindingName = "%s";
    const binding = window[bindingName];
    delete window[bindingName];
    if (window.self === window.top) {
      window[bindingName] = {
        onmessage: () => {},
        send: binding
      };
    }
  })();`

// processes is SystemInfo.getProcessInfo. Gomium is one process: its pages run in it.
func (s *Session) processes(*Call) (any, error) {
	if s.whole() == nil {
		return nil, errors.New("SystemInfo.getProcessInfo is only supported on the browser target")
	}
	id, used := os.Getpid(), processorTime()
	return map[string]any{"processInfo": []map[string]any{{"type": "browser", "id": id, "cpuTime": used}, {"type": "renderer", "id": id, "cpuTime": used}}}, nil
}

// processorTime is how many seconds the process has computed, as Go counts it.
func processorTime() float64 {
	l := []metrics.Sample{{Name: "/cpu/classes/user:cpu-seconds"}, {Name: "/cpu/classes/gc/total:cpu-seconds"}}
	metrics.Read(l)
	return l[0].Value.Float64() + l[1].Value.Float64()
}

// browserID is a new name for a browser target, which has another form than those of tabs.
func browserID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// afterBrowser does fn once the clients of the browser have been told of a worker, as
// Chromium tells them before those of a page. It gives up after that many tries.
func (b *Browser) afterBrowser(worker string, tries int, fn func()) {
	b.host.Do(func() {
		for _, t := range b.sessions {
			if tries > 0 && !t.over && !slices.ContainsFunc(t.workers, func(w *staff) bool { return w.ID() == worker }) {
				time.AfterFunc(time.Millisecond, func() { b.afterBrowser(worker, tries-1, fn) })
				return
			}
		}
		fn()
	})
}
