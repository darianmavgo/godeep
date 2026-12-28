package gomiumgio

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/fetch"
)

// step is what is known of an entry of Tab.history besides its address.
type step struct {
	doc   int    // its document: a step to another entry of that loads nothing
	state string // history.state
	title string // "": not known
	nav   content.NavEntry
	// skip is for an entry that the page left by itself, before the user had
	// done anything in it. As in Chromium, Back passes it by: else a page could
	// keep the user.
	skip bool
	// gone is why its page isn't kept (content.Page.WhyNotKept); "": it never was here.
	gone string
}

// push adds target to the history after the entry shown, in the place of what
// followed.
func (w *Tab) push(target string, s step) {
	w.history = append(w.history[:min(w.at+1, len(w.history))], target)
	w.at = len(w.history) - 1
	w.places.drop(w.at)
	w.setStep(w.at, s)
}

func (w *Tab) setStep(i int, s step) {
	if w.steps == nil {
		w.steps = map[int]step{}
	}
	w.steps[i] = s
}

// trail is the history of a tab at some moment.
type trail struct {
	history []string
	at      int
	places  places
	steps   map[int]step
	froms   map[int]content.Referral
}

// mark keeps the history as it is, for when the load that begins brings no page:
// it is stopped, or was of a download.
func (w *Tab) mark() {
	if w.before != nil {
		return
	}
	w.before = &trail{slices.Clone(w.history), w.at, w.places, maps.Clone(w.steps), maps.Clone(w.froms)}
	w.before.places.y = maps.Clone(w.places.y)
}

// restore makes the history what it was at the mark.
func (w *Tab) restore() {
	if b := w.before; b != nil {
		w.history, w.at, w.places, w.steps, w.froms, w.before = b.history, b.at, b.places, b.steps, b.froms, nil
	}
}

// newDoc is the step to a document that is yet to be loaded.
func (w *Tab) newDoc() step {
	w.docs++
	return step{doc: w.docs, nav: content.NavEntry{Key: content.NewID(), ID: content.NewID()}}
}

// newDocHere is newDoc for one that takes the place of the entry w.at with the
// address to.
func (w *Tab) newDocHere(was, to string) step {
	s := w.newDoc()
	if old := w.steps[w.at].nav.Key; old != "" && content.SameSite(was, to) {
		s.nav.Key = old
	}
	return s
}

// entry is what a page may know of the i-th entry.
func (w *Tab) entry(i int) content.HistoryEntry {
	s := w.steps[i]
	if s.nav.Key == "" {
		s.nav.Key, s.nav.ID = content.NewID(), content.NewID()
		w.setStep(i, s)
	}
	return content.HistoryEntry{URL: w.history[i], State: s.state, NavEntry: s.nav}
}

// showsAt reports whether the page in the window is the one of the entry w.at,
// and not one that is to be left for that.
func (w *Tab) showsAt() bool { return w.web.has() && w.places.shown == w.at+1 }

// span is the entries around i of the same document: from the first up to end.
func (w *Tab) span(i int) (first, end int) {
	first, end = i, i+1
	for first > 0 && w.steps[first-1].doc == w.steps[i].doc {
		first--
	}
	for end < len(w.history) && w.steps[end].doc == w.steps[i].doc {
		end++
	}
	return first, end
}

// past is what the page of the entry w.at is to know of the history.
func (w *Tab) past() *content.History {
	if w.at < 0 || w.at >= len(w.history) {
		return nil
	}
	first, end := w.span(w.at)
	h := &content.History{Before: first, After: len(w.history) - end, At: w.at - first}
	for i := first; i < end; i++ {
		h.Entries = append(h.Entries, w.entry(i))
	}
	here := w.history[w.at]
	for i := first - 1; i >= 0 && content.SameSite(w.history[i], here); i-- {
		h.Back = append(h.Back, w.entry(i))
	}
	slices.Reverse(h.Back)
	for i := end; i < len(w.history) && content.SameSite(w.history[i], here); i++ {
		h.Forward = append(h.Forward, w.entry(i))
	}
	b := w.before
	switch {
	case w.comes == "reload":
		h.Type = "reload"
	case w.comes == "back_forward":
		h.Type, h.NotKept = "traverse", cmp.Or(w.steps[w.at].gone, "SessionRestored")
	case b == nil || len(b.history) == 0 || b.at == w.at: // a tab begins with an empty page, whose place the first takes
		h.Type = "replace"
	default:
		h.Type = "push"
	}
	if b != nil && b.at >= 0 && b.at < len(b.history) && content.SameSite(b.history[b.at], here) {
		s := b.steps[b.at]
		h.From = &content.HistoryEntry{URL: b.history[b.at], State: s.state, NavEntry: s.nav}
	}
	return h
}

