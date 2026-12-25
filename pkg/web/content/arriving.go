package content

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
	"godeep/pkg/web/js"
)

// A page appears while its document is still coming in: it is made of what there
// is, and the parser goes on as more comes. What each part needs starts to
// download at once, also while the parser waits for a script or a style sheet.

// arriving is the parser of a document that is still coming in. The page's
// goroutine has it.
type arriving struct {
	in    *Incoming
	parse *dom.Stream
	queue []dom.Piece
	stops []*dom.Node // what the parser is to stop at in what is held
	ended bool        // all of it is in queue

	base  *url.URL    // of the document without its element base
	based bool        // that element is there
	late  []dom.Piece // what is to download once it is

	sheets map[*dom.Node]*sheetFetch
	came   func(*dom.Node)
}

// sheetFetch is a style sheet that is downloading.
type sheetFetch struct {
	done     chan struct{}
	href     string
	from     fetchFrom
	text     string
	readable bool
	url      *url.URL
	policy   string
	warn     string

	inline   bool     // the text of a style element
	asked    *url.URL // of an imported sheet, before any redirect
	referrer string   // the address of the sheet that imports it
	refused  bool     // it isn't what integrity() says
	up       *sheetFetch
	imports  []*sheetFetch // for each @import rule of text; nil: nothing to load
}

// firstPart parses what there is of the document.
func (a *arriving) firstPart() *dom.Node {
	text, last := a.in.take()
	pieces, err := a.parse.Write(text, last)
	for _, p := range pieces {
		p.Add()
	}
	a.ended = last || err != nil
	return a.parse.Doc()
}

// lookAhead parses what has come, and starts the downloads for it.
func (p *Page) lookAhead() {
	a := p.arriving
	if a == nil || a.ended {
		return
	}
	text, last := a.in.take()
	pieces, err := a.parse.Write(text, last)
	a.ended = last || err != nil
	for _, pc := range pieces {
		a.queue = append(a.queue, pc)
		if pc.Moved {
			continue
		}
		wait := !a.based && len(a.late) > 0
		for _, k := range pc.Kids {
			p.addPolicies(k, pc.Parent)
			k.Walk(func(n *dom.Node) { wait = wait || !a.based && isBase(n) })
		}
		if wait {
			a.late = append(a.late, pc)
		} else {
			p.startPiece(pc)
		}
	}
}

func isBase(n *dom.Node) bool { return n.Tag == "base" && strings.TrimSpace(n.Get("href")) != "" }

// startPiece starts the downloads for what is in pc.
func (p *Page) startPiece(pc dom.Piece) {
	a := p.arriving
	var jobs []*imageJob
	var line []queued
	picture := func(n *dom.Node, src string) {
		if src != "" {
			p.scanned.scan(n, true)
			if n.Tag == "img" && p.loadsLater(n, src) {
				return
			}
			line = append(line, queued{n, func() {
				jobs = append(jobs, &imageJob{ref: src, from: p.from(n), nodes: []*dom.Node{n}})
			}})
		}
	}
	for _, k := range pc.Kids {
		k.Walk(func(n *dom.Node) {
			switch n.Tag {
			case "script":
				p.scanned.scan(n, false)
				src := strings.TrimSpace(n.Get("src"))
				if src == "" || !isExecutableScript(n) || isData(n) || p.noJS || p.skipExternalScripts || p.scriptPrefetch[n] != nil {
					break
				}
				if p.scriptPrefetch == nil {
					p.scriptPrefetch = map[*dom.Node]*scriptFetch{}
				}
				line = append(line, queued{n, func() { p.scriptPrefetch[n] = p.fetchScript(p.loading(), src, p.from(n)) }})
			case "link":
				p.scanned.scan(n, false)
				p.loadManifest(n)
				if isSheetLink(n) && a.sheets[n] == nil {
					line = append(line, queued{n, func() { a.sheets[n] = p.startSheet(n) }})
				}
			case "style":
				if a.sheets[n] == nil && p.importsStyle(n) {
					a.sheets[n] = p.startSheet(n)
				}
			case "img":
				picture(n, p.choosePicture(n))
			case "image":
				if isSVGPicture(n) {
					picture(n, svgPictureSrc(n))
				}
			case "video":
				picture(n, strings.TrimSpace(n.Get("poster")))
			}
		})
	}
	p.lineUp(line)
	for _, e := range line {
		e.start()
	}
	p.endLine()
	if p.async != nil && len(jobs) > 0 {
		p.startAsyncImages(p.load, jobs, p.onUpdate)
	}
}

