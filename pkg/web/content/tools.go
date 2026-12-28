package content

import (
	"errors"
	"time"

	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/js"
)

// What the developer tools (package devtools) do with a page.

// EvalAsPage has the policies for eval count again until ForTools is through.
func (p *Page) EvalAsPage() { p.Runtime.AllowEval(p.evalAllowed) }

// ForTools runs fn, which runs scripts for the person at the tools: the page's
// policies for eval are not for those.
func (p *Page) ForTools(fn func(r *js.Runtime)) error {
	if err := p.EnsureJS(); err != nil {
		return err
	}
	p.Runtime.AllowEval(true)
	p.Runtime.NeedTrust(p.csp.TrustedTypes(), true)
	defer func() {
		p.restrictEval()
		if p.stylesDirty {
			p.RefreshStyles()
		}
	}()
	fn(p.Runtime)
	return nil
}

// The sources of what the browser itself says in the console (ConsoleEntry.Source).
const (
	FromXML            = "xml"
	FromJavaScript     = "javascript"
	FromNetwork        = "network"
	FromStorage        = "storage"
	FromRendering      = "rendering"
	FromSecurity       = "security"
	FromDeprecation    = "deprecation"
	FromWorker         = "worker"
	FromViolation      = "violation"
	FromIntervention   = "intervention"
	FromRecommendation = "recommendation"
	FromOther          = "other"
)

// AddNote is AddConsole with the part of the browser that says it, as Chromium
// names them.
func (p *Page) AddNote(source, level, text string) { p.note(source, level, text, text) }

// WatchNotes has fn told of what the browser says from now on, from any goroutine. It
// returns what it has said, how much of that is gone, and what ends it.
func (p *Page) WatchNotes(fn func(ConsoleEntry)) (before []ConsoleEntry, gone int, stop func()) {
	p.devtoolsMu.Lock()
	defer p.devtoolsMu.Unlock()
	if p.noteWatch == nil {
		p.noteWatch = map[int]func(ConsoleEntry){}
	}
	p.noteWatches++
	id := p.noteWatches
	p.noteWatch[id] = fn
	return append(before, p.notes...), p.notesGone, func() {
		p.devtoolsMu.Lock()
		defer p.devtoolsMu.Unlock()
		delete(p.noteWatch, id)
	}
}

// ForgetNotes is for a console that was cleared.
func (p *Page) ForgetNotes() {
	p.devtoolsMu.Lock()
	defer p.devtoolsMu.Unlock()
	p.notes, p.notesGone = nil, 0
}

// maxNotes is how many Chromium keeps (console_message_storage.cc).
const maxNotes = 1000

// showNote gives those who watch what the browser says.
func (p *Page) showNote(source, level, text, url string, line int) {
	p.showEntry(ConsoleEntry{Source: source, Level: level, Text: text, URL: url, Line: line})
}

func (p *Page) showEntry(e ConsoleEntry) {
	if p == nil {
		return
	}
	e.Time = time.Now().UnixMilli()
	p.devtoolsMu.Lock()
	if e.Source == FromNetwork && e.Request != "" { // more than one part of the page may tell of it
		for _, had := range p.notes[max(0, len(p.notes)-50):] {
			if had.Request == e.Request && had.Text == e.Text {
				p.devtoolsMu.Unlock()
				return
			}
		}
	}
	if len(p.notes) == maxNotes {
		p.notes = append(p.notes[:0:0], p.notes[1:]...)
		p.notesGone++
	}
	p.notes = append(p.notes, e)
	var l []func(ConsoleEntry)
	for _, fn := range p.noteWatch {
		l = append(l, fn)
	}
	p.devtoolsMu.Unlock()
	for _, fn := range l {
		fn(e)
	}
	if p.onNote != nil && p.inspected == nil { // a target of its own has a console of its own
		p.onNote(e)
	}
}

// requestOf names the request that err is about, "" if it wasn't answered.
func requestOf(err error) string {
	var bad *fetch.StatusError
	if errors.As(err, &bad) {
		return bad.Request
	}
	var no *refusedScript
	if errors.As(err, &no) {
		return no.note.Request
	}
	return ""
}

// statusOf is the status of the answer that err is about; 0 if there was none.
func statusOf(err error) int {
	var bad *fetch.StatusError
	if errors.As(err, &bad) {
		return bad.Status
	}
	return 0
}
