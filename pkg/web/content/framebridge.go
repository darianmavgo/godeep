package content

import (
	"cmp"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// ownFrame reports whether the scripts of p may use what is in the iframe n if
// that is src: markup of p itself, or from its origin.
func (p *Page) ownFrame(n *dom.Node, src frameSource) bool {
	origin := src.origin
	return !p.opaque && !sandboxed(n) && (src.inherits || origin != "" && origin != "null" && strings.EqualFold(origin, p.origin))
}

// sandboxed reports whether what is in n is of no origin.
func sandboxed(n *dom.Node) bool {
	return n.HasAttr("sandbox") && !hasWord(strings.ToLower(n.Get("sandbox")), "allow-same-origin")
}

// connectFrame lets the scripts of p and those of the frame in n use each
// other's documents, if the two are of one origin.
func (p *Page) connectFrame(n *dom.Node, f *frame) {
	if f.page == nil || f.bridge != nil || p.JSDOM == nil || !p.ownFrame(n, f.src) {
		return
	}
	if sub := f.page; sub.Runtime == nil { // it has no scripts of its own
		sub.ctx = p.frameCtx(n, f)
		if err := sub.EnsureJS(); err != nil {
			p.Warnings = append(p.Warnings, "iframe: "+err.Error())
			return
		}
		sub.noJS = sub.noJS || f.src.noScripts
		_, _ = sub.Runtime.Call("__setReadyState", "complete", sub.noJS)
	}
	p.bridgeTo(n, f, f.page)
}

// bridgeTo connects the scripts of p to those of sub, the page of f.
func (p *Page) bridgeTo(n *dom.Node, f *frame, sub *Page) {
	if f.bridge != nil || sub.JSDOM == nil || p.JSDOM == nil {
		return
	}
	br, err := js.Connect(p.JSDOM, sub.JSDOM, n)
	if err != nil {
		p.Warnings = append(p.Warnings, "iframe: "+err.Error())
		return
	}
	f.bridge = br
	sub.holder, sub.heldIn = p, n
	if f.kept.IsObject() {
		br.Keep(f.kept)
		f.kept = value.Undefined()
	}
}

func (f *frame) unbridge() {
	if f.bridge != nil {
		f.bridge.Close()
		f.bridge = nil
		for _, page := range []*Page{f.page, f.live} {
			if page != nil {
				page.holder, page.heldIn = nil, nil
			}
		}
	}
}

// frameState is "own" if scripts can use the document in the iframe n,
// "other" if it is not for them, and otherwise "": it has none yet.
func (p *Page) frameState(n *dom.Node) string {
	f := p.frames[n]
	if f != nil {
		p.connectFrame(n, f)
	}
	switch {
	case f != nil && f.bridge != nil: // also while its page is loading
		f.used = true
		return "own"
	case f == nil && (p.opaque || sandboxed(n) || p.shut[n]):
		return "other"
	case f != nil && f.asked && p.place.hasOther(n) && !(f.src.inherits && p.ownFrame(n, f.src)):
		return "other" // its scripts run already. The markup of a page from a file is of no origin that has a name, but its own
	case f == nil || f.asked:
		return "" // what it shows until its page is here
	case f.page == nil && p.ownFrame(n, f.src):
		return ""
	case p.ownFrame(n, f.src):
		return ""
	}
	return "other"
}

// blankFrame gives the iframe n, which has no address or that of a script, an empty page that
// scripts can fill. It reports whether n has one.
func (p *Page) blankFrame(n *dom.Node) bool {
	if f := p.frames[n]; f != nil {
		return f.bridge != nil
	}
	return (blankOf(n) != "" || isJavaScript(strings.TrimSpace(n.Get("src")))) && n.Get("srcdoc") == "" && p.emptyFrame(n, p.nameOf(n))
}


// FillFrames has scripts' worlds made for the iframes in p that go nowhere, which else get
// theirs when a script asks: the console lists them.
func (p *Page) FillFrames() {
	p.newFrames = true
	p.framesBegin() // or they would be told of before others that the parser brought
	var l []*dom.Node
	p.wholeDoc(func(n *dom.Node) {
		if n.Tag == "iframe" {
			l = append(l, n)
		}
	})
	for _, n := range l {
		if blankOf(n) != "" {
			p.blankFrame(n)
		}
		if f := p.frames[n]; f != nil && f.bridge != nil && f.page != nil {
			f.page.FillFrames()
		}
	}
}

// waitingFrame gives the iframe n, whose page is still being fetched, the empty
// page that a frame begins with. It reports whether scripts can use what n has.
func (p *Page) waitingFrame(n *dom.Node) bool {
	if f := p.frames[n]; f != nil {
		return f.bridge != nil
	}
	return !p.shut[n] && p.emptyFrame(n, p.nameOf(n))
}

// blankOf is the address of the empty page that the attribute src of the iframe
// n asks for, which may have a query and a fragment, or "".
func blankOf(n *dom.Node) string { return blankAddress(n.Get("src")) }

func blankAddress(src string) string {
	src = strings.TrimSpace(src)
	if src == "" {
		return aboutBlank
	}
	if l := len(aboutBlank); len(src) >= l && strings.EqualFold(src[:l], aboutBlank) && (len(src) == l || src[l] == '?' || src[l] == '#') {
		return aboutBlank + src[l:]
	}
	return ""
}

// emptyFrame shows an empty page in the iframe n, which has nothing yet, as
// blankFrame does.
func (p *Page) emptyFrame(n *dom.Node, name *frameName) bool {
	if p.Runtime == nil || p.frameRoom() <= 0 || !p.inDocument(n) || !p.ownFrame(n, frameSource{inherits: true}) {
		return false
	}
	f := &frame{src: frameSource{url: p.URL, base: p.Base, markup: "<html><head></head><body></body></html>", referrer: p.referrerFor(p.documentURL()), origin: p.origin, inherits: true, noScripts: noFrameScripts(n)}, used: true, name: name}
	if r := p.framedIn(n); r.info.Loader == r.loader { // else its own page is on the way
		f.src.loader = r.loader
	}
	opt := p.frameOptions(n, f, 300, 150)
	opt.Settle, opt.blank = 0, true
	sub, err := LoadHTMLWithOptions(p.asFrame(p.withTop(p.ctxOrBG()), p.framed[n].id, aboutBlank), f.src.url, f.src.markup, opt)
	if err != nil || sub == nil {
		return false
	}
	sub.URL = cmp.Or(blankOf(n), aboutBlank)
	f.page = sub
	sub.shownBy = shownBy{p, n}
	if p.frames == nil {
		p.frames = map[*dom.Node]*frame{}
	}
	p.count(f)
	p.frames[n] = f
	p.connectFrame(n, f)
	if f.bridge == nil {
		f.close()
		delete(p.frames, n)
		return false
	}
	sub.engineCame()
	if f.first = len(name.trail.steps) == 0; f.first {
		_, _ = sub.Runtime.Call("__windowBegins")
	}
	if p.boxDirty, p.frameDirty = true, true; blankOf(n) != "" { // else its own page is on the way
		p.tellWatchers()
	}
	return true
}