// isSheetLink reports whether n is a style sheet for the screen.
func isSheetLink(n *dom.Node) bool {
	return n.Type == dom.TypeElement && n.Tag == "link" && hasWord(n.Get("rel"), "stylesheet") &&
		strings.TrimSpace(n.Get("href")) != "" && !isNonScreenMedia(strings.TrimSpace(n.Get("media")))
}

// addPolicies adds the policies that the document says itself in k, which is to
// come into the node in. Those of the first part are readPolicies'.
func (p *Page) addPolicies(k, in *dom.Node) {
	head := false
	for n := in; n != nil; n = n.Parent {
		head = head || n.Tag == "head"
	}
	var before []*dom.Node
	var walk func(n *dom.Node, head bool)
	walk = func(n *dom.Node, head bool) {
		before = append(before, n)
		if head && n.Tag == "meta" && strings.EqualFold(strings.TrimSpace(n.Get("http-equiv")), "Content-Security-Policy") {
			u, _ := url.Parse(p.URL)
			more := fetch.MetaCSP(n.Get("content"), p.siteURL(u))
			if len(more) > 0 {
				if p.cspAt == nil {
					p.cspAt = map[*dom.Node]int{}
				}
				was := func(n *dom.Node) {
					if _, ok := p.cspAt[n]; !ok && n.Type == dom.TypeElement {
						p.cspAt[n] = len(p.csp)
					}
				}
				p.wholeDoc(was)
				for _, pc := range p.arriving.queue {
					for _, k := range pc.Kids {
						k.Walk(was)
					}
				}
				for _, n := range before {
					was(n)
				}
				p.csp = append(p.csp[:len(p.csp):len(p.csp)], more...)
				blocked, _ := p.csp.AllowEval()
				p.evalAllowed = blocked == nil
				if p.Runtime != nil {
					p.restrictEval()
				}
			}
		}
		for _, c := range n.Children {
			walk(c, head || n.Tag == "head")
		}
	}
	walk(k, head)
}

// holdMore takes what is next from what has come, as far as it only adds to the
// document, to what is held for bring. It returns the nodes in it that the parser stops
// at: scripts and style sheets.
func (p *Page) holdMore() (stops []*dom.Node) {
	a := p.arriving
	for len(a.queue) > 0 {
		pc := a.queue[0]
		if pc.Kids == nil || pc.Moved || pc.Before != nil || pc.Shadow {
			break
		}
		a.queue = a.queue[1:]
		p.held = append(p.held, heldPart{pc.Parent, pc.Kids})
		for _, k := range pc.Kids {
			stops = append(stops, p.stopsIn(k)...)
		}
	}
	return stops
}

// stopsIn are the scripts and style sheets in k.
func (p *Page) stopsIn(k *dom.Node) (stops []*dom.Node) {
	k.Walk(func(n *dom.Node) {
		if p.scriptsForbidden && isExecutableScript(n) {
			p.refuseScript()
		}
		if isExecutableScript(n) && !p.noJS || isSheetLink(n) || p.importsStyle(n) {
			stops = append(stops, n)
		}
	})
	return stops
}

