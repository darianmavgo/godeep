package content

import (
	"context"
	"image"
	"math"
	"net/http"
	"net/url"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
	"godeep/pkg/web/paint"
)

// What the developer tools have a page do.

// SendAgain makes a request that a script of p made once more. Nobody in the page
// is told of the answer.
func (p *Page) SendAgain(r fetch.Request) {
	p.spawn(func(ctx context.Context) { _, _ = p.do(ctx, r) })
}

// LoadForTools gets u as the page could, for the developer tools themselves: a
// source map, say. cache is a mode of fetch(). The tools don't show the request.
// The error is that the page's policy is against it; else done is called, from
// another goroutine.
func (p *Page) LoadForTools(u *url.URL, cache, credentials string, done func(*fetch.Response, error)) error {
	policies := p.csp
	allow := func(to, first *url.URL) error {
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
	p.spawn(func(ctx context.Context) { done(p.do(fetch.WithWatch(ctx, nil), r)) })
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
		paint.PaintScaled(img, box, scale)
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
	switch {
	case made:
		by.Type, by.URL, by.Line, by.Col = "parser", p.Address(), int(el.Line)+1, int(el.Col)+1
	case el != nil && el.IsPicture() || p.Runtime == nil: // pictures are asked for once the script is through
	default:
		for _, s := range p.Runtime.StackFrames(200) {
			by.Type = "script"
			if p.iframeDepth > 0 {
				s.Script = -1 // the number is one of the frame's own engine
			}
			by.Stack = append(by.Stack, fetch.StackFrame(s))
		}
	}
	return by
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
	if dest == "style" { // an @import, whose place Chromium doesn't look for either
		to.Line, to.Col = 1, 1
	}
	return to
}
