package devtools

import (
	"strings"
	"sync"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// While the tab is on its way to another page, what a client asks of the page waits for that
// one (DevToolsSession::SuspendSendingMessagesToAgent). What Chromium's browser process
// answers, or does before it asks the page, doesn't wait, nor do the commands that
// interrupt a script.

// ofPage are the domains whose commands wait, with those that don't.
var ofPage = map[string]string{
	"Accessibility": "", "Animation": "", "CSS": "", "CacheStorage": "", "CrashReportContext": "", "DOM": "", "DOMDebugger": "", "DOMSnapshot": "",
	"DOMStorage": "", "Debugger": "", "EventBreakpoints": "", "FileSystem": "", "HeapProfiler": "", "IndexedDB": "", "LayerTree": "", "Overlay": "",
	"Performance": "", "Profiler": "", "Runtime": "runIfWaitingForDebugger",
}

// ofPageToo are those of domains whose others don't.
var ofPageToo = map[string]bool{
	"Page.createIsolatedWorld": true, "Page.getFrameTree": true, "Page.getLayoutMetrics": true, "Page.getResourceContent": true, "Page.getResourceTree": true,
	"Page.searchInResource": true, "Network.replayXHR": true,
}

// soonAsks is how long a page that a client has asked for may take until its request goes out.
// It may never go: another part of the same document, or a program for the address.
const soonAsks = time.Second

type leaving struct {
	worker bool // the page is that of a worker whose script hasn't come yet
	s      *Session
	stop   func()

	mu    sync.Mutex
	on    bool
	id    string // of the request for the document, once it is out
	turn  int    // counts what on was set for
	waits []func()
}

func newLeaving(s *Session) *leaving {
	l := &leaving{s: s}
	l.stop = s.target.Watch().Listen(l.step)
	return l
}

func (l *leaving) waitsFor(method string) bool {
	if hurried[method] {
		return false
	}
	if l.worker && method == "Network.loadNetworkResource" { // which asks with what the worker has
		return true
	}
	domain, name, _ := strings.Cut(method, ".")
	but, ok := ofPage[domain]
	return ok && but != name || ofPageToo[method]
}

// keep has do wait if method is to, and reports whether.
func (l *leaving) keep(method string, do func()) bool {
	if l == nil || !l.waitsFor(method) {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.on {
		l.waits = append(l.waits, do)
	}
	return l.on
}

// begins is for a page that the client wants from address.
func (l *leaving) begins(address string) {
	if l == nil {
		return
	}
	switch fetch.SchemeOf(address) {
	case "http", "https", "file", "about", "data", "blob": // those without a request end with the page
	default:
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.on {
		l.on, l.id = true, ""
		l.turn++
		l.until(soonAsks, func() bool { return l.id == "" })
	}
}

// until ends it after d if nothing else has begun and while is so, with mu.
func (l *leaving) until(d time.Duration, while func() bool) {
	turn := l.turn
	time.AfterFunc(d, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.turn == turn && while() {
			l.ends()
		}
	})
}

// ends lets all that waits go on, with mu.
func (l *leaving) ends() {
	l.on, l.id = false, ""
	l.turn++
	waits := l.waits
	l.waits = nil
	for _, do := range waits {
		do()
	}
}

// shows is told of the page that the tab has now.
func (l *leaving) shows(p *content.Page) {
	if l == nil || p == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.on && (l.id == "" || p.Request() == l.id) {
		l.ends()
	}
}

// step is told of the tab's requests.
func (l *leaving) step(step any) {
	switch t := step.(type) {
	case *fetch.Sent:
		if t.Kind == "document" && t.Frame == "" && t.Redirect == nil {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.on, l.id = true, t.ID
			l.turn++
		}
	case *fetch.Answered:
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.on && l.id == t.ID && (t.Status < 300 || t.Status > 399 || t.Header.Get("Location") == "") && !becomesPage(t) {
			l.ends()
		}
	case *fetch.Ended:
		l.mu.Lock()
		defer l.mu.Unlock()
		switch {
		case !l.on || l.id != t.ID:
		case t.Err != nil:
			l.ends()
		default: // the page is to come at once, but there may be none after all
			l.until(5*time.Second, func() bool { return true })
		}
	}
}

func (l *leaving) close() {
	if l == nil {
		return
	}
	l.stop()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.on, l.waits = false, nil
	l.turn++
}
