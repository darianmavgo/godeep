package content

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/js"
)

// maxUnread is how much of an answer waits for the page that asked for it.
// The rest stays in the connection until the page reads.
const maxUnread = fetch.MaxBody

// An answer hands the answer to a script's request to the page as it comes in:
// __fetchHead, __fetchChunk for each part and __fetchEnd, or __fetchDone when
// all of it is there before the page has seen anything.
//
// The goroutine of the request calls head, body and end. deliver and took run
// on the page's own.
type answer struct {
	rt    *js.Runtime
	id    int
	creds bool // the request may carry credentials
	keep  bool // keepalive: the request outlives the page
	page  *Page
	done  func()                               // runs on the page's goroutine after the last call
	facts func(*fetch.Response) map[string]any // see timingOf
	about map[string]any                       // of an error, see js.Runtime.FactsOf; written before end
	reads *fetch.Reading                       // for the developer tools, nil without them

	promised bool // for fetch(), not an XMLHttpRequest

	mu     sync.Mutex
	res    *fetch.Response // its Body is not used
	buf    []byte          // not yet given to the page
	unread int             // given to the page and not yet read by it
	size   int             // of all that came
	start  []byte          // the first bytes, for the network panel
	ended  bool
	failed bool
	posted bool          // deliver is on its way
	gone   bool          // the page is closed
	room   chan struct{} // has a value once the page has read something

	begun bool // the page has the head; deliver's own
}

// headOf is what a page may read of the head of res. The one with the name :exposed
// is for the browser: which others the answer of another site lets a page read.
func headOf(res *fetch.Response, creds bool) (status int, url string, hdrs map[string]string) {
	hdrs = map[string]string{}
	if res.Type == "opaqueredirect" { // for the browser: see leads in 40_streams.js
		return res.StatusCode, res.Leads, hdrs
	}
	if opaque(res) { // for the browser: see origins in 40_streams.js
		hdrs[":from"], hdrs[":corp"] = res.URL, strings.Join(res.Header.Values("Cross-Origin-Resource-Policy"), ", ")
		if creds {
			hdrs[":creds"] = "1"
		}
		return 0, "", hdrs
	}
	for k, vs := range fetch.Readable(res.Type, res.Header, creds) {
		if len(vs) > 0 {
			hdrs[strings.ToLower(k)] = strings.Join(vs, ", ")
		}
	}
	if res.Type == "cors" {
		names := fetch.Exposed(res.Header)
		all := slices.Contains(names, "*")
		names = slices.DeleteFunc(names, func(s string) bool { return s == "*" })
		if all && !creds {
			names = []string{"*"}
		}
		hdrs[":exposed"] = strings.Join(names, ",")
	}
	return res.StatusCode, res.URL, hdrs
}

// fetchNow makes a request that the page waits for, a synchronous XMLHttpRequest,
// and gives its answer as JSON, or nil if there is none. The page stands still for
// as long, as it does in Chrome.
func (p *Page) fetchNow(req fetch.Request) any {
	begun := time.Now()
	w := &waited{address: req.URL}
	if p.Runtime != nil {
		for _, s := range p.Runtime.StackFrames(200) {
			w.frames = append(w.frames, fetch.StackFrame(s))
		}
	}
	p.waits.Store(w)
	defer p.waits.Store(nil)
	// The page stands still meanwhile, and the window may: nobody could answer.
	steps := &steps{}
	res, err := p.do(steps.watch(fetch.WithAsk(p.ctxOrBG(), nil)), req)
	e := NetworkEntry{Kind: "fetch", Method: req.Method, URL: req.URL, ReqBody: previewText(string(req.Body), 16384), DurationMS: time.Since(begun).Milliseconds()}
	if res != nil {
		e.Status, e.Request, e.Bytes, e.ResBody = res.StatusCode, res.Request, len(res.Body), previewText(string(res.Body), 4096)
	}
	var bad *fetch.StatusError
	failed := err != nil && (res == nil || !errors.As(err, &bad))
	if err != nil {
		e.Error = err.Error()
	}
	p.AddNetwork(e)
	if err != nil {
		p.noteFailed(e, begun, err)
	}
	if errors.Is(err, fetch.ErrCORS) {
		p.sayRefused(err, "xmlhttprequest", req.URL, req.InitiatorOrigin)
	}
	if failed {
		return nil
	}
	status, url, hdrs := headOf(res, req.Credentials == "include")
	out := map[string]any{"status": status, "url": url, "headers": hdrs, "type": res.Type, "statusText": res.StatusText, "timing": p.stepsOf(steps, p.timingOf(req.URL, res))}
	if asText(res.Body) == len(res.Body) {
		out["text"] = string(res.Body)
	} else {
		out["b64"] = base64.StdEncoding.EncodeToString(res.Body)
	}
	return jsonOf(out)
}

