package devtools

import (
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"godeep/pkg/web/content"
)

// Target: the workers of a page, the service workers of its sites and the frames of
// other sites in it are targets of their own, each with a session on the client's one
// connection (attach in session.go). They are attached by themselves once the client
// asks for that. content/targets.go says what there is; the rules are those of
// Chromium (content/browser/devtools/protocol/target_handler.cc). A shared worker
// is not among them: there only the browser's own target attaches it.

func init() { Register("Target", newTargets) }

type targets struct {
	s        *Session
	stop     func() // ends the watch
	wait     bool
	filter   []filterEntry
	nested   bool          // Chromium's older way for what comes by itself: messages inside of messages
	discover []filterEntry // nil: off
	turn     int           // counts the watches; of the page's goroutine

	mu       sync.Mutex
	attached map[*content.Inspected]*attached
	pages    []paged                     // the page of a tab, and what attachToTarget has been asked for
	told     map[*content.Inspected]bool // by targetCreated
	tabs     func()                      // ends the watch of other tabs, for discover
	over     bool
	to       func(i *content.Inspected, held bool) // has what comes instead of the client; may be nil
}

// paged is a session with a target by its id. auto says that it came by itself.
type paged struct {
	target  string
	session *Session
	auto    bool
}

type attached struct {
	session *Session
	turn    int
}

type filterEntry struct {
	Type    string `json:"type"`
	Exclude bool   `json:"exclude"`
}

// fits reports whether the first entry for the type takes it, as Chromium does. For
// a client that gives no filter that is all but the browser and tabs.
func fits(filter []filterEntry, kind string) bool {
	for _, e := range filter {
		if e.Type == "" || e.Type == kind {
			return !e.Exclude
		}
	}
	return false
}

func filterOr(f []filterEntry) []filterEntry {
	if len(f) > 0 {
		return f
	}
	return []filterEntry{{Type: "browser", Exclude: true}, {Type: "tab", Exclude: true}, {}}
}

func newTargets(s *Session) Part {
	if b := s.whole(); b != nil {
		return newWholeTargets(s, b)
	}
	t := &targets{s: s, attached: map[*content.Inspected]*attached{}, told: map[*content.Inspected]bool{}}
	s.kids.Store(t)
	p := Part{
		Commands: Commands{
			"setAutoAttach":       t.setAutoAttach,
			"autoAttachRelated":   func(*Call) (any, error) { return nil, onlyBrowser },
			"setDiscoverTargets":  t.setDiscover,
			"getTargetInfo":       t.info,
			"activateTarget":      t.activate,
			"getTargets":          t.all,
			"detachFromTarget":    t.detachFrom,
			"attachToTarget":      t.attachTo,
			"sendMessageToTarget": t.passOn,
			"setRemoteLocations":  func(*Call) (any, error) { return nil, nil },
		},
		Page:  t.page,
		Close: t.close,
	}
	endPages := func() {
		t.mu.Lock()
		l := slices.Clone(t.pages)
		t.mu.Unlock()
		for _, p := range l {
			t.end(p.session.id)
		}
	}
	s.endPages.Store(&endPages)
	if b := s.browser(); b != nil {
		p.Direct = Commands{"createTarget": b.create(s), "closeTarget": b.closes, "loadTarget": b.loads} // also while a script holds the page
	}
	return p
}

// Fronter is a Target that can be brought to the front. Any goroutine may call it.
type Fronter interface{ Front() }

// Focuser is a Target that can be brought to the front with the keyboard for its page. Any
// goroutine may call it.
type Focuser interface{ Focus() }

// ShownFocuser is a Focuser that says when the page knows that it is seen.
type ShownFocuser interface{ FocusThen(done func()) }

var notAllowed = &Error{Code: serverError, Message: "Not allowed"}

// Tabs is a Target that has other tabs beside it.
type Tabs interface {
	// Beside gives the target for the tab with an id, on any goroutine and maybe later, or
	// nil if that is gone.
	Beside(id string, then func(Target))
}

// Visited is a Target that is told of the sessions of other tabs' tools.
type Visited interface {
	Joined(*Session)
	Left(*Session)
}

// inspected is a Target of the session with a worker or frame.
type inspected struct{ *content.Inspected }

