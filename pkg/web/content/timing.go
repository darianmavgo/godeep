package content

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/layout"
)

// What a page can ask of its own speed (prelude/12_performance.js): the
// downloads of its parts, and when it was first seen.

// download is one that has ended, for the page's Resource Timing.
type download struct {
	request    string // see fetch.Response
	url        string
	begun, end time.Time
	facts      map[string]any
	steps      hop
}

// toldOf is what is kept of a download that the scripts were told of.
type toldOf struct {
	open       bool   // its times may be told
	size       int    // in bytes, as sent
	request    string // see fetch.Response
	begun, end time.Time
}

// timed notes a download for the page's scripts. by is what asked for it, res
// the answer, nil if there is none. It runs on any goroutine.
func (p *Page) timed(address, by string, begun time.Time, res *fetch.Response, s *steps) {
	if !strings.HasPrefix(address, "http://") && !strings.HasPrefix(address, "https://") || p.opaque {
		return
	}
	d := download{url: address, begun: begun, end: time.Now(), facts: map[string]any{"by": by}}
	if res != nil {
		d.request = res.Request
		d.facts = p.timingOf(address, res)
		d.facts["by"] = by
		d.steps = s.of(d.facts["redirected"] == true)
	}
	if s != nil && s.blocking {
		d.facts["blocking"] = true
	}
	p.timingMu.Lock()
	p.downloads = append(p.downloads, d)
	p.timingMu.Unlock()
}

// timingOf is what scripts may know of res, the answer to a request for address.
func (p *Page) timingOf(address string, res *fetch.Response) map[string]any {
	own := false
	if u, err := url.Parse(address); err == nil {
		own = p.sameOrigin(u)
	}
	redirected := res.URL != "" && res.URL != address
	if u, err := url.Parse(res.URL); err == nil && redirected {
		own = own && p.sameOrigin(u)
	}
	typ := res.Type
	if typ == "" {
		if typ = "opaque"; own {
			typ = "basic"
		}
	}
	h := res.Header
	open := own || timingAllowed(h, p.initiator())
	kind, _, _ := strings.Cut(fetch.ContentType(h), ";")
	encoding := strings.ToLower(strings.TrimSpace(h.Get("Content-Encoding")))
	wire := res.WireBytes
	if wire == 0 || encoding == "" {
		wire = len(res.Body)
	}
	return map[string]any{
		"type": typ, "open": open, "status": res.StatusCode, "protocol": res.Protocol, "size": len(res.Body), "wire": wire, "cached": res.FromCache, "redirected": redirected,
		"contentType": strings.ToLower(strings.TrimSpace(kind)), "encoding": encoding, "servers": strings.Join(h.Values("Server-Timing"), ","),
	}
}

// timingAllowed reports whether an answer lets pages of origin know its times.
func timingAllowed(h http.Header, origin string) bool {
	for _, v := range strings.Split(strings.Join(h.Values("Timing-Allow-Origin"), ","), ",") {
		if v = strings.TrimSpace(v); v == "*" || v == origin {
			return true
		}
	}
	return false
}

// initiatorOf is the initiatorType of what el asks for, where dest says for
// what; sheet if a style sheet does.
func initiatorOf(tag, dest string, sheet bool) string {
	switch {
	case sheet || dest == "font":
		return "css"
	case tag == "":
		switch dest {
		case "script":
			return "script"
		case "style":
			return "css"
		}
		return "other"
	}
	switch tag {
	case "script", "link", "img", "image", "input", "video", "audio", "track", "iframe", "frame", "embed", "object":
		return tag
	case "body":
		return "css"
	}
	if dest == "image" {
		return "css"
	}
	return "other"
}

