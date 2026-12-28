package content

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf16"
	"weak"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/paint"
)

// What the developer tools have a page do.

// SendAgain makes a request that a script of p made once more. Nobody in the page
// is told of the answer.
func (p *Page) SendAgain(r fetch.Request) {
	p.spawn(func(ctx context.Context) { _, _ = p.do(ctx, r) })
}

// LoadForTools gets u as the page could, for the developer tools themselves: a
// source map, say. cache is a mode of fetch(). The tools don't show the request, and no
// service worker is asked, which would start one that is stopped.
// The error is that the page's policy is against it; else done is called, from
// another goroutine.
func (p *Page) LoadForTools(u *url.URL, cache, credentials string, checks bool, done func(*fetch.Response, error)) error {
	policies := p.csp
	allow := func(to, first *url.URL) error {
		if !checks {
			return nil
		}
		blocked, _ := policies.Allow(fetch.CSPUse{Directive: "connect-src", URL: to, Redirected: first != nil, First: first})
		if blocked != nil {
			return &fetch.BlockedError{Reason: "csp"}
		}
		return nil
	}
	if err := allow(u, nil); err != nil {
		return err
	}
	r := fetch.Request{Method: http.MethodGet, URL: u.String(), Header: http.Header{}, Credentials: credentials, Cache: cache,
		InitiatorOrigin: p.initiator(), Mode: "no-cors", Dest: "empty", Allow: func(to *url.URL) error { return allow(to, u) }}
	p.spawn(func(ctx context.Context) {
		done(p.do(context.WithValue(fetch.WithWatch(ctx, nil), pastWorker{}, true), r))
	})
	return nil
}

// Extent is the size of the whole document in CSS pixels.
func (p *Page) Extent() (w, h float64) {
	vw, vh, _, _ := p.Viewport()
	box := p.LayoutBox(vw, p.lastFocused)
	if box == nil {
		return vw, vh
	}
	w, h = box.Extent()
	return max(w, vw), max(h, vh)
}

// Picture gives done, on another goroutine, what p looks like at a place of the
// document, in CSS pixels, with scale pixels for each. It leaves the page as it is.
func (p *Page) Picture(x, y, w, h, scale float64, done func(*image.NRGBA)) {
	vw, _, _, _ := p.Viewport()
	at := func(v float64) int { return int(math.Round(v * scale)) }
	img := image.NewNRGBA(image.Rect(at(x), at(y), at(x)+max(1, at(w)), at(y)+max(1, at(h))))
	if box := p.LayoutBox(vw, p.lastFocused); box != nil {
		if e := p.emu.Emulation; e != nil && e.Backdrop != nil {
			draw.Draw(img, img.Bounds(), image.NewUniform(*e.Backdrop), image.Point{}, draw.Src)
			paint.PaintOnto(img, box, scale)
		} else {
			paint.PaintScaled(img, box, scale)
		}
		p.see(img, scale)
	}
	p.spawn(func(context.Context) { done(img) })
}

// initiatedBy says for the developer tools what has p ask for something now: el, a script
// that runs, or neither. It is nil if they don't listen. Only the page's goroutine
// may call it.
func (p *Page) initiatedBy(el *dom.Node) *fetch.Initiator {
	if !fetch.Watching(p.ctxOrBG()) {
		return nil
	}
	by := &fetch.Initiator{Type: "other"}
	made := el != nil && p.fromParser(el)
	if el != nil && showsPicture(el) {
		was, again := p.pictures[weak.Make(el)]
		if again {
			made = false
		} else {
			was = p.scriptPicture(el)
		}
		if was != nil {
			return was
		}
	}
	switch {
	case made:
		by.Type, by.URL, by.Line, by.Col = "parser", p.Address(), int(el.Line)+1, int(el.Col)+1
	case el != nil && el.IsPicture() || p.Runtime == nil: // pictures are asked for once the script is through
	default:
		for _, s := range p.Runtime.StackFrames(200) {
			by.Type = "script"
			by.Stack = append(by.Stack, fetch.StackFrame(s))
		}
	}
	return by
}

// pictureAsked notes which script has el get another picture. The request comes once that
// has ended (ImageLoader::EnqueueImageLoadingMicroTask).
func (p *Page) pictureAsked(el *dom.Node) {
	if fetch.Watching(p.ctxOrBG()) {
		if p.pictures == nil {
			p.pictures = map[weak.Pointer[dom.Node]]*fetch.Initiator{}
		}
		p.pictures[weak.Make(el)] = p.scriptPicture(el)
	}
}

// scriptPicture says which script has the picture el changed now; nil if there is none, or
// if Chromium doesn't know: it keeps that with the task Image, whose stack it can only look
// up while the microtasks run at the end of a script, and not at that of a task of the
// browser that settles a promise.
func (p *Page) scriptPicture(el *dom.Node) *fetch.Initiator {
	if el == nil || !showsPicture(el) || p.Runtime == nil || p.settling || p.Runtime.V8() == nil || p.Runtime.V8().ChainDepth() == 0 || !fetch.Watching(p.ctxOrBG()) {
		return nil
	}
	l := p.Runtime.StackFrames(200)
	if len(l) == 0 {
		return nil
	}
	by := &fetch.Initiator{Type: "script"}
	for _, s := range l {
		if s.Led == 0 {
			s.Why = "Image"
		}
		s.Led, s.Async = s.Led+1, true
		by.Stack = append(by.Stack, fetch.StackFrame(s))
	}
	return by
}