// usedPage notes that the user has done something in the page shown: Back goes to
// all of its entries.
func (w *Tab) usedPage() {
	if !w.web.used || w.places.shown == 0 || w.places.shown > len(w.history) {
		return
	}
	first, end := w.span(w.places.shown - 1)
	for i := first; i < end; i++ {
		if s := w.steps[i]; s.skip {
			s.skip = false
			w.steps[i] = s
		}
	}
}

// passBy is for a page that goes on by itself: if the user has done nothing in
// it, Back and Forward pass by its entries. Back would only be sent on again.
func (w *Tab) passBy() {
	if w.web.used || !w.showsAt() {
		return
	}
	w.mark()
	first, end := w.span(w.at)
	for i := first; i < end; i++ {
		s := w.steps[i]
		s.skip = true
		w.setStep(i, s)
	}
}

// stepTo is the entry that Back (d is -1) or Forward (1) goes to.
func (w *Tab) stepTo(d int) (i int, ok bool) {
	w.usedPage()
	for i = w.at + d; i >= 0 && i < len(w.history); i += d {
		if !w.steps[i].skip {
			return i, true
		}
	}
	return 0, false
}

func (w *Tab) can(d int) bool {
	_, ok := w.stepTo(d)
	return ok
}

func (w *Tab) goBack(d int) {
	if i, ok := w.stepTo(d); ok {
		w.traverse(i)
	}
}

// traverse goes to the i-th entry: within the document that is shown, or by
// loading its page.
func (w *Tab) traverse(i int) {
	if i < 0 || i >= len(w.history) || i == w.at {
		return
	}
	first, end := w.span(w.at)
	if i < first || i >= end || !w.showsAt() || w.loading && !w.live || !w.takeBack(awayWait) || w.web.page == nil {
		if !w.mayGo(false, func() { w.traverse(i) }) {
			return
		}
		if w.showsAt() && content.SameSite(w.history[w.at], w.history[i]) && w.takeBack(awayWait) && w.web.page != nil {
			to, user := w.entry(i), !w.byPage
			w.script(func(p *content.Page, _ *dom.Node) content.ClickResult {
				p.TraverseAway(to, user)
				return content.ClickResult{}
			}, func(content.ClickResult) {})
		}
		if k := w.takeKept(i); k != nil {
			w.showKept(k, i)
			return
		}
		w.mark()
		w.at = i
		w.comes = "back_forward"
		w.navigate(w.history[i], false)
		w.comes = ""
		return
	}
	w.keepPlace()
	w.at, w.places.shown = i, i+1
	to, user := w.history[i], !w.byPage
	w.setAddress(addressText(to))
	w.script(func(p *content.Page, _ *dom.Node) content.ClickResult {
		p.Traverse(i-first, to, user)
		return content.ClickResult{}
	}, func(res content.ClickResult) {
		w.applyWebResult(res, 0)
		if ws := &w.web; w.at == i && ws.page != nil && !ws.page.ScrollFree && !ws.page.HoldsScroll() {
			w.scrollToPlace()
		}
		w.poke()
	})
}

// scrollToPlace shows the part of the page that was shown at the entry w.at.
func (w *Tab) scrollToPlace() {
	if y, been := w.places.y[w.at]; been {
		ws := &w.web
		w.scrollWebBy(min(y, ws.scrollMx) - ws.scrollY)
		ws.goal = scrollGoal{y: y}
	}
}

// keyed is the entry with the key, -1 if there is none.
func (w *Tab) keyed(key string) int {
	for i, s := range w.steps {
		if s.nav.Key == key && i < len(w.history) {
			return i
		}
	}
	return -1
}

// noPage does what an address that is typed asks for if it stands for no page:
// it runs a script in the page shown, or nothing for one of another app's, which
// none has registered for.
func (w *Tab) noPage(target string) bool {
	if w.byPage || !w.web.has() || w.err != nil {
		return false
	}
	switch fetch.SchemeOf(target) {
	case "javascript":
		if notCode.MatchString(target) {
			return false
		}
		// The browser's own pages are not to be changed by what a site has the
		// user type.
		if !isBuiltInURL(w.web.url()) && w.takeBack(awayWait) && w.web.page != nil {
			w.script(func(p *content.Page, _ *dom.Node) content.ClickResult {
				p.RunAddress(target, true)
				return content.ClickResult{}
			}, func(res content.ClickResult) {
				w.applyWebResult(res, 0)
				w.poke()
			})
		}
	case "mailto", "tel":
	default:
		return false
	}
	w.typed = false
	if w.at < len(w.history) {
		w.setAddress(addressText(w.history[w.at]))
	}
	return true
}

// pasted takes javascript: from what has come into the address bar in one piece,
// as Chromium does: else a site could have the user paste a script that then acts
// in their name. Who types that means it.
func (w *Tab) pasted() {
	text, before := w.bar.Text(), w.barWas
	if len(text) > len(before)+1 && fetch.SchemeOf(text) == "javascript" && fetch.SchemeOf(before) != "javascript" {
		for fetch.SchemeOf(text) == "javascript" {
			_, text, _ = strings.Cut(text, ":")
			text = strings.TrimSpace(text)
		}
		w.bar.SetText(text)
		w.bar.SetCaret(len([]rune(text)), len([]rune(text)))
	}
	w.barWas = text
}