// tellDownloads gives the scripts the entries of the downloads that have ended.
func (p *Page) tellDownloads() {
	p.timingMu.Lock()
	l := p.downloads
	p.downloads = nil
	p.timingMu.Unlock()
	if len(l) == 0 || p.Runtime == nil {
		return
	}
	now, wall := p.pageTime(), time.Now()
	at := func(t time.Time) float64 {
		if ms, ok := p.Runtime.At(t); ok {
			return ms
		}
		return max(0, now-float64(wall.Sub(t))/float64(time.Millisecond))
	}
	for _, d := range l {
		if _, told := p.told[d.url]; told && d.facts["cached"] == true {
			continue // the page has it already
		}
		if p.told == nil {
			p.told = map[string]toldOf{}
		}
		size, _ := d.facts["wire"].(int)
		if was := p.told[d.url]; d.facts["by"] == "link" && was.request != "" {
			d.request, d.begun, d.end = was.request, was.begun, was.end // a preload that what is shown had no use for
		}
		p.told[d.url] = toldOf{d.facts["open"] == true, size, d.request, d.begun, d.end}
		d.facts["start"], d.facts["end"] = at(d.begun), at(d.end)
		d.steps.tell(d.facts, at)
		_, _ = p.Runtime.Call("__resource", d.url, jsonOf(d.facts))
	}
}

// pageTime is performance.now().
func (p *Page) pageTime() float64 {
	return p.Runtime.NowMS()
}

// arrivedSizes says how much res was.
func arrivedSizes(v map[string]any, res *fetch.Response, size int) {
	wire := res.WireBytes
	if wire == 0 || res.Header.Get("Content-Encoding") == "" {
		wire = size
	}
	v["transferSize"], v["encodedBodySize"], v["decodedBodySize"] = wire+300, wire, size
	if res.FromCache {
		v["transferSize"] = 0
	}
}

// tellSizes tells the scripts how much a document was whose parts they have seen
// come.
func (p *Page) tellSizes() {
	if p.answer == nil || p.incoming == nil {
		return
	}
	_, size, err := p.incoming.Ended()
	if err != nil {
		return
	}
	p.incoming.mu.Lock()
	end := p.incoming.res
	p.incoming.mu.Unlock()
	res := *p.answer
	if end != nil && end.WireBytes > 0 {
		res.WireBytes = end.WireBytes
	}
	v := map[string]any{}
	arrivedSizes(v, &res, size)
	b, _ := json.Marshal(v)
	_, _ = p.Runtime.Call("__navTiming", string(b))
}

// tellArrival tells the scripts how the document came.
func (p *Page) tellArrival(h http.Header) {
	v := map[string]any{}
	if h != nil {
		kind, _, _ := strings.Cut(fetch.ContentType(h), ";")
		v["contentType"] = strings.ToLower(strings.TrimSpace(kind))
		v["contentEncoding"] = strings.ToLower(strings.TrimSpace(h.Get("Content-Encoding")))
		if s := h.Values("Server-Timing"); len(s) > 0 {
			v["serverTiming"] = strings.Join(s, ",")
		}
	}
	v["featurePolicy"] = p.featurePolicy(h)
	if strings.TrimSpace(h.Get("Origin-Agent-Cluster")) == "?0" {
		_, _ = p.Runtime.Call("__siteKeyed")
	}
	if v := h.Values("Permissions-Policy"); len(v) > 0 && fetch.PolicyAllows(v, "unload", p.origin) {
		_, _ = p.Runtime.Call("__allowUnload")
	}
	if p.visit != "" {
		v["type"] = p.visit
	}
	if r := p.answer; r != nil {
		if !r.Crossed {
			v["redirectCount"] = r.Redirects
		}
		if r.StatusCode != 0 {
			v["responseStatus"] = r.StatusCode
		}
		if r.FromCache {
			v["deliveryType"] = "cache"
		} else {
			v["nextHopProtocol"] = r.Protocol
		}
		if p.incoming == nil {
			arrivedSizes(v, r, len(r.Body))
		}
	}
	if a := p.came; a != nil {
		v["asked"] = a.worker
		if !a.crossed && a.redirects > 0 { // 0 also if nobody counted
			v["redirectCount"] = a.redirects
		}
		if a.status != 0 {
			v["responseStatus"] = a.status
		}
		p.tellRequest(a, v)
	}
	b, _ := json.Marshal(v)
	_, _ = p.Runtime.Call("__navTiming", string(b))
}