// nextPart puts what lookAhead has found into the document, up to where the
// parser stops. It returns the nodes that it stops at next, or what tells that more
// has come, or neither at the end of the document.
func (p *Page) nextPart() (stops []*dom.Node, wait <-chan struct{}) {
	a := p.arriving
	if a == nil {
		return nil, nil
	}
	if stops = a.stops; len(stops) > 0 {
		a.stops = nil
		return stops, nil
	}
	p.bring(nil, a.came)
	for len(a.queue) > 0 {
		if stops = p.holdMore(); len(stops) > 0 {
			return stops, nil
		}
		p.bring(nil, a.came)
		if len(a.queue) == 0 {
			break
		}
		pc := a.queue[0]
		a.queue = a.queue[1:]
		p.putPiece(pc)
		if !pc.Moved {
			for _, k := range pc.Kids {
				stops = append(stops, p.stopsIn(k)...)
			}
		}
		if len(stops) > 0 {
			return stops, nil
		}
	}
	if a.ended {
		return nil, nil
	}
	return nil, a.in.more
}

// putPiece does to the document what is more than adding nodes at an end.
func (p *Page) putPiece(pc dom.Piece) {
	if p.JSDOM == nil {
		pc.Add()
		p.Changed()
	} else {
		p.JSDOM.ParsedPiece(pc)
	}
	if pc.Text != "" && pc.Parent.Parent != nil && pc.Parent.Parent.Tag == "title" {
		p.Title, _ = p.Doc.Title()
	}
	if !pc.Moved {
		for _, k := range pc.Kids {
			p.arriving.came(k)
		}
	}
}

// cameIn sees to what is in k, which the parser has put into the document.
func (p *Page) cameIn(k *dom.Node) {
	a := p.arriving
	meta := false
	p.checkAttrs(k)
	p.noticeParsed(k)
	k.Walk(func(n *dom.Node) {
		switch n.Tag {
		case "style":
			if !isNonScreenMedia(strings.TrimSpace(n.Get("media"))) && p.sheets.of[n] == nil && p.heldSheets[n] == nil {
				p.setSheet(n, p.styleText(n))
			}
		case "title":
			p.Title, _ = p.Doc.Title()
		case "meta":
			meta = true
		case "base":
			if isBase(n) && !a.based {
				a.based = true
				p.readBase(a.base)
				p.docNow()
				for _, pc := range a.late {
					p.startPiece(pc)
				}
				a.late = nil
			}
		}
	})
	if meta {
		p.bodyPolicy = metaPolicy(p.Doc, p.Doc.First("head"))
	}
	p.docNow()
	if p.JSDOM == nil {
		p.prefetchAlone(k)
		p.Changed()
	}
}

// needsScripts reports whether something in what has come, but isn't in the
// document yet, needs the scripts' engine; noJS says that it may have none.
func (p *Page) needsScripts(noJS bool) (yes bool) {
	for _, pc := range p.arriving.queue {
		if pc.Moved {
			continue
		}
		for _, k := range pc.Kids {
			yes = yes || !noJS && (hasExecutableScripts(k) || autofocuses(k) || autoplays(k))
			k.Walk(func(n *dom.Node) { yes = yes || isFrame(n) })
		}
	}
	return yes
}

// isFrame reports whether n is an iframe with a document to load.
func isFrame(n *dom.Node) bool {
	return n.Tag == "iframe" && (strings.TrimSpace(n.Get("src")) != "" || n.Get("srcdoc") != "")
}

// arriveQuietly puts the rest of a document that has had no script so far into the
// page. It returns before that if something needs the engine (needs), or with ok
// false if the page is to go.
func (p *Page) arriveQuietly(noJS bool) (needs, ok bool) {
	a, load, blank := p.arriving, p.load, time.Now().Add(blankFor)
	a.came = p.cameIn
	for {
		var wait <-chan struct{}
		if !p.take(func() {
			for load.Err() == nil {
				if len(a.stops) > 0 {
					n := a.stops[0]
					p.bring(n, a.came)
					if wait = p.sheetToCome(n); wait != nil {
						return
					}
					a.stops = a.stops[1:]
					continue
				}
				p.lookAhead()
				if needs = p.needsScripts(noJS); needs {
					return
				}
				if a.stops, wait = p.nextPart(); len(a.stops) == 0 {
					return
				}
			}
		}) {
			return false, false
		}
		if needs || wait == nil {
			return needs, true
		}
		p.await(load.Done(), wait, blank)
	}
}