// startedBy is initiatedBy for what the page asks for once the parser pauses after el: with
// soon a picture in its own address, after the next script; without it the file of a video
// or a track, for which the parser must wait for the file of a script. Chromium says where
// the parser is then, at the end of that script or of all that has come.
func (p *Page) startedBy(el *dom.Node, soon bool) *fetch.Initiator {
	by := p.initiatedBy(el)
	if by == nil || by.Type != "parser" {
		return by
	}
	for n := el; n != nil; n = n.Parent {
		if n.Parent == nil {
			break
		}
		at := slices.Index(n.Parent.Children, n)
		for _, next := range n.Parent.Children[at+1:] {
			if s := firstScript(p, next, soon); s != nil {
				by.Line, by.Col = endOf(s)
				return by
			}
		}
	}
	if p.end.line > 0 {
		by.Line, by.Col = p.end.line, p.end.col
	}
	return by
}

// byParser has a request that nobody else asked for be the parser's, which a document has
// until its load event.
func (p *Page) byParser(by *fetch.Initiator) {
	if by == nil || by.Type != "other" || p.loaded {
		return
	}
	at := p.parsedTo
	if p.arriving != nil {
		at[0], at[1] = p.arriving.parse.Place()
	}
	by.Type, by.URL, by.Line, by.Col = "parser", p.Address(), int(at[0])+1, int(at[1])+1
}

func firstScript(p *Page, n *dom.Node, inline bool) *dom.Node {
	if n.Tag == "script" && p.fromParser(n) && (inline || n.Get("src") != "" && stopsParser(n)) {
		return n
	}
	for _, c := range n.Children {
		if s := firstScript(p, c, inline); s != nil {
			return s
		}
	}
	return nil
}

// endOf is where the end tag of the script s ends, from 1.
func endOf(s *dom.Node) (line, col int) {
	line, col = int(s.Line)+1, int(s.Col)+1
	for _, c := range s.Children {
		if i := strings.LastIndexByte(c.Text, '\n'); i >= 0 {
			line, col = line+strings.Count(c.Text, "\n"), 1+units(c.Text[i+1:])
		} else {
			col += units(c.Text)
		}
	}
	return line, col + len("</>") + len(s.Tag)
}

// preloadBefore is the <link rel=preload> before el that asks for the same file, or nil:
// the request is of that one.
func (p *Page) preloadBefore(el *dom.Node) (first *dom.Node) {
	if el == nil || !fetch.Watching(p.ctxOrBG()) {
		return nil
	}
	name := "src"
	if el.Tag == "link" {
		name = "href"
	}
	ref := strings.TrimSpace(el.Get(name))
	if ref == "" {
		return nil
	}
	want, err := p.Resolve(ref)
	if err != nil {
		return nil
	}
	mode := func(n *dom.Node) string { // one that asks in another way is of no use to el
		if !n.HasAttr("crossorigin") {
			return ""
		}
		if strings.EqualFold(strings.TrimSpace(n.Get("crossorigin")), "use-credentials") {
			return "use-credentials"
		}
		return "anonymous"
	}
	p.Doc.Walk(func(n *dom.Node) {
		if first != nil || n.Tag != "link" || !hasWord(n.Get("rel"), "preload") || n.Line > el.Line || n.Line == el.Line && n.Col >= el.Col || !p.fromParser(n) {
			return
		}
		if at, err := p.Resolve(strings.TrimSpace(n.Get("href"))); err == nil && at == want && mode(n) == mode(el) {
			first = n
		}
	})
	return first
}

// textEnd is where the text ends that has been added, from 1; 0 if there was none.
type textEnd struct{ line, col int }

func (e *textEnd) add(text string) {
	if e.line == 0 {
		e.line, e.col = 1, 1
	}
	if i := strings.LastIndexByte(text, '\n'); i >= 0 {
		e.line, e.col = e.line+strings.Count(text, "\n"), 1
		text = text[i+1:]
	}
	e.col += units(text)
}

// tellData tells the developer tools of a file that is in its own address, for dest. xhr:
// an XMLHttpRequest asks for it.
func (p *Page) tellData(ctx context.Context, ref string, b []byte, by *fetch.Initiator, page *url.URL, dest string, xhr bool) {
	if by == nil || p.fetcher == nil {
		return
	}
	kind, _, _ := strings.Cut(strings.TrimPrefix(ref, "data:"), ",")
	kind = strings.TrimSuffix(kind, ";base64")
	h := http.Header{}
	if to, err := url.Parse("https://data/"); err == nil && page != nil {
		if from := fetch.ReferrerForPolicy("", page, to); from != "" {
			h.Set("Referer", from)
		}
	}
	p.fetcher.TellData(p.withTop(ctx), fetch.Request{URL: ref, Header: h, Dest: dest, XHR: xhr, Mode: "no-cors", By: by}, kind, b)
}

