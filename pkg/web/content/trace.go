package content

import (
	"cmp"
	"context"
	"image"
	"image/color"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	"godeep/pkg/web/trace"
)

// What the Performance panel records of a page besides its scripts (js/trace.go): how it
// loads, styles, layouts, painting and the frames of the window. Pages that are loaded
// with a fetch.Watch in their context can be recorded; Page.Record tells one that lives.

// Record is told of the begin or the end of a recording by the owner of the page.
func (p *Page) Record(on bool) {
	if p.Runtime != nil {
		p.Runtime.Record(on)
		p.traceMotions(on)
	}
	for _, f := range p.frames {
		if f.page != nil {
			f.page.Record(on)
		}
	}
}

// Process is the number of the page's process in a recording, 0 if it has none.
func (p *Page) Process() int {
	if p.trace == nil {
		return 0
	}
	return p.trace.Process
}

// traceMain says which page it is.
func (p *Page) traceMain(r *trace.Recorder) trace.Args {
	main := p.trace.Outermost()
	return p.trace.Data(r, trace.Args{"isMainFrame": main, "isOutermostMainFrame": main, "page": r.Frame})
}

// TraceFrame describes the page as a frame of the tab.
func (p *Page) TraceFrame(r *trace.Recorder) trace.Args {
	f := trace.Args{"frame": p.trace.Frame(r), "url": p.URL, "name": p.traceName(), "processId": p.Process(),
		"isOutermostMainFrame": p.trace.Outermost(), "isInPrimaryMainFrame": true, "isOpaqueOrigin": p.origin == ""}
	if !p.trace.Outermost() {
		f["parent"] = r.Frame
		f["isInPrimaryMainFrame"] = false
	}
	return f
}

// traceStart is told of a new page, whose first part took from parsed until now.
func (p *Page) traceStart(ctx context.Context, parsed time.Time) {
	p.reached("commit", parsed)
	var around *trace.Page
	if p.iframeDepth > 0 && p.joint.page != nil && p.joint.page != p {
		around = p.joint.page.trace
	}
	p.trace = trace.NewPage(ctx, around, strconv.Itoa(int(p.frameCount.Load())), p.URL == "about:blank")
	if p.trace != nil && p.trace.Outermost() {
		p.trace.Count = p.counters
	}
	p.moments[0] = parsed
	if p.came != nil {
		p.moments[0] = p.came.begun
	}
	r := p.trace.On()
	if r == nil {
		return
	}
	main := p.trace.Outermost()
	r.Add(trace.Event{Name: "FrameCommittedInBrowser", Cat: trace.Details, Ph: "I", At: parsed, Process: trace.Browser, Thread: trace.Main, Args: trace.Args{"data": p.TraceFrame(r)}})
	if p.request != "" || !main {
		at := parsed
		if p.came != nil {
			at = p.came.begun
		}
		p.trace.Mark(r, "navigationStart", trace.UserTiming, at, trace.Args{"data": trace.Args{
			"documentLoaderURL": p.URL, "isLoadingMainFrame": main, "isOutermostMainFrame": main, "navigationId": p.request}})
	}
	p.trace.Now(r, "FrameStartedLoading", trace.Timeline, trace.Args{"frame": p.trace.Frame(r)})
	data := p.traceMain(r)
	data["data"].(trace.Args)["url"], data["data"].(trace.Args)["name"] = p.URL, p.traceName()
	r.Add(trace.Event{Name: "CommitLoad", Cat: trace.Timeline, Ph: "X", At: parsed, Dur: time.Microsecond, Args: data, Process: p.trace.Process, Thread: trace.Main})
	p.traceLayers(r)
	p.traceParsed(r, parsed)
}

func (p *Page) traceParsed(r *trace.Recorder, start time.Time) {
	if r != nil {
		p.trace.Since(r, "ParseHTML", trace.Timeline, start, trace.Args{"beginData": trace.Args{"frame": p.trace.Frame(r), "startLine": 0, "url": p.URL}, "endData": trace.Args{"endLine": -1}})
	}
}

// layerTree is what the frames of the page's window go by.
func (p *Page) layerTree() int { return p.trace.Process }

func (p *Page) traceLayers(r *trace.Recorder) {
	if p.trace.Outermost() {
		p.trace.Now(r, "SetLayerTreeId", trace.Details, p.trace.Data(r, trace.Args{"layerTreeId": p.layerTree()}))
	}
}

