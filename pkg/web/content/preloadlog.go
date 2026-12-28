package content

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/darianmavgo/gomium/web/dom"
)

// What speculation rules a page has and what has become of the pages that they want, for
// the developer tools (inspector_preload_agent.cc and content's preload_handler.cc).

// RuleSet is what one script or file has of speculation rules.
type RuleSet struct {
	num        int
	Source     string
	Node       *dom.Node // the script, or nil if it is a file
	URL        string    // of the file
	Request    string    // that brought it
	Wrong, Why string    // the kind of the first error, as in the protocol, and its text
	Tag        string
}

var ruleSets atomic.Int64

// ID names the set.
func (r *RuleSet) ID() string { return ruleSetID(r.num) }

func ruleSetID(num int) string { return strconv.Itoa(os.Getpid()) + "." + strconv.Itoa(num) }

// PreloadKey is what is tried for a page, as in the protocol.
type PreloadKey struct {
	Action string // Prefetch, Prerender or PrerenderUntilScript
	URL    string
	Form   bool
	Hint   string // "", Blank or Self
}

// Preload is a try to have a page before somebody goes there.
type Preload struct {
	PreloadKey
	Pipeline, Request string
	Status, Detail    string // as in the protocol
}

// PreloadSource is what wants a page.
type PreloadSource struct {
	PreloadKey
	Sets  []string
	Links []*dom.Node
}

// PreloadWatcher is told of the rules and tries of a page. Tried may be called on any
// goroutine, the others on the page's; all must return at once.
type PreloadWatcher struct {
	Added   func(*RuleSet)
	Removed func(id string)
	Tried   func(Preload)
	Sources func([]PreloadSource)
}

type preloadLog struct {
	mu     sync.Mutex
	sets   []*RuleSet
	tries  []*preloadTry
	watch  []*PreloadWatcher
	queued bool // the page looks at its rules soon
}

type preloadTry struct {
	Preload
	page  string // the address asked for
	links []int
	rule  wanted
	ahead bool // it is of what is asked for, and not of a prerender
	gone  bool
}

var preloadActions = map[string]string{"prefetch": "Prefetch", "prerender": "Prerender", "prerender_until_script": "PrerenderUntilScript"}

func (w *wanted) key() PreloadKey {
	return PreloadKey{Action: preloadActions[w.action], URL: w.address, Form: w.form, Hint: w.hint}
}

func (l *preloadLog) tell(f func(*PreloadWatcher)) {
	for _, w := range l.watch {
		f(w)
	}
}

func (l *preloadLog) added(s *RuleSet) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sets = append(l.sets, s)
	l.tell(func(w *PreloadWatcher) { w.Added(s) })
}

// try begins one for w, or returns nil if there is one that still counts: what failed isn't
// tried again as long as it is wanted, and what was used or got too old only when somebody
// comes to a link.
func (l *preloadLog) try(w wanted, page string, there func() bool) *preloadTry {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, t := range l.tries {
		if !t.ahead || t.page != page || t.rule.action != w.action || t.rule.hint != w.hint || t.rule.form != w.form || t.rule.address != w.address {
			continue
		}
		if w.eager == "immediate" || t.Status == "Failure" || t.Status == "" || there() {
			return nil
		}
		t.gone = true
		l.tries = slices.Delete(l.tries, i, i+1)
		break
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	t := &preloadTry{page: page, links: w.links, rule: w, ahead: true, Preload: Preload{PreloadKey: w.key(), Pipeline: fmt.Sprintf("%X", id)}}
	// Before a page is prerendered, it is asked for as for a prefetch.
	t.Action, t.Form, t.Hint = "Prefetch", false, ""
	l.tries = append(l.tries, t)
	return t
}

// prerender adds the try to prerender the page of t. Gomium has no prerendering. Chromium
// has none either as long as the tools are at the page alone, as here, and says this.
func (l *preloadLog) prerender(t *preloadTry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	o := &preloadTry{page: t.page, links: t.links, rule: t.rule, Preload: Preload{PreloadKey: t.rule.key(), Pipeline: t.Pipeline, Status: "Failure", Detail: "PrerenderingDisabledByDevTools"}}
	l.tries = append(l.tries, o)
	l.tell(func(w *PreloadWatcher) { w.Tried(o.Preload) })
}

func (l *preloadLog) set(t *preloadTry, status, detail string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.setLocked(t, status, detail)
}

func (l *preloadLog) setLocked(t *preloadTry, status, detail string) {
	if t.gone {
		return
	}
	for _, o := range l.tries {
		if o == t || t.ahead && o.ahead && o.page == t.page && o.Status != "Failure" && o.Status != "Success" {
			o.Status, o.Detail, o.Request = status, detail, t.Request
			l.tell(func(w *PreloadWatcher) { w.Tried(o.Preload) })
		}
	}
}

// share has t go on as the try that there is for the same page, if there is one.
func (l *preloadLog) share(t *preloadTry) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	i := slices.IndexFunc(l.tries, func(o *preloadTry) bool {
		return o != t && o.ahead && o.page == t.page && o.Status != "Failure" && o.Status != "Success"
	})
	if i < 0 {
		return false
	}
	o := l.tries[i]
	if o.Status == "" {
		return true // what comes of it is told of both
	}
	t.Request, t.Status, t.Detail = o.Request, "Running", "PrefetchNotFinishedInTime"
	l.tell(func(w *PreloadWatcher) { w.Tried(t.Preload) })
	if o.Status != t.Status {
		t.Status, t.Detail = o.Status, o.Detail
		l.tell(func(w *PreloadWatcher) { w.Tried(t.Preload) })
	}
	return true
}