// aloneWait is how long a page that no window has waits at most before it looks
// at its frames again.
const aloneWait = 5 * time.Millisecond

// stepAlone runs what is due in such a page and in its frames, and says how long
// there is nothing to do.
func (p *Page) stepAlone(ctx context.Context, s *js.Settling) (done bool, sleep time.Duration, err error) {
	done, sleep, err = s.Step(ctx, tickBudget)
	if err == nil && len(p.frames) > 0 {
		p.tickFrames()
		sleep = min(sleep, aloneWait)
	}
	return done, sleep, err
}

// settleAlone is Runtime.Settle for such a page with frames.
func (p *Page) settleAlone(ctx context.Context, limit, wait time.Duration) {
	s := p.Runtime.Settling(limit, wait)
	for {
		done, sleep, err := p.stepAlone(ctx, s)
		if done || err != nil {
			return
		}
		select {
		case fn := <-p.Runtime.Posted():
			p.Runtime.RunPosted(fn)
		case <-time.After(sleep):
		case <-ctx.Done():
			return
		}
	}
}

// goesOn reports whether a script has sent the page on to another. Its window does that.
func (p *Page) goesOn() bool {
	return p.PendingNav != "" || p.PendingPost != nil || p.PendingReload
}

// await waits for what the parser waits for. Meanwhile the page goes to its
// owner, and what else comes of the document starts its downloads. blank is when a
// page without a body is shown too.
func (p *Page) await(stopped, wait <-chan struct{}, blank time.Time) {
	var more <-chan struct{}
	if p.arriving != nil {
		if more = p.arriving.in.more; more == wait {
			more = nil
			p.arriving.in.rest()
		}
	}
	var idle *js.Settling // of a page that no window has yet, or none at all: nothing else runs its tasks
	if p.turn == nil && p.wallClock && p.Runtime != nil {
		idle = p.Runtime.Settling(math.MaxInt64/2, 0)
	}
	for {
		left := time.Until(blank)
		if p.onLive != nil && (left <= 0 || p.goesOn() || p.Doc.First("body") != nil) {
			p.goLive()
			idle = nil
		}
		var show <-chan time.Time
		var posted <-chan func()
		if idle != nil {
			_, sleep, err := p.stepAlone(p.ctxOrBG(), idle)
			if err != nil {
				return
			}
			if p.onLive != nil {
				if p.goesOn() {
					continue
				}
				sleep = min(sleep, left)
			}
			show, posted = time.After(sleep), p.Runtime.Posted()
		} else if p.onLive != nil {
			show = time.After(left)
		}
		select {
		case <-wait:
			return
		case <-stopped:
			return
		case <-show:
		case fn := <-posted:
			p.Runtime.RunPosted(fn)
		case <-more:
			if !p.take(p.lookAhead) {
				return
			}
		}
	}
}

// lookAheadUntil has the parser look ahead until come is closed, once engine is,
// if that isn't nil: the engine has the page before.
func (p *Page) lookAheadUntil(engine, come <-chan struct{}) {
	more := (<-chan struct{})(p.arriving.in.more)
	if engine != nil {
		more = nil
	}
	for {
		select {
		case <-come:
			return
		case <-engine:
			engine, more = nil, p.arriving.in.more
		case <-more:
			p.lookAhead()
		}
	}
}

// startSheet starts the download of the style sheet n.
func (p *Page) startSheet(n *dom.Node) *sheetFetch {
	s := &sheetFetch{done: make(chan struct{}), href: strings.TrimSpace(n.Get("href")), from: p.from(n)}
	if n.Tag == "style" {
		s = p.styleFetch(n, p.styleText(n))
	}
	p.fetching(func(ctx context.Context) {
		defer close(s.done)
		p.fetchSheet(ctx, s)
	})
	return s
}