// traceLoad is told of the steps of a load.
func (p *Page) traceLoad(step string) {
	now := time.Now()
	if step == "DOMContentLoaded" || step == "load" {
		p.reached(step, now)
	}
	if step == "DOMContentLoaded" {
		p.moments[1] = now
	}
	if p.outer == nil {
		switch step {
		case "DOMContentLoaded":
			p.tellSelf(Parsed, "", "") // the tree is told of first
			p.tellSelf("domContentEventFired", "", "")
		case "load":
			p.tellSelf("loadEventFired", "", "")
			p.tellSelf("frameStoppedLoading", "", "")
		}
	}
	r := p.trace.On()
	if r == nil {
		return
	}
	switch step {
	case "DOMContentLoaded":
		p.trace.Now(r, "MarkDOMContent", trace.Timeline, p.traceMain(r))
		p.trace.Mark(r, "domInteractive", trace.UserTiming+",rail", now, nil)
		p.trace.Mark(r, "domContentLoadedEventStart", trace.UserTiming+",rail", now, nil)
	case "load":
		p.trace.Now(r, "MarkLoad", trace.Timeline, p.traceMain(r))
		p.trace.Mark(r, "domComplete", trace.UserTiming+",rail", now, nil)
		p.trace.Mark(r, "loadEventStart", trace.UserTiming, now, nil)
	}
}

const paintTiming = "loading,rail," + trace.Timeline

// tracePainted records a paint of Paint Timing. largest is nil but for that.
func (p *Page) tracePainted(name string, largest *part) {
	if largest == nil {
		p.reached(name, time.Now())
	}
	r := p.trace.On()
	if r == nil {
		return
	}
	if name == "firstPaint" {
		w, h, _, _ := p.Viewport()
		p.trace.Now(r, "PaintTimingVisualizer::Viewport", "loading", trace.Args{"data": trace.Args{"dpr": cmp.Or(p.ratio, 1), "viewport_rect": []float64{0, 0, w, 0, w, h, 0, h}}})
	}
	data := trace.Args{"navigationId": p.request}
	if largest != nil {
		p.largests++
		kind := "text"
		if largest.picture {
			kind = "image"
		}
		main := p.trace.Outermost()
		data["candidateIndex"], data["isMainFrame"], data["isOutermostMainFrame"], data["size"], data["type"] = p.largests, main, main, int(largest.area), kind
		data["nodeId"], data["nodeName"] = p.nodeID(largest.n), cmp.Or(largest.inner, nodeName(largest.n))
		if largest.url != "" {
			data["url"] = largest.url
		}
	}
	p.trace.Mark(r, name, paintTiming, time.Now(), trace.Args{"data": data})
}

// traceShift records a layout shift. sources are as __timeShift gets them.
func (p *Page) traceShift(moved []shift, score float64, recent bool) {
	r := p.trace.On()
	if r == nil {
		return
	}
	p.shifts.sum += score
	var nodes []trace.Args
	for _, m := range moved {
		box := func(b [4]float64) []float64 { return []float64{b[0], b[1], b[2] - b[0], b[3] - b[1]} }
		nodes = append(nodes, trace.Args{"node_id": p.nodeID(m.n), "old_rect": box(m.old), "new_rect": box(m.now), "debug_name": nodeName(m.n)})
	}
	p.trace.Now(r, "LayoutShift", "loading", trace.Args{"frame": p.trace.Frame(r), "data": trace.Args{"score": score, "weighted_score_delta": score,
		"cumulative_score": p.shifts.sum, "had_recent_input": recent, "impacted_nodes": nodes, "is_main_frame": p.trace.Outermost(), "navigationId": p.request}})
}

func (p *Page) nodeID(n *dom.Node) int {
	if n == nil || p.JSDOM == nil {
		return 0
	}
	return p.JSDOM.ID(n)
}

// nodeName is as Blink's Node::DebugName.
func nodeName(n *dom.Node) string {
	switch {
	case n == nil:
		return ""
	case n.Tag == "" && n.Parent != nil:
		return "#text"
	case n.Tag == "":
		return "#document"
	}
	s := n.Tag
	if strings.HasPrefix(s, "::") {
		return s
	}
	if n.NS == "" {
		s = upper(s)
	}
	if id := n.Get("id"); id != "" {
		s += " id='" + id + "'"
	}
	if c := n.Get("class"); c != "" {
		s += " class='" + c + "'"
	}
	return s
}

