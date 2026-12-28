package content

import (
	"context"
	"errors"
	"strings"

	"godeep/pkg/web/fetch"
)

// What the console says of files that couldn't be loaded (blink's FrameConsole).

// send makes a request of p and notes in the console why it failed, if it did. It may be
// called on any goroutine.
func (p *Page) send(ctx context.Context, req fetch.Request) (*fetch.Response, error) {
	id, named := "", req.Named
	req.Named = func(s string) {
		id = s
		if named != nil {
			named(s)
		}
	}
	res, err := p.fetcher.Do(ctx, req)
	if fetch.Watched(ctx) {
		p.noteLoad(req, id, res, err)
	}
	return res, err
}

func (p *Page) noteLoad(req fetch.Request, id string, res *fetch.Response, err error) {
	if status := statusOf(err); status != 0 {
		p.noteStatus(status, req.URL, requestOf(err))
		return
	}
	switch {
	case err == nil:
		if res != nil && res.StatusCode >= 400 && req.Dest != "document" && req.Dest != "iframe" {
			p.noteStatus(res.StatusCode, res.URL, res.Request)
		}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded), errors.Is(err, errEventStream), req.Dest == "document", req.Dest == "iframe":
	case !errors.Is(err, fetch.ErrCORS):
		p.noteUnloaded(req.URL, id, err)
	case req.Dest == "audio" || req.Dest == "video":
		defer p.refused(err, req.Dest, req.URL)
		fallthrough
	default: // who asked says that first, see noteUnread
		q := p.tells()
		if q == nil {
			return
		}
		q.devtoolsMu.Lock()
		if q.unread == nil || len(q.unread) == 100 {
			q.unread = map[string]string{}
		}
		q.unread[req.URL] = id
		q.devtoolsMu.Unlock()
	}
}

// noteUnread is for a request that another site refused, after the console has said so.
func (p *Page) noteUnread(address string, err error) {
	q := p.tells()
	if q == nil {
		return
	}
	q.devtoolsMu.Lock()
	id, ok := q.unread[address]
	delete(q.unread, address)
	q.devtoolsMu.Unlock()
	if ok {
		p.noteUnloaded(address, id, err)
	}
}

// sayRefused writes that another site did not let the page have what it asked for as kind.
func (p *Page) sayRefused(err error, kind, address, origin string) {
	text := fetch.CORSMessage(err, kind, address, origin)
	p.logConsole("error", text)
	q := p.tells()
	if q == nil {
		return
	}
	q.showEntry(p.placed(address, ConsoleEntry{Source: FromJavaScript, Level: "error", Category: aboutCORS, URL: p.address(), Text: text}))
	q.showConsole("error", text, FromJavaScript)
	p.noteUnread(address, err)
}

func (p *Page) noteUnloaded(address, id string, err error) {
	e := ConsoleEntry{Source: FromNetwork, Level: "error", URL: address, Request: id,
		Text: "Failed to load resource: net::" + strings.TrimPrefix(fetch.ErrorCode(err), "NET::")}
	if errors.Is(err, fetch.ErrCORS) {
		e.Category = aboutCORS
	}
	p.tells().showEntry(p.placed(address, e))
}

// waited is a request that a script stands still for.
type waited struct {
	address string
	frames  []fetch.StackFrame
}

// placed is e, which tells of the request for address, with the place in the script that
// waits for it, if one does: V8 knows that only while the script runs.
func (p *Page) placed(address string, e ConsoleEntry) ConsoleEntry {
	if w := p.waits.Load(); w != nil && w.address == address && len(w.frames) > 0 {
		e.URL, e.Line, e.Frames = w.frames[0].URL, w.frames[0].Line, w.frames
	}
	return e
}

// warnOfScript is a warning about what the script that runs now does.
func (p *Page) warnOfScript(text string) {
	p.logConsole("warn", text)
	e := ConsoleEntry{Source: FromJavaScript, Level: "warn", Text: text, URL: p.address()}
	for _, s := range p.Runtime.StackFrames(200) {
		e.Frames = append(e.Frames, fetch.StackFrame(s))
	}
	if len(e.Frames) > 0 {
		e.URL, e.Line = e.Frames[0].URL, e.Frames[0].Line
	}
	q := p.tells()
	if q == nil {
		return
	}
	q.showEntry(e)
	q.showConsole("warn", text, FromJavaScript)
}

// address is the one of the document or worker, as the console names it.
func (p *Page) address() string {
	if u := p.docSeen().url; u != nil && !p.srcdoc && !p.blank {
		return u.String()
	}
	return p.Address()
}

// aboutCORS is the category of what the console's setting "CORS errors" leaves out.
const aboutCORS = "cors"

// noteLine is a note about the line of the document or file at, 0 for none.
func (p *Page) noteLine(source, level, text, at string, line int) {
	p.logConsole(level, text)
	q := p.tells()
	if q == nil {
		return
	}
	q.showNote(source, level, text, at, line)
	q.showConsole(level, text, source)
}

// noteHere is a note about what a script does now, with its place in it.
func (p *Page) noteHere(source, level, text string) {
	p.logConsole(level, text)
	q := p.tells()
	if q == nil {
		return
	}
	e := ConsoleEntry{Source: source, Level: level, Text: text}
	for _, s := range p.Runtime.StackFrames(1) { // SourceLocation::Capture has one
		e.Frames = append(e.Frames, fetch.StackFrame(s))
	}
	if len(e.Frames) > 0 {
		e.URL, e.Line = e.Frames[0].URL, e.Frames[0].Line
	}
	q.showEntry(e)
	q.showConsole(level, text, source)
}