func (p *Page) fetching(do func(context.Context)) {
	ctx := p.loading()
	p.spawn(func(context.Context) { do(ctx) })
}

// fetchSheet downloads s and what it imports. It runs on any goroutine.
func (p *Page) fetchSheet(ctx context.Context, s *sheetFetch) {
	if s.inline {
		p.fetchSheetImports(ctx, s)
		return
	}
	start := time.Now()
	b, meta, err := p.fetchSubresourceWithMeta(ctx, s.href, "style", s.from, "text/css,*/*;q=0.1", s.referrer, s.from.policy, false)
	dur := time.Since(start)
	absURL := meta.URL
	if absURL == "" {
		absURL = s.href
	}
	if pu, perr := url.Parse(absURL); perr == nil && pu.Scheme != "" {
		s.url = pu
	}
	s.policy = meta.ReferrerPolicy
	entry := NetworkEntry{
		Kind:       "stylesheet",
		Method:     http.MethodGet,
		URL:        absURL,
		Status:     meta.Status,
		DurationMS: dur.Milliseconds(),
		Referer:    meta.Referer,
		Origin:     meta.Origin,
	}
	if err != nil {
		s.warn = err.Error()
		var se *fetch.StatusError
		if errors.As(err, &se) && se.Status != 0 {
			entry.Status = se.Status
		}
		entry.Error = err.Error()
		s.refused = meta.Mismatch
	} else {
		entry.Bytes = len(b)
		s.text, s.readable = sheetText(b), meta.Readable
	}
	p.AddNetwork(entry)
	if s.warn == "" {
		p.fetchSheetImports(ctx, s)
	}
}

// useSheet gives n the style sheet s, which has come.
func (p *Page) useSheet(n *dom.Node, s *sheetFetch) {
	if s.warn != "" {
		p.Warnings = append(p.Warnings, s.warn)
		return
	}
	if s.url == nil && p.Base != nil {
		clearInlineStylesheetReferrers(s.text, p.Base, p.cssReferrers)
	}
	sh := p.setSheet(n, p.cssOf(s))
	sh.opaque = !s.readable
	p.takeImports(sh, s)
}

// sheetToCome returns what closes when the style sheet n, which is in the document,
// has come. nil: it has, and n has it.
func (p *Page) sheetToCome(n *dom.Node) <-chan struct{} {
	a := p.arriving
	s := a.sheets[n]
	if s == nil {
		s = p.startSheet(n)
		a.sheets[n] = s
	}
	select {
	case <-s.done:
	default:
		return s.done
	}
	if isConnected(n) && isSheetLink(n) && p.sheets.of[n] == nil {
		p.useSheet(n, s)
	}
	if sh := p.sheets.of[n]; s.inline && isConnected(n) && sh != nil && sh.src == nil && sh.text == s.text {
		p.takeImports(sh, s)
		p.sheetsChanged(n)
	}
	return nil
}

// writesHead reports whether the script n may write to the document in its head,
// which needs the body that is yet to come.
func (p *Page) writesHead(n *dom.Node) bool {
	if p.arriving == nil || p.arriving.ended || p.Doc.First("body") != nil {
		return false
	}
	code := n.TextContent()
	if sf := p.scriptPrefetch[n]; sf != nil {
		code = string(sf.body)
	}
	if !strings.Contains(code, "document.write") {
		return false
	}
	j, _ := findHeld(p.held, func(k *dom.Node) bool { return k.Tag == "body" && k.NS == "" })
	return j < 0
}

// toCome reports whether the parser has yet to put n into the document.
func (p *Page) toCome(n *dom.Node) (yes bool) {
	for n.Parent != nil {
		n = n.Parent
	}
	for _, h := range p.held {
		yes = yes || slices.Contains(h.kids, n)
	}
	for _, pc := range p.arriving.queue {
		yes = yes || !pc.Moved && slices.Contains(pc.Kids, n)
	}
	return yes
}