func upper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'a' <= c && c <= 'z' {
			b[i] = c - 32
		}
	}
	return string(b)
}

// traceStyles is for a recalculation of the styles: the function that it returns ends it.
func (p *Page) traceStyles() func(elements int) {
	r, end := p.trace.On(), p.trace.Work(trace.Style)
	if r == nil {
		return func(n int) { end(n > 0) }
	}
	begin, start := p.traceAsked(r), time.Now()
	return func(n int) {
		end(n > 0)
		if n > 0 {
			p.trace.Since(r, "UpdateLayoutTree", "blink,"+trace.Timeline, start, trace.Args{"beginData": begin, "elementCount": n})
		}
	}
}

// traceAsked says who asks for a style or a layout: a script, or the window.
func (p *Page) traceAsked(r *trace.Recorder) trace.Args {
	a := trace.Args{"frame": p.trace.Frame(r)}
	if p.Runtime != nil {
		if s := p.Runtime.Stack(); s != nil {
			a["stackTrace"] = s
		}
	}
	return a
}

// traceLayout is for a layout, of which parts are done again, or nil for all of the page.
// given is for one that is given up.
func (p *Page) traceLayout() (done func(parts []*layout.Box), given func()) {
	r, end := p.trace.On(), p.trace.Work(trace.Layout)
	given = func() { end(false) }
	if r == nil {
		return func([]*layout.Box) { end(true) }, given
	}
	begin, start := p.traceAsked(r), time.Now()
	return func(parts []*layout.Box) {
		end(true)
		took := time.Since(start)
		all := boxesIn(p.lastBox)
		dirty, roots := all, []*layout.Box{p.lastBox}
		if parts != nil {
			dirty, roots = 0, parts
			for _, b := range parts {
				dirty += boxesIn(b)
			}
		}
		var l []trace.Args
		for _, b := range roots[:min(len(roots), 50)] {
			if b == nil {
				continue
			}
			n := b.Node
			if n == nil {
				n = p.Doc
			}
			x, y := b.X, b.Y
			l = append(l, trace.Args{"nodeId": p.nodeID(n), "nodeName": nodeName(n), "quads": [][]float64{{x, y, x + b.W, y, x + b.W, y + b.H, x, y + b.H}}})
		}
		begin["dirtyObjects"], begin["totalObjects"], begin["partialLayout"] = dirty, all, parts != nil
		r.Add(trace.Event{Name: "Layout", Cat: trace.Timeline, Ph: "X", At: start, Dur: took, Process: p.trace.Process, Thread: trace.Main,
			Args: trace.Args{"beginData": begin, "endData": trace.Args{"layoutRoots": l}}})
	}, given
}

func boxesIn(b *layout.Box) int {
	if b == nil {
		return 0
	}
	n := 1
	for _, k := range b.Children {
		n += boxesIn(k)
	}
	return n
}

// framesDrawn are those that the window has drawn while the page was recorded.
type framesDrawn struct {
	of   *trace.Recorder
	seq  int
	last time.Time
	left int // screenshots

	stats domStats
}

// domStats is how large the document is, as Chromium's inspector_dom_stats has it.
type domStats struct {
	elements, children, depth int
	most, deepest             *dom.Node // with the most children, and the first so deep
}

func (d *domStats) add(n *dom.Node, depth int) {
	if n.Type == dom.TypeElement {
		d.elements++
	}
	children := 0
	for _, c := range n.Children {
		if c.Type != dom.TypeElement {
			continue
		}
		children++
		d.add(c, depth+1)
		if c.ShadowRoot != nil {
			d.add(c.ShadowRoot, depth+1)
		}
	}
	if children > d.children {
		d.children, d.most = children, n
	}
	if depth > d.depth {
		d.depth, d.deepest = depth, n
	}
}