// post asks for deliver. It unlocks mu.
func (s *answer) post() {
	ask := !s.posted && !s.gone
	s.posted = true
	s.mu.Unlock()
	if ask {
		if k := s.page.kept.Load(); k != nil { // sent as it was left: the answer waits
			k.hush.Add(1)
			defer k.hush.Add(-1)
		}
		s.rt.Post(s.deliver)
	}
}

// timing is what the page's scripts may know of res, all of which has come if
// size isn't negative.
func (s *answer) timing(res *fetch.Response, size int) string {
	if s.facts == nil {
		return ""
	}
	f := s.facts(res)
	delete(f, "size") // counted as it comes
	if size >= 0 {
		f["size"] = size
	}
	if f["encoding"] == "" || res.WireBytes == 0 {
		delete(f, "wire")
	}
	return jsonOf(f)
}

func (s *answer) head(res *fetch.Response) {
	s.mu.Lock()
	s.res = res
	if noStore(res.Header) {
		s.page.live.Store(true)
	}
	s.post()
}

func (s *answer) body(ctx context.Context, b []byte) error {
	s.mu.Lock()
	if s.gone {
		s.mu.Unlock()
		return nil
	}
	for len(s.buf)+s.unread >= maxUnread {
		s.mu.Unlock()
		select {
		case <-s.room:
		case <-ctx.Done():
			return ctx.Err()
		}
		s.mu.Lock()
	}
	if n := min(4097-len(s.start), len(b)); n > 0 {
		s.start = append(s.start, b[:n]...)
	}
	s.size += len(b)
	if opaque(s.res) {
		s.mu.Unlock()
		return nil
	}
	s.buf = append(s.buf, b...)
	s.post()
	return nil
}

func (s *answer) end(failed bool) {
	s.mu.Lock()
	s.ended, s.failed = true, failed
	s.post()
}

// drop is that nobody reads the answer any more.
func (s *answer) drop() {
	s.mu.Lock()
	s.gone, s.buf, s.unread = true, nil, 0
	s.mu.Unlock()
	select {
	case s.room <- struct{}{}:
	default:
	}
}

// took is that the page has read n bytes.
func (s *answer) took(n int) {
	s.mu.Lock()
	s.unread -= n
	s.mu.Unlock()
	select {
	case s.room <- struct{}{}:
	default:
	}
}

func opaque(res *fetch.Response) bool {
	return res != nil && (res.Type == "opaque" || res.Type == "opaqueredirect")
}

// asText is how much of b can go to the page as a string: all of it but the
// start of a character that is cut off at the end, or nothing for other data.
func asText(b []byte) int {
	n := len(b)
	for i := 1; i <= min(3, len(b)); i++ {
		if c := b[len(b)-i]; utf8.RuneStart(c) {
			if !utf8.FullRune(b[len(b)-i:]) {
				n -= i
			}
			break
		}
	}
	if !utf8.Valid(b[:n]) {
		return 0
	}
	return n
}

func (s *answer) deliver() {
	s.mu.Lock()
	s.posted = false
	res, buf, ended, failed := s.res, s.buf, s.ended, s.failed
	s.buf = nil
	held := s.reads != nil && res != nil
	whole := ended && !failed && !s.begun && !held
	if !ended && !opaque(res) {
		if n := asText(buf); n > 0 && n < len(buf) {
			s.buf = append(s.buf, buf[n:]...) // the rest of the character is coming
			buf = buf[:n]
		}
	}
	if !whole {
		s.unread += len(buf)
	}
	s.mu.Unlock()
	if ended {
		defer s.done()
	}
	if s.promised {
		s.page.settling = true
		defer func() { s.page.settling = false }()
	}
	if res == nil {
		if ended {
			if s.reads != nil {
				s.reads.Begins(nil)
			}
			_, _ = s.rt.Call("__fetchDone", s.id, false, 0, "", "", "Failed to fetch", s.about)
		}
		return
	}
	text, b64 := "", ""
	if asText(buf) == len(buf) {
		text = string(buf)
	} else {
		b64 = base64.StdEncoding.EncodeToString(buf)
	}
	if !s.begun {
		s.begun = true
		status, url, hdrs := headOf(res, s.creds)
		hb, _ := json.Marshal(hdrs)
		if whole {
			_, _ = s.rt.Call("__fetchDone", s.id, true, status, url, string(hb), text, b64, res.Type, res.StatusText, res.Protocol, s.timing(res, len(buf)))
			return
		}
		if held {
			s.reads.Begins(res.Header)
			if s.page.readings == nil {
				s.page.readings = map[int]*fetch.Reading{}
			}
			s.page.readings[s.id] = s.reads
		}
		_, _ = s.rt.Call("__fetchHead", s.id, status, url, string(hb), res.Type, res.StatusText, res.Protocol, s.timing(res, -1), held)
	}
	if len(buf) > 0 {
		_, _ = s.rt.Call("__fetchChunk", s.id, text, b64, len(buf))
	}
	if ended {
		_, _ = s.rt.Call("__fetchEnd", s.id, failed)
	}
}
