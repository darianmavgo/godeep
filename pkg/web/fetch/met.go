package fetch

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/web/cookies"
)

// CookieStep is a request that may leave cookies behind, or an answer that sets some.
// It is noted also when no tools are open, so it has only what Notes needs.
type CookieStep struct {
	Framed   bool   // a frame in the page asks
	ID       string // of the request
	Document string // see Sent
	URL      string
	Site     string // of the page in the address bar; "" in a frame of another site
	Set      bool
	Open     bool // the developer tools were

	jar    *cookies.CookieJar
	asked  cookies.Asked
	answer http.Header
}

// Notes is what there is to say of the cookies: by the jar as it is now, which may
// have lost some since the step.
func (s *CookieStep) Notes() []cookies.Note {
	if s.Set {
		return s.jar.NotesOnSet(s.asked, s.answer)
	}
	all, _ := s.jar.Consider(s.asked)
	return cookies.NotesOn(s.asked, all)
}

const maxMet = 1000

// Cookies is the CookieSteps there have been of late, and fn is told of each new one
// until stop: as with Listen.
func (w *Watch) Cookies(fn func(*CookieStep)) (before []*CookieStep, stop func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.meeting == nil {
		w.meeting = map[int]func(*CookieStep){}
	}
	w.next++
	id := w.next
	w.meeting[id] = fn
	return slices.Clone(w.met), func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		delete(w.meeting, id)
	}
}

// meets notes a CookieStep; answer is nil for the request.
func (t *watched) meets(answer http.Header) {
	asked := t.asked
	asked.Before = time.Now()
	s := &CookieStep{ID: t.id, Document: t.document, Framed: t.frame != "", URL: t.asked.URL.String(), Site: SiteFor(t.top), Set: answer != nil, jar: t.jar, asked: asked, answer: answer}
	if t.kind() == "document" {
		s.Site = SiteFor(t.asked.URL)
	}
	w := t.w
	w.mu.Lock()
	defer w.mu.Unlock()
	s.Open = w.some.Load() || len(w.meeting) > 0
	if len(w.met) == maxMet {
		w.met = slices.Delete(w.met, 0, 1)
	}
	w.met = append(w.met, s)
	for _, fn := range w.meeting {
		fn(s)
	}
}

// SiteFor is the address that stands for the site of a page; "" for none.
func SiteFor(page *url.URL) string {
	if page == nil {
		return ""
	}
	if s := cookies.PartitionKey(page, page, false); s != "" {
		return s + "/"
	}
	return ""
}

// After reports whether the request with the ID a began after that with the ID b, or
// is the same.
func After(a, b string) bool {
	n := func(id string) int {
		_, s, _ := strings.Cut(id, ".")
		s, _, _ = strings.Cut(s, ".")
		i, _ := strconv.Atoi(s)
		return i
	}
	return n(a) >= n(b)
}