// seen is what Paint Timing, Largest Contentful Paint and Element Timing keep.
type seen struct {
	box      *layout.Box // the last one looked at
	stale    bool        // something was painted since the last look
	next     time.Time   // when to look again
	painted  bool
	first    time.Time // when a page that had no scripts then was painted
	content  bool      // there was a contentful paint
	closed   bool      // the page was used: nothing is the largest any more
	largest  float64
	of       [2]float64 // the largest text and the largest picture, for recordings
	marked   bool       // elements with elementtiming may be there
	elements byNode[string]
}

// watching reports whether the next painting may be told of.
func (p *Page) watching() bool {
	return (p.Runtime != nil || p.trace.On() != nil) && !p.hidden && (!p.seen.content || !p.seen.closed || p.seen.marked)
}

// tellPainted looks at what the window shows since the last time, once it is
// painted.
func (p *Page) tellPainted() {
	s := &p.seen
	if !p.watching() || p.lastBox == nil || !s.stale || p.boxDirty || p.stylesDirty {
		return
	}
	if t := time.Now(); s.content && t.Before(s.next) {
		return
	} else {
		s.next = t.Add(100 * time.Millisecond) // a page in motion isn't searched each frame
	}
	s.stale, s.box = false, p.lastBox
	v := view{p: p}
	v.w, v.h, _, _ = p.Viewport()
	v.walk(p.lastBox, nil)
	now := 0.0
	tell := func(string, ...any) (any, error) { return nil, nil } // a page without scripts is only recorded
	if p.Runtime != nil {
		now, tell = p.pageTime(), p.Runtime.Call
	}
	if (v.any || len(v.parts) > 0) && !s.painted {
		if s.painted = true; p.Runtime == nil {
			s.first = time.Now()
		}
		p.tracePainted("firstPaint", nil)
		_, _ = tell("__timePaint", "first-paint", now)
	}
	if len(v.parts) == 0 {
		return
	}
	if !s.content {
		s.content = true
		p.tracePainted("firstContentfulPaint", nil)
		_, _ = tell("__timePaint", "first-contentful-paint", now)
	}
	var best *part
	for i := range v.parts {
		if q := &v.parts[i]; !s.closed && !q.plain && q.area > s.largest && (best == nil || q.area > best.area) && !(q.picture && q.area >= v.w*v.h) {
			best = q
		}
		if q := &v.parts[i]; q.marked != nil && p.Runtime != nil {
			p.tellElement(q, now)
		}
	}
	if p.trace.On() != nil {
		p.traceLargest(v.parts)
	}
	if best != nil && best.n != nil {
		s.largest = best.area
		p.tracePainted("largestContentfulPaint::Candidate", best)
		if p.Runtime != nil {
			p.tellLargest(best, now)
		}
	}
}

// tellMissed tells the first scripts of a page that had none how it was painted: those of
// the developer tools can come long after that.
func (p *Page) tellMissed() {
	if p.seen.first.IsZero() || p.lastBox == nil {
		return
	}
	at := max(p.pageTime()-float64(time.Since(p.seen.first))/1e6, 0)
	p.seen.first = time.Time{}
	v := view{p: p}
	v.w, v.h, _, _ = p.Viewport()
	v.walk(p.lastBox, nil)
	if v.any || len(v.parts) > 0 {
		_, _ = p.Runtime.Call("__timePaint", "first-paint", at)
	}
	var best *part
	for i := range v.parts {
		if q := &v.parts[i]; !q.plain && (best == nil || q.area > best.area) && !(q.picture && q.area >= v.w*v.h) {
			best = q
		}
	}
	if len(v.parts) > 0 {
		_, _ = p.Runtime.Call("__timePaint", "first-contentful-paint", at)
	}
	if best != nil && best.n != nil {
		p.tellLargest(best, at)
	}
}