// runs hears that the page of t is asked for by the request with that ID.
func (l *preloadLog) runs(t *preloadTry, id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	t.Request = id
	l.setLocked(t, "Running", "PrefetchNotFinishedInTime")
}

// evict ends the tries for page.
func (l *preloadLog) evict(page, why string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.drop(why, func(t *preloadTry) bool { return t.page == page })
}

func (l *preloadLog) drop(why string, which func(*preloadTry) bool) {
	l.tries = slices.DeleteFunc(l.tries, func(t *preloadTry) bool {
		if !which(t) {
			return false
		}
		if t.ahead && t.Status != "" && t.Status != "Success" {
			t.Status, t.Detail = "Failure", why
			l.tell(func(w *PreloadWatcher) { w.Tried(t.Preload) })
		}
		t.gone = true
		return true
	})
}

// watchRules has the page hear of changes from now on.
func (p *Page) watchRules() { _, _ = p.Runtime.Call("__watchRules") }

// rulesChange looks soon at what the rules still want.
func (p *Page) rulesChange() {
	if p.spec == nil {
		return
	}
	l := &p.spec.log
	l.mu.Lock()
	again := l.queued
	l.queued = true
	l.mu.Unlock()
	if !again {
		p.Runtime.PostAll(p.rulesChanged)
	}
}

// rulesChanged forgets the sets that have gone and what nothing wants any more, and tells
// what wants the rest.
func (p *Page) rulesChanged() {
	l := &p.spec.log
	v, _ := p.Runtime.Call("__rulesGone")
	text, _ := v.(string)
	var gone []int
	_ = json.Unmarshal([]byte(text), &gone)
	l.mu.Lock()
	l.queued = false
	tries, watched := slices.Clone(l.tries), len(l.watch) > 0
	l.mu.Unlock()

	var all []wanted
	if watched {
		all = p.wanted("all", nil)
	}
	var lost []*preloadTry
	for _, t := range tries {
		if !p.stillWanted(t, all, watched) {
			lost = append(lost, t)
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.drop("PrefetchEvictedAfterCandidateRemoved", func(t *preloadTry) bool { return slices.Contains(lost, t) })
	for _, t := range lost {
		if t.ahead && !slices.ContainsFunc(l.tries, func(o *preloadTry) bool { return o.ahead && o.page == t.page }) {
			p.spec.pages.Drop(t.page)
			if t.rule.eager == "immediate" && t.Request != "" {
				p.spec.sent--
			}
			for eager, names := range p.spec.pointed {
				p.spec.pointed[eager] = slices.DeleteFunc(names, func(name string) bool { return name == t.page })
			}
		}
	}
	l.sets = slices.DeleteFunc(l.sets, func(s *RuleSet) bool {
		if !slices.Contains(gone, s.num) {
			return false
		}
		l.tell(func(w *PreloadWatcher) { w.Removed(s.ID()) })
		return true
	})
	if watched {
		sources := p.sources(all)
		l.tell(func(w *PreloadWatcher) { w.Sources(sources) })
	}
}

func (p *Page) stillWanted(t *preloadTry, all []wanted, known bool) bool {
	same := func(w wanted) bool { return w.key() == t.rule.key() }
	if known {
		return slices.ContainsFunc(all, same)
	}
	links, _ := json.Marshal(t.links)
	if yes, _ := p.Runtime.Call("__stillWanted", t.rule.action, t.rule.hint, t.rule.form, t.rule.address, string(links)); yes == true {
		return true
	}
	all = p.wanted("all", nil)
	i := slices.IndexFunc(all, same)
	if i >= 0 {
		t.links = all[i].links
	}
	return i >= 0
}

func (p *Page) sources(all []wanted) []PreloadSource {
	out := []PreloadSource{}
	for _, w := range all {
		s := PreloadSource{PreloadKey: w.key()}
		for _, num := range w.sets {
			s.Sets = append(s.Sets, ruleSetID(num))
		}
		for _, id := range w.links {
			if n := p.JSDOM.Node(id); n != nil {
				s.Links = append(s.Links, n)
			}
		}
		out = append(out, s)
	}
	return out
}

// PreloadsOff reports whether the user wants no page before going there.
func (p *Page) PreloadsOff() bool {
	return p.fetcher != nil && p.fetcher.Mode().Get("preference.net.network_prediction_options") == "2"
}

// WatchPreloads tells w of the tries and rules that there are, and from then on what is
// new, until stop is called.
func (p *Page) WatchPreloads(w *PreloadWatcher) (stop func()) {
	if p.Runtime == nil || p.JSDOM == nil {
		return func() {}
	}
	l := &p.speculation().log
	l.mu.Lock()
	for _, prerender := range []bool{false, true} {
		for _, t := range l.tries {
			if t.ahead != prerender && t.Status != "" {
				w.Tried(t.Preload)
			}
		}
	}
	for _, s := range l.sets {
		w.Added(s)
	}
	l.watch = append(l.watch, w)
	some := len(l.sets) > 0
	l.mu.Unlock()
	p.watchRules()
	if some {
		p.rulesChange()
	}
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.watch = slices.DeleteFunc(l.watch, func(o *PreloadWatcher) bool { return o == w })
	}
}
