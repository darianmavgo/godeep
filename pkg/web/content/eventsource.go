package content

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"godeep/board/clock"
	"godeep/pkg/web/fetch"
)

// Server-sent events (HTML §9.2). The script side is prelude/46_live.js.

// eventRetry is how long a source waits before it connects again, unless the
// server says otherwise.
const eventRetry = 3 * time.Second

// maxEvent is how long a line or the data of an event may get.
const maxEvent = 16 << 20

var errEventStream = fmt.Errorf("not an event stream: %w", context.Canceled) // the page leaves it

// An eventParser reads a stream of events, in parts as they come.
type eventParser struct {
	begun, cr bool   // past the byte order mark; the last byte was a CR
	line      []byte // what there is of the next line
	kind      string
	data      []byte
	has       bool // there was a data field
	id        string
	last      string // the id of the last event
	retry     time.Duration
	event     func(kind, data, id string)
}

// reset forgets what the last connection left unfinished.
func (e *eventParser) reset() {
	e.begun, e.cr, e.line, e.kind, e.data, e.has, e.id = false, false, nil, "", nil, false, e.last
}

func (e *eventParser) write(b []byte) error {
	for len(b) > 0 {
		if e.cr && b[0] == '\n' {
			b = b[1:]
			e.cr = false
			continue
		}
		e.cr = false
		i := bytes.IndexAny(b, "\r\n")
		if i < 0 {
			e.line = append(e.line, b...)
			break
		}
		e.line = append(e.line, b[:i]...)
		e.cr = b[i] == '\r'
		b = b[i+1:]
		if !e.begun {
			e.line = bytes.TrimPrefix(e.line, []byte("\xEF\xBB\xBF"))
			e.begun = true
		}
		e.take(e.line)
		e.line = e.line[:0]
	}
	if len(e.line) > maxEvent || len(e.data) > maxEvent {
		return errors.New("an event is too long")
	}
	return nil
}

func (e *eventParser) take(line []byte) {
	if len(line) == 0 {
		e.last = e.id
		if e.has {
			kind := e.kind
			if kind == "" {
				kind = "message"
			}
			e.event(kind, strings.ToValidUTF8(string(e.data[:len(e.data)-1]), "\uFFFD"), e.last)
		}
		e.kind, e.data, e.has = "", nil, false
		return
	}
	name, value, _ := bytes.Cut(line, []byte(":"))
	value = bytes.TrimPrefix(value, []byte(" "))
	switch string(name) {
	case "event":
		e.kind = strings.ToValidUTF8(string(value), "\uFFFD")
	case "data":
		e.data = append(append(e.data, value...), '\n')
		e.has = true
	case "id":
		if !bytes.ContainsRune(value, 0) {
			e.id = strings.ToValidUTF8(string(value), "\uFFFD")
		}
	case "retry":
		if len(value) > 0 && len(bytes.Trim(value, "0123456789")) == 0 {
			if ms, err := strconv.Atoi(string(value)); err == nil && ms <= 1<<31 {
				e.retry = time.Duration(ms) * time.Millisecond
			}
		}
	}
}

// eventsHost is what scripts ask of an EventSource: open and close.
func (p *Page) eventsHost(a []any) any {
	if len(a) < 2 {
		return nil
	}
	id := toIntAny(a[1])
	if stop := p.eventStops[id]; stop != nil && a[0] == "close" {
		stop()
		delete(p.eventStops, id)
	}
	if a[0] != "open" || len(a) < 4 || p.fetcher == nil {
		return nil
	}
	u, err := url.Parse(fmt.Sprint(a[2]))
	if err != nil {
		return nil
	}
	csp := p.csp
	if csp.Upgrades() {
		u = fetch.Upgraded(u)
	}
	at := p.askedAt(nil)
	refused := func(rule string) {
		r := fetch.Request{Method: http.MethodGet, URL: u.String(), Header: http.Header{"Accept": {"text/event-stream"}}, Dest: "eventsource", By: &fetch.Initiator{Type: "other"}}
		if ref := p.referrerFor(u); ref != "" {
			r.Header.Set("Referer", ref)
		}
		p.post(func() { // it asks once the script is through
			p.byParser(r.By)
			p.fetcher.TellRefused(p.withTop(p.ctxOrBG()), r, rule)
			_, _ = p.Runtime.Call("__esError", id, true)
		})
	}
	if p.connectAllowed(csp, u, nil, at) != nil {
		refused("csp")
		return nil
	}
	req := fetch.Request{Method: http.MethodGet, URL: u.String(), Mode: "cors", Credentials: "same-origin", Dest: "eventsource", InitiatorOrigin: p.initiator(),
		Allow: func(to *url.URL) error { return p.connectAllowed(csp, to, u, at) }}
	if a[3] == true {
		req.Credentials = "include"
	}
	if u, err = p.secured(u, req.Dest); err != nil {
		p.AddConsole("error", err.Error())
		refused("mixed-content")
		return nil
	}
	req.URL = u.String()
	referrer := p.referrerFor(u)
	ctx, cancel := context.WithCancel(p.ctxOrBG())
	if p.eventStops == nil {
		p.eventStops = map[int]context.CancelFunc{}
	}
	p.eventStops[id] = cancel
	p.spawn(func(context.Context) {
		defer cancel()
		p.readEvents(ctx, id, req, referrer)
	})
	return nil
}