func (p *Page) tellLargest(q *part, at float64) {
	id := p.JSDOM.ID(q.n)
	if q.inner != "" || strings.HasPrefix(q.n.Tag, "::") {
		id = 0
	}
	_, _ = p.Runtime.Call("__timeLargest", id, q.url, q.open, at, q.area)
}

func (p *Page) tellElement(q *part, now float64) {
	n := q.marked
	p.seen.marked = true
	for up := n; up != nil; up = up.Parent {
		if up.ShadowHost != nil {
			return // scripts outside don't get to see it
		}
	}
	if was, ok := p.seen.elements.find(n); ok && was == q.url {
		return
	}
	p.seen.elements.put(n, q.url)
	_, _ = p.Runtime.Call("__timeElement", p.JSDOM.ID(n), q.picture, q.url, q.open, now, q.x, q.y, q.w, q.h, q.natural[0], q.natural[1])
}

// part is a text or a picture that the window shows.
type part struct {
	n          *dom.Node
	inner      string    // what of n it is in Chromium: a node of its shadow tree, which scripts don't get
	marked     *dom.Node // with the attribute elementtiming
	picture    bool
	url        string
	open       bool // its time may be told
	x, y, w, h float64
	area       float64
	natural    [2]int
	plain      bool // a picture that says too little to be the largest
	css        bool // a picture of its style
}

// view collects them.
type view struct {
	p     *Page
	w, h  float64
	any   bool // something else is painted
	parts []part

	beyond float64 // with it parts are whole, and so far outside the window too
}

// leastEntropy is how many bits a point of the largest picture has at least
// (largest_contentful_paint_calculator.cc).
const leastEntropy = 0.05

func (v *view) add(q part) {
	whole := q.w * q.h
	if far := v.beyond; far > 0 {
		if q.w > 0 && q.h > 0 && q.x < v.w+far && q.x+q.w > -far && q.y < v.h+far && q.y+q.h > -far {
			v.parts = append(v.parts, q)
		}
		return
	}
	x0, y0, x1, y1 := max(q.x, 0), max(q.y, 0), min(q.x+q.w, v.w), min(q.y+q.h, v.h)
	if x1 <= x0 || y1 <= y0 {
		return
	}
	q.x, q.y, q.w, q.h = x0, y0, x1-x0, y1-y0
	q.area = q.w * q.h
	if q.picture {
		// One that is stretched counts as the pixels it has, and one that is
		// hardly more than a color not at all.
		if has := float64(q.natural[0] * q.natural[1]); has > 0 && whole > has {
			q.area *= has / whole
		}
		if size := v.p.told[q.url].size; size > 0 && float64(size)*8 < leastEntropy*q.area {
			q.plain = true
		}
	}
	if q.marked == nil && q.n != nil && q.n.HasAttr("elementtiming") {
		q.marked = q.n
	}
	if q.picture {
		q.open = true
		if u, err := url.Parse(q.url); err == nil && q.url != "" && strings.HasPrefix(u.Scheme, "http") {
			q.open = v.p.told[q.url].open || v.p.sameOrigin(u)
		}
	}
	v.parts = append(v.parts, q)
}

func (v *view) pictures(st *css.Style, n *dom.Node) {
	if st == nil || n == nil {
		return
	}
	for i, layers := range st.Pictures() {
		if i == 1 || i > 2 {
			continue // a mask, or what has a box of its own
		}
		for j := range layers {
			l := &layers[j]
			if l.Img == nil {
				v.any = v.any || l.Grad != nil
				continue
			}
			if i == 2 && !slices.ContainsFunc(st.Frame.Width[:], func(l css.Length) bool { return l.Value != 0 || l.Unit == css.UnitAuto }) {
				continue
			}
			x, y, w, h, ok := v.p.Rect(n)
			if n.Tag == "body" || n.Tag == "html" { // it fills the window
				x, y, w, h, ok = 0, 0, v.w, v.h, true
			}
			if ok {
				at := l.URL
				if abs, err := v.p.Resolve(at); err == nil {
					at = abs
				}
				b := l.Img.Bounds()
				v.add(part{n: n, picture: true, css: true, url: at, x: x, y: y, w: w, h: h, natural: [2]int{b.Dx(), b.Dy()}})
			}
		}
	}
}