// toFragment shows target if that is a part of the page shown.
func (w *Tab) toFragment(target string) bool {
	if !w.showsAt() || w.err != nil || w.loading && !w.live || !strings.Contains(target, "#") || strings.Contains(target, "\n") {
		return false
	}
	if at, _, _ := strings.Cut(w.web.url(), "#"); !strings.HasPrefix(target, at+"#") || !w.takeBack(awayWait) || w.web.page == nil {
		return false
	}
	w.script(func(p *content.Page, _ *dom.Node) (res content.ClickResult) {
		res.ScrollTo, _ = p.GoToFragment(target)
		return res
	}, func(res content.ClickResult) {
		w.applyWebResult(res, 0)
		w.poke()
	})
	return true
}

// forgetOthers leaves only the entry that is shown in the history, and reports whether
// that can be done.
func (w *Tab) forgetOthers() bool {
	if len(w.history) == 1 && w.before != nil && len(w.before.history) == 0 {
		return true // the first page of a tab is still to come, and there are no others
	}
	if w.before != nil || !w.showsAt() || w.web.page == nil {
		return false
	}
	w.keepPlace()
	i := w.at
	for _, k := range w.kept {
		k.close()
	}
	w.kept = nil
	w.history, w.at = []string{w.history[i]}, 0
	w.steps = map[int]step{0: w.steps[i]}
	w.froms = map[int]content.Referral{0: w.froms[i]}
	y, been := w.places.y[i]
	if w.places = (places{shown: 1}); been {
		w.places.y = map[int]float64{0: y}
	}
	past := w.past()
	past.Type = "" // the page has not come anew
	w.script(func(p *content.Page, _ *dom.Node) content.ClickResult {
		p.Around(past)
		return content.ClickResult{}
	}, func(content.ClickResult) {})
	return true
}

// awayWait is how long a step in the history waits for the page's scripts.
const awayWait = 500 * time.Millisecond

// takeSteps does to the history what the page has asked for.
func (w *Tab) takeSteps() {
	for _, s := range w.web.page.TakeSteps() {
		if !w.showsAt() {
			return // the page is being left
		}
		switch {
		case s.Do == content.HistoryGo && s.Key == "" && w.err != nil && w.at+s.Go < 0: // Back to safety, from the first page
			w.navigate(HomeURL, true)
			return
		case s.Do == content.HistoryGo:
			i := w.at + s.Go
			if s.Key != "" {
				i = w.keyed(s.Key)
			}
			w.traverse(i)
			return
		case s.Do == content.HistoryAt:
			if i := w.keyed(s.Key); i >= 0 && w.steps[i].doc == w.steps[w.at].doc {
				w.at, w.places.shown = i, i+1
				w.setAddress(addressText(w.history[i]))
			}
		case s.Do == content.HistoryNav:
			now := w.steps[w.at]
			now.nav.Nav = s.Nav
			w.setStep(w.at, now)
		case s.Do == content.HistoryManual:
			now := w.steps[w.at]
			now.nav.Manual = s.Manual
			w.setStep(w.at, now)
		case s.Do == content.HistoryRestore:
			w.scrollToPlace()
		case s.Push:
			w.usedPage()
			from := w.steps[w.at]
			if !w.web.page.ScrollFree {
				if w.places.y == nil {
					w.places.y = map[int]float64{}
				}
				w.places.y[w.at] = s.Y
			}
			w.passBy()
			led := w.froms[w.at]
			w.push(s.URL, step{doc: from.doc, state: s.State, nav: s.NavEntry})
			w.places.shown = w.at + 1
			w.froms[w.at] = led
			w.visited(s.URL)
		default:
			now := w.steps[w.at]
			now.state = s.State
			if s.Key != "" {
				now.nav = s.NavEntry
			}
			w.setStep(w.at, now)
			if s.URL != w.history[w.at] {
				w.history[w.at] = s.URL
				w.visited(s.URL)
			}
		}
	}
}

// visited puts a visit to the page shown, at the address u, in the browser's
// history.
func (w *Tab) visited(u string) {
	w.noted.url, w.noted.title = u, w.title()
	w.titled(strings.TrimSpace(w.web.title()))
	w.win.recordHistory(u, w.noted.title)
}

// noteTitle brings the title of the visit up to date.
func (w *Tab) noteTitle() {
	if w.noted.url == "" || !w.showsAt() || w.history[w.at] != w.noted.url {
		return
	}
	t := strings.TrimSpace(w.web.title())
	if w.titled(t); t != "" && t != w.noted.title {
		w.noted.title = t
		w.win.titleHistory(w.noted.url, t)
	}
}