func (inspected) Navigate(string) {}
func (inspected) Reload(bool)     {}

// worker is the one that s is with, or nil.
func (s *Session) worker() *content.Inspected {
	if i, ok := s.target.(inspected); ok && i.Kind() != "iframe" {
		return i.Inspected
	}
	return nil
}

// alone reports whether s is with a worker, which may only see its own workers.
func (t *targets) alone() bool {
	i, ok := t.s.target.(inspected)
	return ok && i.Kind() != "iframe"
}

func (t *targets) describe(i *content.Inspected, on bool) map[string]any {
	address, title := i.Describe()
	m := t.s.inContext(map[string]any{"targetId": i.ID(), "type": i.Kind(), "title": title, "url": address, "attached": on, "canAccessOpener": false})
	if i.Kind() == "service_worker" {
		return m
	}
	m["parentId"] = t.s.FrameID()
	switch i.Kind() {
	case "worker":
		m["parentFrameId"] = cmp.Or(i.FrameID(), i.Tab(), t.s.outer())
	case "iframe":
		m["parentFrameId"] = t.s.FrameID()
		if parent := i.Within(); parent != "" {
			m["parentFrameId"] = parent
		}
	}
	return m
}

// tabID names the tab that the target of s is in.
func (s *Session) tabID() string { return "tab-" + s.FrameID() }

// self is the id of the target of the session itself.
func (t *targets) self() string {
	if t.s.tab {
		return t.s.tabID()
	}
	return t.s.FrameID()
}

// own describes the target of the session itself.
func (t *targets) own() map[string]any {
	return t.shownAs(t.s.tab)
}

// shownAs describes the page, or the tab that it is in.
func (t *targets) shownAs(tab bool) map[string]any {
	id, kind := t.s.FrameID(), "page"
	if tab {
		id, kind = t.s.tabID(), "tab"
	}
	if i, ok := t.s.target.(inspected); ok {
		return t.describe(i.Inspected, true)
	}
	address, title := "about:blank", ""
	if p := t.s.page; p != nil {
		address = p.URL
		title = titleOf(p.Title, address)
		if i, ok := p.Tab(); ok && i.Goes {
			address, title = i.URL, ""
		}
	}
	m := map[string]any{"targetId": id, "type": kind, "title": title, "url": address, "attached": true, "canAccessOpener": false}
	if t.s.seat != nil {
		if i := t.s.seat.Info(); i.Opener != "" {
			m["openerId"], m["openerFrameId"], m["canAccessOpener"] = i.Opener, i.OpenerFrame, i.KnowsOpener
		}
	}
	return t.s.inContext(m)
}

// titleOf is the title of a tab; without one that is the address as people see it.
func titleOf(title, address string) string {
	if title != "" {
		return title
	}
	short := strings.TrimPrefix(address, "http://")
	if host, ok := strings.CutSuffix(short, "/"); ok && short != address && !strings.Contains(host, "/") {
		return host
	}
	return short
}

// inContext says in what browser context the target m is.
func (s *Session) inContext(m map[string]any) map[string]any {
	if s.page != nil && s.page.Shared() != nil {
		m["browserContextId"] = s.page.Shared().ID()
	} else if s.context != "" { // no page is there yet
		m["browserContextId"] = s.context
	}
	return m
}