func (v *view) image(n *dom.Node) {
	if n == nil {
		return
	}
	switch n.Tag {
	case "img", "image", "video", "canvas", "svg", "input", "object", "embed":
	default:
		return
	}
	if n.Tag == "canvas" || n.Tag == "svg" {
		v.any = true
		if _, _, w, h, ok := v.p.Rect(n); ok && w > 0 && h > 0 {
			v.parts = append(v.parts, part{}) // contentful, and never the largest
		}
		return
	}
	x, y, w, h, ok := v.p.Rect(n)
	if !ok {
		return
	}
	q := part{n: n, picture: true, url: v.p.imageSrc(n), x: x, y: y, w: w, h: h}
	if abs, err := v.p.Resolve(q.url); err == nil && q.url != "" {
		q.url = abs
	}
	if img := v.p.picture(n); img != nil {
		q.natural = [2]int{img.Bounds().Dx(), img.Bounds().Dy()}
	}
	v.add(q)
}

// textArea is where the texts of an element are, those in boxes without a node too.
type textArea struct {
	n              *dom.Node
	inner          string
	marked         *dom.Node
	any            bool
	x0, y0, x1, y1 float64
}

// innerNode is the node in the shadow tree of a control that Chromium has the text in.
func innerNode(n *dom.Node) string {
	switch n.Tag {
	case "select":
		return "DIV"
	case "input":
		switch strings.ToLower(n.Get("type")) {
		case "submit", "reset", "button":
			return ""
		}
	case "textarea":
	default:
		return ""
	}
	if s := n.Get("value"); n.Tag == "input" && s == "" || n.Tag == "textarea" && n.AreaText() == "" {
		return "DIV id='placeholder'"
	}
	return "DIV"
}

// walk collects what b shows. in is the text of the element that it is in.
func (v *view) walk(b *layout.Box, in *textArea) {
	if b == nil || b.Style != nil && b.Style.Opacity == 0 {
		return
	}
	shows := b.Style == nil || b.Style.Visibility == "" || b.Style.Visibility == "visible"
	if shows && b.Style != nil && !b.Anon {
		if b.Style.Background.A > 0 {
			v.any = true
		}
		v.pictures(b.Style, b.Node)
		if b.Image != nil {
			v.image(b.Node)
		}
	}
	if own := b.Node != nil && !b.Anon; own || in == nil {
		in = &textArea{n: b.Node}
		if own {
			in.inner = innerNode(b.Node)
		}
		defer func() {
			if in.any {
				v.add(part{n: in.n, inner: in.inner, marked: in.marked, x: in.x0 - v.p.scrollX, y: in.y0 - v.p.scrollY, w: in.x1 - in.x0, h: in.y1 - in.y0, open: true})
			}
		}()
	}
	for i := range b.Lines {
		l := &b.Lines[i]
		for j := range l.Runs {
			r := &l.Runs[j]
			if r.Box != nil {
				v.walk(r.Box, in)
				continue
			}
			if r.Style != nil && (r.Style.Opacity == 0 || r.Style.Visibility == "hidden") {
				continue
			}
			if r.Img != nil {
				if shows {
					v.image(r.Node)
				}
				continue
			}
			if !shows || r.Color.A == 0 || strings.TrimSpace(r.Text) == "" {
				continue
			}
			if !in.any {
				in.any, in.x0, in.y0, in.x1, in.y1 = true, r.X, l.Y, r.X+r.W, l.Y+l.H
			}
			if in.marked == nil && r.Node != nil && r.Node.HasAttr("elementtiming") {
				in.marked = r.Node
			}
			in.x0, in.y0, in.x1, in.y1 = min(in.x0, r.X), min(in.y0, l.Y), max(in.x1, r.X+r.W), max(in.y1, l.Y+l.H)
		}
	}
	for _, c := range b.Children {
		v.walk(c, in)
	}
}
