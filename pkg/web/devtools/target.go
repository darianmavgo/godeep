package devtools

import (
	"cmp"
	"crypto/rand"
	"fmt"
	"slices"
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
	discover []filterEntry // nil: off
	turn     int           // counts the watches; of the page's goroutine

	mu       sync.Mutex
	attached map[*content.Inspected]*attached
	told     map[*content.Inspected]bool // by targetCreated
	over     bool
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
	t := &targets{s: s, attached: map[*content.Inspected]*attached{}, told: map[*content.Inspected]bool{}}
	return Part{
		Commands: Commands{
			"setAutoAttach":      t.setAutoAttach,
			"setDiscoverTargets": t.setDiscover,
			"getTargetInfo":      t.info,
			"activateTarget":     t.activate,
			"getTargets":         t.all,
			"detachFromTarget":   t.detachFrom,
			"setRemoteLocations": func(*Call) (any, error) { return nil, nil },
		},
		Page:  t.page,
		Close: t.close,
	}
}

// Fronter is a Target that can be brought to the front. Any goroutine may call it.
type Fronter interface{ Front() }

var notAllowed = &Error{Code: serverError, Message: "Not allowed"}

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
	m := map[string]any{"targetId": i.ID(), "type": i.Kind(), "title": title, "url": address, "attached": on, "canAccessOpener": false}
	if i.Kind() == "service_worker" {
		return m
	}
	m["parentId"] = t.s.FrameID()
	switch i.Kind() {
	case "worker":
		m["parentFrameId"] = cmp.Or(i.FrameID(), t.s.root.FrameID())
	case "iframe":
		m["parentFrameId"] = t.s.FrameID()
	}
	return m
}

// own describes the target of the session itself.
func (t *targets) own() map[string]any {
	if i, ok := t.s.target.(inspected); ok {
		return t.describe(i.Inspected, true)
	}
	address, title := "about:blank", ""
	if p := t.s.page; p != nil {
		address = p.URL
		title = cmp.Or(p.Title, address)
	}
	return map[string]any{"targetId": t.s.FrameID(), "type": "page", "title": title, "url": address, "attached": true, "canAccessOpener": false}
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
	if in.AutoAttach && !in.Flatten { // Chromium's older way, without session ids
		return nil, &Error{Code: invalidParams, Message: "Only flatten protocol is supported"}
	}
	t.wait, t.filter = in.Wait, nil
	if in.AutoAttach {
		t.filter = filterOr(in.Filter)
	}
	t.watch()
	return nil, nil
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
			t.s.Event("Target.targetCreated", map[string]any{"targetInfo": t.own()})
		}
	}
	t.watch()
	return nil, nil
}

// watch looks at the page anew. What is attached stays so if it is still there.
func (t *targets) watch() {
	was := t.stop
	t.stop = nil
	t.turn++
	if t.s.page != nil && (t.filter != nil || t.discover != nil) {
		turn, filter, discover := t.turn, t.filter, t.discover
		t.stop = t.s.page.WatchTargets(&content.Watcher{
			Wait: t.wait && filter != nil,
			Came: func(i *content.Inspected, held bool) bool { return t.came(i, held, turn, filter, discover) },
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
			Went: t.went,
		})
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

// came reports whether i was attached just now: else it doesn't wait for this.
func (t *targets) came(i *content.Inspected, held bool, turn int, filter, discover []filterEntry) bool {
	attach := filter != nil && fits(filter, i.Kind())
	t.mu.Lock()
	if t.over {
		t.mu.Unlock()
		return false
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
			resume = func(of *Session) {
				if i.Kind() != "iframe" && i.Kind() != "worklet" {
					of.Event("Inspector.workerScriptLoaded", nil)
				}
				i.Resume()
			}
		}
		if of = t.s.attach(inspected{i}, id, resume); of != nil {
			t.attached[i] = &attached{of, turn}
		}
	}
	t.mu.Unlock()
	if tell {
		t.s.Event("Target.targetCreated", map[string]any{"targetInfo": t.describe(i, a != nil)})
	}
	if of != nil {
		of.begin()
		t.s.Event("Target.attachedToTarget", map[string]any{"sessionId": id, "targetInfo": t.describe(i, true), "waitingForDebugger": held})
	} else if held { // it waits for no one here
		i.Resume()
	}
	return true
}

func (t *targets) went(i *content.Inspected) {
	t.detach(i)
	t.mu.Lock()
	told := t.told[i]
	delete(t.told, i)
	t.mu.Unlock()
	if told {
		t.s.Event("Target.targetDestroyed", map[string]any{"targetId": i.ID()})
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
	t.mu.Lock()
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

func (t *targets) info(c *Call) (any, error) {
	var in struct {
		Target string `json:"targetId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.Target == "" || in.Target == t.s.FrameID() {
		return map[string]any{"targetInfo": t.own()}, nil
	}
	if t.alone() {
		return nil, notAllowed
	}
	for _, m := range t.there() {
		if m["targetId"] == in.Target {
			return map[string]any{"targetInfo": m}, nil
		}
	}
	return nil, &Error{Code: invalidParams, Message: "No target with given id found"}
}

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
	if f, ok := t.s.root.target.(Fronter); ok && !t.alone() && t.shows(in.Target) {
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
	return id == t.s.FrameID()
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
	l := slices.DeleteFunc(append([]map[string]any{t.own()}, t.there()...), func(m map[string]any) bool { return !fits(filter, m["type"].(string)) })
	return map[string]any{"targetInfos": l}, nil
}

// there describes what the page has now.
func (t *targets) there() (l []map[string]any) {
	if t.s.page == nil {
		return nil
	}
	t.s.page.WatchTargets(&content.Watcher{
		Came: func(i *content.Inspected, _ bool) bool {
			t.mu.Lock()
			on := t.attached[i] != nil
			t.mu.Unlock()
			l = append(l, t.describe(i, on))
			return false
		},
	})()
	return l
}

func (t *targets) page(p *content.Page) {
	if t.discover != nil && fits(t.discover, "page") {
		t.s.Event("Target.targetInfoChanged", map[string]any{"targetInfo": t.own()})
	}
	t.watch()
}

func (t *targets) close() {
	t.mu.Lock()
	t.over = true
	var l []*Session
	for _, a := range t.attached {
		l = append(l, a.session)
	}
	clear(t.attached)
	t.mu.Unlock()
	if t.stop != nil {
		t.stop()
		t.stop = nil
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