func (t *targets) setAutoAttach(c *Call) (any, error) {
	var in struct {
		AutoAttach bool          `json:"autoAttach"`
		Wait       bool          `json:"waitForDebuggerOnStart"`
		Flatten    bool          `json:"flatten"`
		Filter     []filterEntry `json:"filter"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if !in.AutoAttach && len(in.Filter) > 0 {
		return nil, &Error{Code: invalidParams, Message: "Target filter should be empty when disabling auto-attach"}
	}
	t.wait, t.nested, t.filter = in.Wait, !in.Flatten, nil
	if in.AutoAttach {
		t.filter = filterOr(in.Filter)
	}
	if t.s.tab {
		t.attachPage()
		return nil, nil
	}
	t.watch()
	return nil, nil
}

// attachPage attaches the page of the tab that the session is with, if the client wants
// that, or else ends that.
func (t *targets) attachPage() {
	want := t.filter != nil && fits(t.filter, "page")
	t.mu.Lock()
	var has *Session
	for _, p := range t.pages {
		if p.auto {
			has = p.session
		}
	}
	t.mu.Unlock()
	if want && has == nil {
		t.attachID(t.s.FrameID(), true, t.nested)
	} else if !want && has != nil {
		t.end(has.id)
	}
}

// attachID begins another session with the tab or the page in it. It is nil if that is closed.
func (t *targets) attachID(id string, auto, nested bool) *Session {
	tab := id == t.s.tabID()
	var resume func(*Session)
	seat := t.s.seat
	waits := auto && t.wait && seat != nil && seat.HoldToo()
	if waits {
		resume = func(*Session) { seat.Resume() }
	}
	c := t.s.attach(t.s.target, newSessionID(), resume, insideOf(id, nested))
	if c == nil {
		if waits {
			seat.Resume()
		}
		return nil
	}
	c.tab, c.seat, c.context = tab, seat, t.s.context
	if b := t.s.root.whole(); b != nil { // whose sessions say who is attached
		b.host.Do(func() { b.on[id]++; b.tells(id) })
		c.detach = func() {
			b.host.Do(func() {
				if b.on[id]--; b.on[id] <= 0 {
					delete(b.on, id)
				}
				b.tells(id)
			})
		}
	}
	r := t.s.root
	if r.mu.Lock(); r.shown == nil && !tab {
		r.shown = c
	}
	r.mu.Unlock()
	t.mu.Lock()
	t.pages = append(t.pages, paged{id, c, auto})
	t.mu.Unlock()
	c.begin()
	if !tab {
		t.s.target.Do(func(p *content.Page) { c.Overlay().takeOver(t.s, p) })
	}
	t.s.Event("Target.attachedToTarget", map[string]any{"sessionId": c.id, "targetInfo": t.shownAs(tab), "waitingForDebugger": waits})
	return c
}

func (t *targets) attachTo(c *Call) (any, error) {
	var in struct {
		Target  string `json:"targetId"`
		Flatten bool   `json:"flatten"`
	}
	if err := cmp.Or(need(c, "targetId"), c.Bind(&in)); err != nil {
		return nil, err
	}
	if _, ok := t.s.target.(inspected); ok {
		return nil, notAllowed
	}
	if tabs, ok := t.s.target.(Tabs); ok && t.other(in.Target) != nil {
		answer := c.Later()
		tabs.Beside(in.Target, func(of Target) { answer(t.attachTab(in.Target, of, !in.Flatten)) })
		return nil, nil
	}
	if in.Target != t.s.FrameID() && in.Target != t.s.tabID() {
		return t.attachWithin(in.Target, !in.Flatten)
	}
	of := t.attachID(in.Target, false, !in.Flatten)
	if of == nil {
		return nil, notAllowed
	}
	return map[string]any{"sessionId": of.id}, nil
}

// attachTab is attachTo for another tab.
func (t *targets) attachTab(id string, of Target, nested bool) (any, error) {
	if of == nil {
		return nil, noTarget
	}
	t.mu.Lock()
	if t.over {
		t.mu.Unlock()
		return nil, notAllowed
	}
	c := t.s.attach(of, newSessionID(), nil, insideOf(id, nested))
	if c == nil {
		t.mu.Unlock()
		return nil, notAllowed
	}
	t.pages = append(t.pages, paged{id, c, false})
	t.mu.Unlock()
	if v, ok := of.(Visited); ok {
		v.Joined(c)
	}
	c.begin()
	info := map[string]any{"targetId": id, "type": "page", "title": "", "url": "", "attached": true, "canAccessOpener": false}
	if w := t.other(id); w != nil {
		info = t.s.inContext(tabInfo(w.Info(), true))
	}
	t.s.Event("Target.attachedToTarget", map[string]any{"sessionId": c.id, "targetInfo": info, "waitingForDebugger": false})
	return map[string]any{"sessionId": c.id}, nil
}

func tabInfo(i content.TabInfo, on bool) map[string]any {
	m := map[string]any{"targetId": i.ID, "type": "page", "title": "", "url": i.URL, "attached": on, "canAccessOpener": i.KnowsOpener}
	if !i.Goes {
		m["title"] = titleOf(i.Title, i.URL)
	}
	if i.Opener != "" {
		m["openerId"] = i.Opener
		m["openerFrameId"] = i.OpenerFrame
	}
	return m
}

// with reports whether the client has a session with a tab.
func (t *targets) with(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.ContainsFunc(t.pages, func(p paged) bool { return p.target == id })
}

// watchTabs tells the client of the other tabs, if it wants that.
func (t *targets) watchTabs() {
	want := t.discover != nil && fits(t.discover, "page")
	if t.tabs != nil && !want {
		t.tabs()
		t.tabs = nil
	}
	if _, ok := t.s.target.(Tabs); !ok || !want || t.tabs != nil || t.s.page == nil {
		return
	}
	tell := func(event string) func(content.TabInfo) {
		return func(i content.TabInfo) {
			t.s.Event("Target."+event, map[string]any{"targetInfo": t.s.inContext(tabInfo(i, t.with(i.ID)))})
		}
	}
	t.tabs = t.s.page.WatchTabs(&content.TabWatcher{Came: tell("targetCreated"), Changed: tell("targetInfoChanged"), Went: func(id string) {
		t.mu.Lock()
		var l []string
		for _, p := range t.pages {
			if p.target == id {
				l = append(l, p.session.id)
			}
		}
		t.mu.Unlock()
		for _, s := range l {
			t.end(s)
		}
		t.s.Event("Target.targetDestroyed", map[string]any{"targetId": id})
	}})
}

// attachWithin is attachTo for a worker or frame of the page.
func (t *targets) attachWithin(id string, nested bool) (any, error) {
	var of *content.Inspected
	if t.s.page != nil {
		for _, i := range t.near() {
			if i.ID() == id {
				of = i
			}
		}
	}
	if of == nil {
		return nil, noTarget
	}
	c := t.s.attach(inspected{of}, newSessionID(), nil, insideOf(id, nested))
	if c == nil {
		return nil, notAllowed
	}
	t.mu.Lock()
	t.pages = append(t.pages, paged{id, c, false})
	t.mu.Unlock()
	c.begin()
	t.s.Event("Target.attachedToTarget", map[string]any{"sessionId": c.id, "targetInfo": t.describe(of, true), "waitingForDebugger": false})
	c.hearsRun()
	return map[string]any{"sessionId": c.id}, nil
}

// end ends a session of pages. It reports whether there is one with that id.
func (t *targets) end(id string) bool {
	t.mu.Lock()
	i := slices.IndexFunc(t.pages, func(p paged) bool { return p.session.id == id })
	if i < 0 {
		t.mu.Unlock()
		return false
	}
	p := t.pages[i]
	t.pages = slices.Delete(t.pages, i, i+1)
	t.mu.Unlock()
	r := t.s.root
	if r.mu.Lock(); r.shown == p.session {
		r.shown = nil
	}
	r.mu.Unlock()
	t.s.Event("Target.detachedFromTarget", map[string]any{"sessionId": id, "targetId": p.target})
	p.session.Close()
	return true
}

func (t *targets) setDiscover(c *Call) (any, error) {
	var in struct {
		Discover bool          `json:"discover"`
		Filter   []filterEntry `json:"filter"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if t.alone() {
		return nil, notAllowed
	}
	if !in.Discover && len(in.Filter) > 0 {
		return nil, &Error{Code: invalidParams, Message: "Filter should not be present with `discover` is off"}
	}
	t.discover = nil
	if in.Discover {
		t.discover = filterOr(in.Filter)
		if fits(t.discover, "page") {
			t.s.Event("Target.targetCreated", map[string]any{"targetInfo": t.shownAs(false)})
		}
		if fits(t.discover, "tab") {
			t.s.Event("Target.targetCreated", map[string]any{"targetInfo": t.shownAs(true)})
		}
	}
	t.watchTabs()
	t.watch()
	return nil, nil
}

// watch looks at the page anew. What is attached stays so if it is still there.
func (t *targets) watch() {
	was := t.stop
	t.stop = nil
	t.turn++
	if t.s.page != nil && (t.filter != nil || t.discover != nil) {
		turn, filter, discover, nested := t.turn, t.filter, t.discover, t.nested
		t.stop = t.s.page.WatchTargets(&content.Watcher{
			Wait: t.wait && filter != nil,
			Came: func(i *content.Inspected, held bool) bool { return t.came(i, held, turn, filter, discover, nested) },
			Changed: func(i *content.Inspected) {
				t.mu.Lock()
				a, told := t.attached[i], t.told[i]
				t.mu.Unlock()
				if a != nil {
					a.session.Shows()
				}
				if a != nil || told {
					t.s.Event("Target.targetInfoChanged", map[string]any{"targetInfo": t.describe(i, a != nil)})
				}
			},
			Named: func(i *content.Inspected) {
				t.mu.Lock()
				on, told := t.attached[i] != nil, t.told[i]
				t.mu.Unlock()
				if on || told {
					t.s.Event("Target.targetInfoChanged", map[string]any{"targetInfo": t.describe(i, on)})
				}
			},
			Went:  t.went,
			Comes: func(i *content.Inspected) { t.comes(i, discover) },
		})
		if discover != nil { // the others can be told of, but only the page's own come by themselves
			first := t.stop
			second := t.s.page.WatchAllWorkers(&content.Watcher{
				Came: func(i *content.Inspected, _ bool) bool { return t.came(i, false, turn, nil, discover, false) }, Changed: func(*content.Inspected) {}, Went: t.went,
			})
			t.stop = func() { first(); second() }
		}
	}
	if was != nil {
		was()
	}
	t.mu.Lock()
	var gone []*content.Inspected
	for i, a := range t.attached {
		if a.turn != t.turn {
			gone = append(gone, i)
		}
	}
	t.mu.Unlock()
	for _, i := range gone {
		t.detach(i)
	}
}

// comes tells of a worker whose script isn't there yet.
func (t *targets) comes(i *content.Inspected, discover []filterEntry) {
	t.mu.Lock()
	tell := !t.over && fits(discover, i.Kind()) && !t.told[i]
	if tell {
		t.told[i] = true
	}
	t.mu.Unlock()
	if tell {
		t.s.Event("Target.targetCreated", map[string]any{"targetInfo": t.describe(i, false)})
	}
}

// came reports whether i was attached just now: else it doesn't wait for this.
func (t *targets) came(i *content.Inspected, held bool, turn int, filter, discover []filterEntry, nested bool) bool {
	attach := !t.s.tab && filter != nil && fits(filter, i.Kind())
	t.mu.Lock()
	if t.over {
		t.mu.Unlock()
		return false
	}
	if t.to != nil {
		t.mu.Unlock()
		t.to(i, held)
		return true
	}
	tell := fits(discover, i.Kind()) && !t.told[i]
	if tell {
		t.told[i] = true
	}
	a := t.attached[i]
	if a != nil && attach {
		a.turn = turn
	}
	var of *Session
	id := ""
	if a == nil && attach {
		id = newSessionID()
		var resume func(*Session)
		if held {
			resume = func(*Session) { i.Resume() }
		}
		if of = t.s.attach(inspected{i}, id, resume, insideOf(i.ID(), nested)); of != nil {
			t.attached[i] = &attached{of, turn}
		}
	}
	knows := t.told[i]
	t.mu.Unlock()
	if tell {
		t.s.Event("Target.targetCreated", map[string]any{"targetInfo": t.describe(i, a != nil)})
	}
	if of != nil {
		of.begin()
		say := func() {
			if knows {
				t.s.Event("Target.targetInfoChanged", map[string]any{"targetInfo": t.describe(i, true)})
			}
			t.s.Event("Target.attachedToTarget", map[string]any{"sessionId": id, "targetInfo": t.describe(i, true), "waitingForDebugger": held})
			of.hearsRun()
		}
		if b := t.s.root.whole(); b != nil && i.Kind() == "service_worker" {
			b.afterBrowser(i.ID(), 100, func() {
				t.mu.Lock()
				on := t.attached[i] != nil
				t.mu.Unlock()
				if on {
					say()
				}
			})
		} else {
			say()
		}
	} else if held { // it waits for no one here
		i.Resume()
	}
	return true
}

func (t *targets) went(i *content.Inspected) {
	t.mu.Lock()
	a := t.attached[i]
	t.mu.Unlock()
	if a != nil {
		a.session.ends()
	}
	t.detach(i)
	t.mu.Lock()
	told := t.told[i]
	delete(t.told, i)
	t.mu.Unlock()
	if told {
		t.s.Event("Target.targetDestroyed", map[string]any{"targetId": i.ID()})
	}
}

// ends tells the client that what s attached goes, as the target of s does.
func (s *Session) ends() {
	t := s.kids.Load()
	if t == nil {
		return
	}
	t.mu.Lock()
	l := slices.Collect(maps.Keys(t.attached))
	t.mu.Unlock()
	for _, i := range l {
		t.went(i)
	}
}

func (t *targets) detach(i *content.Inspected) {
	t.mu.Lock()
	a := t.attached[i]
	delete(t.attached, i)
	t.mu.Unlock()
	if a == nil {
		return
	}
	t.s.Event("Target.detachedFromTarget", map[string]any{"sessionId": a.session.id, "targetId": i.ID()})
	a.session.Close()
}

func (t *targets) detachFrom(c *Call) (any, error) {
	var in struct {
		Session string `json:"sessionId"`
		Target  string `json:"targetId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if t.end(in.Session) {
		return nil, nil
	}
	t.mu.Lock()
	if i := slices.IndexFunc(t.pages, func(p paged) bool { return in.Session == "" && in.Target != "" && p.target == in.Target }); i >= 0 {
		id := t.pages[i].session.id
		t.mu.Unlock()
		t.end(id)
		return nil, nil
	}
	var of *content.Inspected
	for i, a := range t.attached {
		if in.Session != "" && a.session.id == in.Session || in.Session == "" && in.Target != "" && i.ID() == in.Target {
			of = i
		}
	}
	t.mu.Unlock()
	if of == nil {
		return nil, &Error{Code: invalidParams, Message: "No session with given id"}
	}
	t.detach(of)
	return nil, nil
}

// passOn is sendMessageToTarget, for a session that was attached without flatten.
func (t *targets) passOn(c *Call) (any, error) {
	return passOn(c, func(yield func(string, *Session)) {
		t.mu.Lock()
		defer t.mu.Unlock()
		for _, p := range t.pages {
			yield(p.target, p.session)
		}
		for i, a := range t.attached {
			yield(i.ID(), a.session)
		}
	})
}

// passOn gives the message in c to the session it names, one of all.
func passOn(c *Call, all func(func(target string, s *Session))) (any, error) {
	var in struct {
		Message string  `json:"message"`
		Session *string `json:"sessionId"`
		Target  *string `json:"targetId"`
	}
	if err := cmp.Or(need(c, "message"), c.Bind(&in)); err != nil {
		return nil, err
	}
	var l []*Session
	all(func(target string, s *Session) {
		if in.Session != nil && s.id == *in.Session || in.Session == nil && in.Target != nil && target == *in.Target {
			l = append(l, s)
		}
	})
	switch {
	case in.Session == nil && in.Target == nil:
		return nil, &Error{Code: invalidParams, Message: "Session id must be specified"}
	case len(l) == 0 && in.Session != nil:
		return nil, &Error{Code: invalidParams, Message: "No session with given id"}
	case len(l) == 0:
		return nil, &Error{Code: invalidParams, Message: "No session for given target id"}
	case len(l) > 1:
		return nil, errors.New("Multiple sessions attached, specify id.")
	case l[0].wraps == "":
		return nil, errors.New("When using flat protocol, messages are routed to the target via the sessionId attribute.")
	}
	l[0].Receive([]byte(in.Message))
	return nil, nil
}

// insideOf is the target that a session's messages are marked with when they go inside of others.
func insideOf(target string, nested bool) string {
	if nested {
		return target
	}
	return ""
}

func (t *targets) info(c *Call) (any, error) {
	var in struct {
		Target string `json:"targetId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.Target == "" || in.Target == t.self() {
		return map[string]any{"targetInfo": t.own()}, nil
	}
	if t.alone() {
		return nil, notAllowed
	}
	if tab := in.Target == t.s.tabID(); tab || in.Target == t.s.FrameID() {
		return map[string]any{"targetInfo": t.shownAs(tab)}, nil
	}
	for _, m := range t.there() {
		if m["targetId"] == in.Target {
			return map[string]any{"targetInfo": m}, nil
		}
	}
	t.mu.Lock()
	var rests *content.Inspected // a service worker that was stopped, and that the client is still with
	for i := range t.attached {
		if i.ID() == in.Target {
			rests = i
		}
	}
	t.mu.Unlock()
	if rests != nil {
		return map[string]any{"targetInfo": t.describe(rests, true)}, nil
	}
	if w := t.other(in.Target); w != nil {
		return map[string]any{"targetInfo": t.s.inContext(tabInfo(w.Info(), t.with(in.Target)))}, nil
	}
	return nil, noTarget
}

// other is another tab: one that Target has told of, or ServiceWorker as a client.
func (t *targets) other(id string) *content.Window {
	if t.s.page == nil || id == t.s.FrameID() {
		return nil
	}
	return t.s.page.OtherTab(id)
}

var noTarget = &Error{Code: invalidParams, Message: "No target with given id found"}

// activate shows the tab. Workers have nothing to show, which is no error.
func (t *targets) activate(c *Call) (any, error) {
	if _, err := t.info(c); err != nil {
		return nil, err
	}
	var in struct {
		Target string `json:"targetId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if t.alone() {
		return nil, nil
	}
	if w := t.other(in.Target); w != nil {
		w.Show()
	} else if f, ok := t.s.root.target.(Fronter); ok && t.shows(in.Target) {
		f.Front()
	}
	return nil, nil
}

// shows reports whether a target is a page or a frame, and not a worker.
func (t *targets) shows(id string) bool {
	for _, m := range t.there() {
		if m["targetId"] == id {
			return m["type"] == "page" || m["type"] == "iframe"
		}
	}
	return id == t.s.FrameID() || id == t.s.tabID()
}

func (t *targets) all(c *Call) (any, error) {
	var in struct {
		Filter []filterEntry `json:"filter"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if t.alone() {
		return nil, notAllowed
	}
	filter := filterOr(in.Filter)
	l := slices.DeleteFunc(append([]map[string]any{t.shownAs(false), t.shownAs(true)}, t.there()...), func(m map[string]any) bool { return !fits(filter, m["type"].(string)) })
	return map[string]any{"targetInfos": l}, nil
}

// near are the workers and frames of the page, and the workers of its profile that are for
// more than one.
func (t *targets) near() (l []*content.Inspected) {
	add := func(i *content.Inspected) {
		if !slices.Contains(l, i) {
			l = append(l, i)
		}
	}
	see := &content.Watcher{Came: func(i *content.Inspected, _ bool) bool { add(i); return false }, Comes: add}
	t.s.page.WatchTargets(see)()
	t.s.page.WatchAllWorkers(see)()
	return l
}

// there describes what the page has now.
func (t *targets) there() (l []map[string]any) {
	if t.s.page == nil {
		return nil
	}
	for _, i := range t.near() {
		t.mu.Lock()
		on := t.attached[i] != nil
		t.mu.Unlock()
		l = append(l, t.describe(i, on))
	}
	if _, ok := t.s.target.(Tabs); ok {
		for _, i := range t.s.page.Tabs() {
			l = append(l, t.s.inContext(tabInfo(i, t.with(i.ID))))
		}
	}
	return l
}

func (t *targets) page(p *content.Page) {
	for _, tab := range []bool{false, true} {
		if t.discover != nil && fits(t.discover, t.shownAs(tab)["type"].(string)) {
			t.s.Event("Target.targetInfoChanged", map[string]any{"targetInfo": t.shownAs(tab)})
		}
	}
	t.watchTabs()
	if !t.s.tab || t.discover != nil {
		t.watch()
	}
}

func (t *targets) close() {
	t.mu.Lock()
	t.over = true
	var l []*Session
	for _, a := range t.attached {
		l = append(l, a.session)
	}
	clear(t.attached)
	for _, p := range t.pages {
		l = append(l, p.session)
	}
	t.pages = nil
	t.mu.Unlock()
	if t.stop != nil {
		t.stop()
		t.stop = nil
	}
	if t.tabs != nil {
		t.tabs()
		t.tabs = nil
	}
	for _, s := range l {
		s.Close()
	}
}

func newSessionID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%X", b)
}