// readEvents connects, and again when the connection ends, until ctx does or the
// server answers with something else.
func (p *Page) readEvents(ctx context.Context, id int, req fetch.Request, referrer string) {
	tell := func(fn string, args ...any) {
		p.post(func() { _, _ = p.Runtime.Call(fn, append([]any{id}, args...)...) })
	}
	if !strings.HasPrefix(req.URL, "http") {
		tell("__esError", true)
		return
	}
	origin, asked := "", ""
	req.Named = func(id string) { asked = id }
	parser := &eventParser{retry: eventRetry, event: func(kind, data, last string) {
		fetch.Tell(ctx, &fetch.Event{ID: asked, Name: kind, Last: last, Data: data, At: clock.Now()})
		tell("__esEvent", kind, data, last, origin)
	}}
	for {
		parser.reset()
		req.Header = http.Header{"Accept": {"text/event-stream"}, "Cache-Control": {"no-cache"}, "Pragma": {"no-cache"}}
		if referrer != "" {
			req.Header.Set("Referer", referrer)
		}
		if parser.last != "" {
			req.Header.Set("Last-Event-ID", parser.last)
		}
		begun, open, refused, long := time.Now(), false, "", int64(-1)
		e := NetworkEntry{Kind: "eventsource", Method: req.Method, URL: req.URL}
		req.OnHead = func(r *fetch.Response) {
			kind, _, err := mime.ParseMediaType(fetch.ContentType(r.Header))
			if errors.Is(err, mime.ErrInvalidMediaParameter) {
				err = nil
			}
			e.Status, e.Request = r.StatusCode, r.Request
			long, _ = strconv.ParseInt(r.Header.Get("Content-Length"), 10, 64)
			open = r.StatusCode == http.StatusOK && err == nil && kind == "text/event-stream"
			if r.StatusCode == http.StatusOK && !open { // others the console knows already
				refused = `EventSource's response has a MIME type ("` + kind + `") that is not "text/event-stream". Aborting the connection.`
			}
			if u, err := url.Parse(r.URL); err == nil {
				origin = fetch.Origin(u)
			}
			if open {
				tell("__esOpen")
			}
		}
		req.OnBody = func(b []byte) error {
			if !open && int64(len(b)) == long {
				return nil // that was all, before it could be left
			}
			if !open {
				return errEventStream
			}
			e.Bytes += len(b)
			return parser.write(b)
		}
		_, err := p.send(p.withTop(ctx), req)
		if ctx.Err() != nil {
			return
		}
		e.DurationMS = time.Since(begun).Milliseconds()
		if err != nil {
			e.Error = err.Error()
		}
		p.AddNetwork(e)
		if !open && (e.Status != 0 || errors.Is(err, fetch.ErrCORS)) {
			if e.Status == 0 {
				p.sayRefused(err, "resource", req.URL, req.InitiatorOrigin)
				p.corsIssue(err, req.URL, req.InitiatorOrigin)
			}
			if refused != "" {
				p.logConsole("error", refused)
				p.tells().showEntry(ConsoleEntry{Source: FromJavaScript, Level: "error", URL: p.address(), Text: refused})
			}
			tell("__esError", true)
			return
		}
		tell("__esError", false)
		t := time.NewTimer(parser.retry)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}