// tellHere tells the developer tools of a script's request for a data: or blob: address,
// which the page answers itself: a has how it asks, the method, the address, its header, and
// for a blob the status, its text, the header, the body and why it failed, if it did.
func (p *Page) tellHere(a []any) error {
	if len(a) < 6 || p.fetcher == nil {
		return nil
	}
	text := func(i int) string {
		if i < len(a) && a[i] != nil {
			return fmt.Sprint(a[i])
		}
		return ""
	}
	header := func(i int) http.Header {
		var l map[string]string
		_ = json.Unmarshal([]byte(text(i)), &l)
		h := http.Header{}
		for k, v := range l {
			h.Set(k, v)
		}
		return h
	}
	r := fetch.Request{Method: text(2), URL: text(3), Header: header(4), Dest: "empty", Mode: "cors", XHR: text(1) == "xmlhttprequest", By: p.initiatedBy(nil)}
	to := "https://data/" // no site: only the origin is said
	if at, isBlob := strings.CutPrefix(r.URL, "blob:"); isBlob {
		to = at
	}
	if u, err := url.Parse(to); err == nil {
		if from := p.referrerFor(u); from != "" {
			r.Header.Set("Referer", from)
		}
	}
	if r.Priority = "by_script"; a[5] == true {
		r.Priority = "at_once"
	}
	if strings.HasPrefix(r.URL, "data:") {
		p.fetcher.TellOwn(p.withTop(p.ctxOrBG()), r, nil)
		return nil
	}
	if why := text(10); why != "" {
		p.fetcher.TellOwn(p.withTop(p.ctxOrBG()), r, &fetch.Own{Err: errors.New(why)})
		return nil
	}
	b, err := base64.StdEncoding.DecodeString(text(9))
	if err != nil {
		return err
	}
	p.fetcher.TellOwn(p.withTop(p.ctxOrBG()), r, &fetch.Own{Status: toIntAny(a[6]), StatusText: text(7), Header: header(8), Body: b})
	return nil
}

// TellIcon tells the developer tools of a picture that the controls of n show, as
// Chromium's style sheet for them has it: ref is its own address, and b what it is. All
// clients that look at the page hear of it, so what one has told isn't told again for another.
func (p *Page) TellIcon(ref string, b []byte, n *dom.Node) {
	by := &fetch.Initiator{Type: "other"}
	if !p.loaded {
		by = p.startedBy(n, false)
	}
	if by == nil || p.fetcher == nil || !p.tellsOnce(ref) {
		return
	}
	by.Stack = nil
	if by.Type == "script" {
		by.Type = "other"
	}
	p.fetcher.TellData(p.withTop(p.ctxOrBG()), fetch.Request{URL: ref, Header: http.Header{"Referer": {""}}, Dest: "image", Mode: "no-cors", By: by}, "image/svg+xml", b)
}

// tellsOnce reports whether the developer tools haven't heard of the picture ref of a style
// sheet, which is in its own address, and notes that they do now.
func (p *Page) tellsOnce(ref string) bool {
	if p.toldData[ref] {
		return false
	}
	if p.toldData == nil {
		p.toldData = map[string]bool{}
	}
	p.toldData[ref] = true
	return true
}

// units is how long s is to a script.
func units(s string) int { return len(utf16.Encode([]rune(s))) }

// trackOf is the first <track> of the document whose file is at u, or nil.
func (p *Page) trackOf(u *url.URL) (track *dom.Node) {
	p.Doc.Walk(func(n *dom.Node) {
		if track == nil && n.Tag == "track" {
			if at, err := p.Resolve(strings.TrimSpace(n.Get("src"))); err == nil && at == u.String() {
				track = n
			}
		}
	})
	return track
}

// leaving is by for a request whose answer takes the place of p: the numbers of its
// scripts will be those of others then.
func leaving(by *fetch.Initiator) *fetch.Initiator {
	if by != nil {
		for i := range by.Stack {
			by.Stack[i].Script = 0
		}
	}
	return by
}

// askedBy is who asks for a file of kind dest that the style sheet at the address
// sheet names; by itself if there's none.
func askedBy(by *fetch.Initiator, dest, sheet string) *fetch.Initiator {
	if by == nil || sheet == "" {
		return by
	}
	to := &fetch.Initiator{Type: "parser", URL: sheet, Blocks: by.Blocks}
	if dest == "style" { // an @import, whose place Chromium looks for only for the CSS of the tools: see fetch.Styled
		to.Line, to.Col = by.Line, by.Col
	}
	return to
}

// stackNow are the functions of scripts that run now, for the developer tools: none if
// nobody listens.
func (p *Page) stackNow() (l []fetch.StackFrame) {
	if p.Runtime == nil || !fetch.Watching(p.ctxOrBG()) {
		return nil
	}
	for _, s := range p.Runtime.StackFrames(200) {
		l = append(l, fetch.StackFrame(s))
	}
	return l
}