// traceStats records how large the document is, if that has changed.
func (p *Page) traceStats(r *trace.Recorder) {
	root := p.Doc.First("html")
	if root == nil || !r.Wants(trace.Details) {
		return
	}
	d := domStats{elements: 1, most: root, deepest: root}
	if body := p.Doc.First("body"); body != nil {
		d.children = 1
		d.add(body, 1)
	}
	if d == p.drawn.stats {
		return
	}
	p.drawn.stats = d
	p.trace.Now(r, "DOMStats", trace.Details, p.trace.Data(r, trace.Args{"totalElements": d.elements,
		"maxChildren": trace.Args{"numChildren": d.children, "nodeId": p.nodeID(d.most), "nodeName": nodeName(d.most)},
		"maxDepth":    trace.Args{"depth": d.depth, "nodeId": p.nodeID(d.deepest), "nodeName": nodeName(d.deepest)}}))
}

const (
	// sameFrame is how soon after another a painting is a part of the same frame.
	sameFrame = 2 * time.Millisecond
	// idleFrame is how long nothing is drawn before the frame that was last is idle.
	idleFrame = 100 * time.Millisecond
)

// traceFrame is for a frame of the window. painted ends its painting into dst.
func (p *Page) traceFrame() (painted func(dst *image.NRGBA, scale float64, from time.Time)) {
	r := p.trace.On()
	if r == nil {
		if !p.trace.Measured() {
			return func(*image.NRGBA, float64, time.Time) {}
		}
		task := p.trace.Task()
		return func(*image.NRGBA, float64, time.Time) { task() }
	}
	d := &p.drawn
	if d.of != r {
		*d = framesDrawn{of: r, left: r.Shots.Most}
		p.traceLayers(r)
	}
	tree := p.layerTree()
	compositor := func(name string, args trace.Args) {
		args["layerTreeId"] = tree
		r.Add(trace.Event{Name: name, Cat: trace.Frames, Ph: "I", At: time.Now(), Args: args, Process: p.trace.Process, Thread: trace.Compositor})
	}
	task := p.trace.Task()
	again := time.Since(d.last) < sameFrame
	if !again {
		d.seq++
		if time.Since(d.last) > idleFrame {
			compositor("NeedsBeginFrameChanged", trace.Args{"data": trace.Args{"needsBeginFrame": 1}})
		}
		compositor("BeginFrame", trace.Args{"frameSeqId": d.seq})
		compositor("RequestMainThreadFrame", trace.Args{})
		p.trace.Now(r, "BeginMainThreadFrame", trace.Frames, trace.Args{"layerTreeId": tree, "data": trace.Args{"frameId": d.seq}})
	}
	return func(dst *image.NRGBA, scale float64, from time.Time) {
		if dst == nil { // there is nothing to paint
			task()
			return
		}
		if !again {
			p.traceStats(r)
		}
		b := dst.Bounds()
		x, y, w, h := float64(b.Min.X)/scale, float64(b.Min.Y)/scale, float64(b.Dx())/scale, float64(b.Dy())/scale
		p.trace.Since(r, "Paint", trace.Timeline, from, p.trace.Data(r, trace.Args{"clip": []float64{x, y, x + w, y, x + w, y + h, x, y + h},
			"layerId": 0, "nodeId": p.nodeID(p.Doc), "nodeName": "#document"}))
		done := time.Now()
		p.trace.Since(r, "Commit", trace.Details, done, trace.Args{"layerTreeId": tree, "frameSeqId": d.seq})
		task()
		if !again {
			compositor("ActivateLayerTree", trace.Args{"frameId": d.seq})
			compositor("DrawFrame", trace.Args{"frameSeqId": d.seq})
		}
		if d.left > 0 && r.Wants(trace.Screenshot) {
			d.left--
			r.Add(trace.Event{Name: "Screenshot", Cat: trace.Screenshot, Ph: "I", At: done, Process: trace.Browser, Thread: trace.Main,
				Args: trace.Args{"snapshot": small(dst, r.Shots.Size), "expected_display_time": trace.Micros(done), "frame_sequence": d.seq, "source_id": 1}})
		}
		d.last = time.Now()
	}
}

// small is a copy of img that is no longer than size.
func small(img *image.NRGBA, size int) *image.YCbCr {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if most := max(w, h); most > size {
		w, h = max(w*size/most, 1), max(h*size/most, 1)
	}
	out := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	for y := range h {
		y0, y1 := y*b.Dy()/h, max((y+1)*b.Dy()/h, y*b.Dy()/h+1)
		for x := range w {
			x0, x1 := x*b.Dx()/w, max((x+1)*b.Dx()/w, x*b.Dx()/w+1)
			// The mean of at most four points: enough for a picture this small.
			var s [3]int
			for _, at := range [4][2]int{{x0, y0}, {x1 - 1, y0}, {x0, y1 - 1}, {x1 - 1, y1 - 1}} {
				i := at[1]*img.Stride + at[0]*4
				s[0], s[1], s[2] = s[0]+int(img.Pix[i]), s[1]+int(img.Pix[i+1]), s[2]+int(img.Pix[i+2])
			}
			l, cb, cr := color.RGBToYCbCr(uint8(s[0]/4), uint8(s[1]/4), uint8(s[2]/4))
			out.Y[y*out.YStride+x] = l
			if x&1 == 0 && y&1 == 0 {
				c := y/2*out.CStride + x/2
				out.Cb[c], out.Cr[c] = cb, cr
			}
		}
	}
	return out
}

// Counters are how many documents and nodes there are, with those of the frames.
func (p *Page) Counters() (documents, nodes int) {
	var count func(p *Page)
	count = func(p *Page) {
		documents++
		if p.Doc != nil {
			p.Doc.Walk(func(*dom.Node) { nodes++ })
		}
		for _, f := range p.frames {
			if f.page != nil {
				count(f.page)
			}
		}
	}
	count(p)
	return documents, nodes
}

// Moments are when the way to the page began, and when its document was complete; zero
// if that is still to come.
func (p *Page) Moments() (navigation, complete time.Time) { return p.moments[0], p.moments[1] }

// Meter is what counts the page's work; nil if nothing does.
func (p *Page) Meter() *trace.Page { return p.trace }

// Census is what there is of a page and its frames.
type Census struct {
	Documents, Nodes, Listeners, Boxes int
	Heap                               uint64 // of the scripts, in bytes
}

// Census counts, which takes its time.
func (p *Page) Census() (c Census) {
	var count func(p *Page)
	count = func(p *Page) {
		if p.Runtime != nil {
			c.Listeners += p.Runtime.Listeners()
			c.Heap += p.Runtime.Size()
		}
		c.Boxes += boxesIn(p.lastBox)
		for _, f := range p.frames {
			if f.page != nil {
				count(f.page)
			}
		}
	}
	count(p)
	c.Documents, c.Nodes = p.Counters()
	return c
}

// counters are those of the Memory graph.
func (p *Page) counters() trace.Args {
	documents, nodes := p.Counters()
	a := trace.Args{"documents": documents, "nodes": nodes}
	if p.Runtime != nil {
		a["jsHeapSizeUsed"] = p.Runtime.Size()
	}
	return a
}

// traceStale records that the styles, or the places of what is in n (nil: all), have to be found again, and
// which script made it so.
func (p *Page) traceStale(name string, n *dom.Node) {
	r := p.trace.On()
	if r == nil {
		return
	}
	data := trace.Args{"frame": p.trace.Frame(r)}
	if name == "InvalidateLayout" {
		data["nodeId"] = p.nodeID(cmp.Or(n, p.Doc))
	}
	if p.Runtime != nil {
		if s := p.Runtime.Stack(); s != nil {
			data["stackTrace"] = s
		}
	}
	p.trace.Now(r, name, trace.Details, trace.Args{"data": data})
}

// traceSheet records the parsing of a sheet, if that is still to be done.
func (p *Page) traceSheet(sh *sheet) func() {
	r := p.trace.On()
	if r == nil || sh.blocks != nil || sh.text == "" {
		return func() {}
	}
	start, address := time.Now(), p.URL
	if sh.src != nil && sh.src.url != nil {
		address = sh.src.url.String()
	}
	return func() {
		p.trace.Since(r, "ParseAuthorStyleSheet", "blink,"+trace.Timeline, start, trace.Args{"data": trace.Args{"styleSheetUrl": address}})
	}
}

func (p *Page) traceName() string {
	if p.frameName == nil {
		return ""
	}
	return p.frameName.get()
}

func (p *Page) traceHit(x, y float64, find func() *dom.Node) *dom.Node {
	r, start := p.trace.On(), time.Now()
	n := find()
	if r != nil {
		p.trace.Since(r, "HitTest", "blink,"+trace.Timeline, start, trace.Args{"endData": trace.Args{"x": x - p.scrollX, "y": y - p.scrollY, "nodeId": p.nodeID(n), "nodeName": nodeName(n), "rectilinear": true}})
	}
	return n
}
