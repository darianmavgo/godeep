package devtools

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

func init() {
	Register("Overlay", func(s *Session) Part {
		o := s.Overlay()
		return Part{Commands: o.commands(), Page: o.page, Close: o.disable}
	})
}

// Drawn is what a Target has too if it is a window: it paints Session.Overlay over the
// page, and gives it the mouse before the page.
type Drawn interface {
	// OverlayChanged asks for a frame. It comes on the goroutine of the page.
	OverlayChanged()
}

// Overlay is what the developer tools draw over a page, and the choice of an element in it
// with the mouse, as Chromium's InspectorOverlayAgent has them. Its functions are for the
// goroutine that has the page.
type Overlay struct {
	s      *Session
	on     bool
	draws  *overlayPage // nil until something is shown
	scale  float64      // pixels of the overlay in one of the page's: its zoom
	tool   *tool        // that shows now
	mode   string       // of setInspectMode
	config *highlightConfig
	paused string      // the message, while the debugger holds the page
	deaf   func()      // ends listening for a new size of the page
	sized  *time.Timer // hides the size again
	stays  staying

	flashes flashes
	meter   *Meter
	hinge   *screenPart
	cutout  *screenPart
	held    bool // what holds up scrolling shows
	layers  bool // and the borders of layers

	hovered *dom.Node     // while one is chosen
	target  *dom.Node     // what the mouse would press, if that is another
	bare    bool          // without the tooltip
	swallow bool          // the next release of the mouse
	wants   *dom.Node     // of Inspect, before the client is there
	asked   *content.Page // the page of wants
}

// tool is one kind of drawing.
type tool struct {
	page    string // that the overlay's script has for it
	draw    func()
	under   bool // what stays is drawn too
	hides   bool // hideHighlight ends it,
	flees   bool // and a move of the mouse
	choose  bool // the mouse chooses an element
	forward bool // the overlay's page gets the events
	heard   func(message json.RawMessage)
}

// lasting is a drawing of a node that stays.
type lasting[C any] struct {
	n *dom.Node
	c *C
}

type staying struct {
	grids      []lasting[gridConfig]
	flexes     []lasting[flexConfig]
	snaps      []lasting[snapConfig]
	containers []lasting[containerConfig]
	isolated   []lasting[isolationConfig]
}

func (l *staying) empty() bool {
	return len(l.grids)+len(l.flexes)+len(l.snaps)+len(l.containers)+len(l.isolated) == 0
}

// Overlay is that of s. That of a session with a tab is its page's.
func (s *Session) Overlay() *Overlay {
	if shown := s.Shown(); shown != s {
		return shown.Overlay()
	}
	if s.overlay == nil {
		s.overlay = &Overlay{s: s, scale: 1}
	}
	return s.overlay
}

func (o *Overlay) commands() Commands {
	nothing := func(*Call) (any, error) { return nil, nil }
	all := Commands{
		"enable":  o.enable,
		"disable": func(*Call) (any, error) { o.disable(); return nil, nil },

		"highlightNode":                 o.highlightNode,
		"highlightRect":                 o.highlightRect,
		"highlightQuad":                 o.highlightQuad,
		"highlightFrame":                o.highlightFrame,
		"highlightSourceOrder":          o.sourceOrder,
		"hideHighlight":                 func(*Call) (any, error) { o.hide(); return nil, nil },
		"setInspectMode":                o.setMode,
		"setPausedInDebuggerMessage":    o.setPaused,
		"setShowViewportSizeOnResize":   o.setSize,
		"setShowHinge":                  o.setHinge,
		"setShowDisplayCutout":          o.setCutout,
		"setShowGridOverlays":           o.setGrids,
		"setShowFlexOverlays":           o.setFlexes,
		"setShowScrollSnapOverlays":     o.setSnaps,
		"setShowContainerQueryOverlays": o.setContainers,
		"setShowIsolatedElements":       o.setIsolated,
		"setShowWindowControlsOverlay":  o.setControls,

		"setShowPaintRects":            o.flash(func(f *flashes) *bool { return &f.paints }),
		"setShowLayoutShiftRegions":    o.flash(func(f *flashes) *bool { return &f.shifts }),
		"setShowFPSCounter":            o.shows(o.setMeter),
		"setShowDebugBorders":          o.shows(o.setLayers),
		"setShowScrollBottleneckRects": o.shows(o.setHeld),

		"getHighlightObjectForTest":            o.testNode,
		"getGridHighlightObjectsForTest":       o.testGrids,
		"getSourceOrderHighlightObjectForTest": o.testOrder,
	}
	for _, name := range []string{"setShowAdHighlights", "setShowHitTestBorders", "setShowWebVitals", "setShowInspectedElementAnchor"} {
		all[name] = nothing
	}
	return all
}

func (o *Overlay) enable(*Call) (any, error) {
	if !o.s.Nodes().on {
		return nil, errors.New("DOM should be enabled first")
	}
	o.on = true
	if n := o.wants; n != nil {
		o.wants = nil
		o.chosen(n, content.Held{})
	}
	return nil, nil
}

func (o *Overlay) disable() {
	was := o.tool != nil
	o.unsize()
	o.setMeter(false)
	o.setHeld(false)
	o.setLayers(false)
	o.setPart(&o.hinge, nil)
	o.setPart(&o.cutout, nil)
	o.s.pausedFor.Store("")
	if o.flashes.paints || o.flashes.shifts {
		o.flashes.paints, o.flashes.shifts = false, false
		o.watchFlashes(o.s.Page())
	}
	o.flashes.mu.Lock()
	o.flashes.rects = nil
	o.flashes.mu.Unlock()
	o.on, o.tool, o.mode, o.config, o.paused, o.deaf, o.sized, o.stays = false, nil, "", nil, "", nil, nil, staying{}
	o.hovered, o.target, o.bare, o.swallow, o.wants = nil, nil, false, false, nil
	o.draws.close()
	o.draws = nil
	if was {
		o.changed()
	}
}

// page forgets the nodes of the page that is gone.
func (o *Overlay) page(p *content.Page) {
	if o.flashes.paints || o.flashes.shifts {
		o.watchFlashes(p)
	}
	o.stays, o.hovered, o.target, o.wants, o.paused = staying{}, nil, nil, nil, ""
	o.s.pausedFor.Store("")
	o.pick()
}

func (o *Overlay) changed() {
	if o.draws != nil {
		o.draws.stale = true
	}
	if t, ok := o.s.target.(Drawn); ok {
		t.OverlayChanged()
	}
}

func (o *Overlay) marks() highlighter {
	x, y, _, _, _ := o.s.page.Visual()
	return highlighter{o.s.Nodes(), o.scale, x, y}
}

// show makes t the tool, nil for none.
func (o *Overlay) show(t *tool) error {
	was := o.tool
	o.tool = nil
	if t != nil && !o.on {
		return &Error{Code: invalidRequest, Message: "Overlay must be enabled before a tool can be shown"}
	}
	o.tool = t
	if t != nil || was != nil {
		o.changed()
	}
	return nil
}

// pick shows what is to be seen when nothing else is.
func (o *Overlay) pick() {
	var t *tool
	switch {
	case o.mode == "searchForNode" || o.mode == "searchForUAShadowDOM":
		o.hovered = nil
		t = &tool{page: "highlight", draw: o.drawHovered, under: true, choose: true}
	case o.mode == "captureAreaScreenshot":
		t = &tool{page: "screenshot", forward: true, draw: func() {}, heard: o.captured}
	case o.paused != "":
		t = &tool{page: "paused", forward: true, draw: func() { o.draws.do("drawPausedInDebuggerMessage", o.paused) }}
	case !o.stays.empty():
		t = &tool{page: "persistent", forward: len(o.stays.isolated) > 0, draw: o.drawStaying, heard: o.resized}
	}
	if o.on || t == nil {
		_ = o.show(t)
	}
}

func (o *Overlay) hide() {
	if o.tool != nil && o.tool.hides {
		o.pick()
	}
}

func (o *Overlay) drawStaying() {
	h := o.marks()
	put := func(what string, v obj) {
		if v != nil {
			o.draws.do(what, v)
		}
	}
	for _, l := range o.stays.grids {
		put("drawGridHighlight", h.grid(l.n, l.c))
	}
	for _, l := range o.stays.flexes {
		put("drawFlexContainerHighlight", h.flex(l.n, l.c))
	}
	for _, l := range o.stays.snaps {
		put("drawScrollSnapHighlight", h.snaps(l.n, l.c))
	}
	for _, l := range o.stays.containers {
		put("drawContainerQueryHighlight", h.container(l.n, l.c))
	}
	for i, l := range o.stays.isolated {
		put("drawIsolatedElementHighlight", h.isolated(l.n, l.c, i))
	}
}

// boxed reports whether n is shown.
func (o *Overlay) boxed(n *dom.Node) bool {
	p := o.s.Nodes().Page(n)
	return p != nil && p.BoxName(n) != ""
}

func (o *Overlay) highlightNode(c *Call) (any, error) {
	if err := need(c, "highlightConfig"); err != nil {
		return nil, err
	}
	var in struct {
		NodeRef
		HighlightConfig *highlightConfig
		Selector        string
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := o.s.Nodes().Find(in.NodeRef)
	if err != nil {
		return nil, err
	}
	if err := in.HighlightConfig.check(); err != nil {
		return nil, err
	}
	if o.s.Nodes().Page(n) == nil {
		return nil, &Error{Code: invalidRequest, Message: "The node's document is not active"}
	}
	return nil, o.highlight(n, in.HighlightConfig, in.Selector)
}

func (c *highlightConfig) check() error {
	if c == nil {
		return errors.New("Internal error: highlight configuration parameter is missing")
	}
	switch c.ColorFormat {
	case "", "rgb", "hex", "hsl", "hwb":
		return nil
	}
	return &Error{Code: invalidParams, Message: "Unknown color format"}
}

func (o *Overlay) highlight(n *dom.Node, c *highlightConfig, selector string) error {
	return o.show(&tool{page: "highlight", under: true, hides: true, flees: true, draw: func() {
		h := o.marks()
		o.draws.do("drawHighlight", h.node(n, c, c.ShowInfo && o.boxed(n)))
		p := h.t.Page(n)
		if p == nil || selector == "" {
			return
		}
		sels, err := css.ParseSelectors(selector)
		if err != nil {
			return
		}
		n.Root().Walk(func(m *dom.Node) {
			if m.Type == dom.TypeElement && css.MatchAnyScope(sels, m, nil) {
				o.draws.do("drawHighlight", h.node(m, c, false))
			}
		})
	}})
}

func (o *Overlay) quad(q quad, fill, outline *rgba) error {
	return o.show(&tool{page: "highlight", hides: true, draw: func() {
		o.draws.do("drawHighlight", obj{"paths": []obj{aPath(q, fill, outline, "")}, "showRulers": false, "showExtensionLines": false, "showAccessibilityInfo": true, "colorFormat": "hex"})
	}})
}

func (o *Overlay) highlightRect(c *Call) (any, error) {
	if err := need(c, "x", "y", "width", "height"); err != nil {
		return nil, err
	}
	var in struct {
		X, Y, Width, Height int
		Color, OutlineColor *rgba
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	x, y, r, b := float64(in.X), float64(in.Y), float64(in.X+in.Width), float64(in.Y+in.Height)
	return nil, o.quad(quad{x, y, r, y, r, b, x, b}, in.Color, in.OutlineColor)
}

func (o *Overlay) highlightQuad(c *Call) (any, error) {
	var in struct {
		Quad                []float64
		Color, OutlineColor *rgba
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if len(in.Quad) != 8 {
		return nil, errors.New("Invalid Quad format")
	}
	return nil, o.quad(quad(in.Quad), in.Color, in.OutlineColor)
}

func (o *Overlay) highlightFrame(c *Call) (any, error) {
	var in struct {
		FrameID                           string
		ContentColor, ContentOutlineColor *rgba
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.FrameID == o.s.FrameID() {
		o.pick()
		return nil, nil
	}
	t := o.s.Nodes()
	if c.Page != nil {
		t.Page(c.Page.Doc) // finds the frames
	}
	for doc := range t.pages {
		if at := t.owner(doc); at != nil && t.FrameIn(at) == in.FrameID {
			return nil, o.highlight(at, &highlightConfig{ShowInfo: true, ContentColor: in.ContentColor, outline: in.ContentOutlineColor}, "")
		}
	}
	return nil, errors.New("Invalid frame id")
}

func (h highlighter) order(n *dom.Node, outline *rgba, place int) obj {
	paths := []obj{}
	if q, ok := h.quads(n); ok {
		paths = append(paths, aPath(q.Border, nil, outline, "border"))
	}
	return obj{"paths": paths, "sourceOrder": place}
}

func (o *Overlay) sourceOrder(c *Call) (any, error) {
	var in struct {
		NodeRef
		SourceOrderConfig struct{ ParentOutlineColor, ChildOutlineColor *rgba }
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := o.s.Nodes().Find(in.NodeRef)
	if err != nil {
		return nil, err
	}
	return nil, o.show(&tool{page: "sourceOrder", hides: true, draw: func() {
		h := o.marks()
		p := h.t.Page(n)
		if p == nil {
			return
		}
		o.draws.do("drawSourceOrder", h.order(n, in.SourceOrderConfig.ParentOutlineColor, 0))
		place := 1
		for _, k := range n.Children {
			if k.Type != dom.TypeElement || p.ComputedStyle(k, "display") == "none" || p.ComputedStyle(k, "visibility") == "hidden" {
				continue
			}
			o.draws.do("drawSourceOrder", h.order(k, in.SourceOrderConfig.ChildOutlineColor, place))
			place++
		}
	}})
}

func (o *Overlay) setPaused(c *Call) (any, error) {
	var in struct{ Message string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	o.paused = in.Message
	o.s.pausedFor.Store(in.Message)
	o.pick()
	return nil, nil
}

func (o *Overlay) setSize(c *Call) (any, error) {
	var in struct{ Show bool }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if o.unsize(); in.Show {
		o.deaf = o.s.target.Watch().Listen(func(step any) {
			if t, ok := step.(*content.FrameStep); ok && t.Event == "frameResized" {
				o.s.give(func(p *content.Page) {
					if p == t.Of {
						o.showSize()
					}
				}, false, false)
			}
		})
	}
	return nil, nil
}

// showSize shows how large the page is now, for a second after the last change.
func (o *Overlay) showSize() {
	if !o.on || o.deaf == nil {
		return
	}
	_ = o.show(&tool{page: "viewportSize", draw: func() { o.draws.do("drawViewSize", "") }})
	if o.sized != nil {
		o.sized.Stop()
	}
	var mine *time.Timer
	mine = time.AfterFunc(time.Second, func() {
		o.s.give(func(*content.Page) {
			if o.sized == mine {
				o.sized = nil
				o.pick()
			}
		}, false, false)
	})
	o.sized = mine
}

func (o *Overlay) unsize() {
	if o.deaf != nil {
		o.deaf()
		o.deaf = nil
	}
	if o.sized != nil {
		o.sized.Stop()
		o.sized = nil
	}
}

func (o *Overlay) setControls(c *Call) (any, error) {
	var in struct{ WindowControlsOverlayConfig obj }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.WindowControlsOverlayConfig == nil {
		return nil, o.show(nil)
	}
	return nil, o.show(&tool{page: "windowControlsOverlay", draw: func() { o.draws.do("drawWindowControlsOverlay", in.WindowControlsOverlayConfig) }})
}

// lasts finds the nodes of configs for drawings that stay.
func lasts[C any](o *Overlay, l []C, id func(*C) int, find func(int) (*dom.Node, error)) ([]*dom.Node, error) {
	var out []*dom.Node
	for i := range l {
		n, err := find(id(&l[i]))
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

func (o *Overlay) node(id int) (*dom.Node, error) { return o.s.Nodes().Find(NodeRef{NodeID: &id}) }

func (o *Overlay) setGrids(c *Call) (any, error) {
	type one struct {
		NodeID              int
		GridHighlightConfig gridConfig
	}
	var in struct{ GridNodeHighlightConfigs []one }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	l, err := lasts(o, in.GridNodeHighlightConfigs, func(c *one) int { return c.NodeID }, o.node)
	if err != nil {
		return nil, err
	}
	o.stays.grids = nil
	for i, n := range l {
		o.stays.grids = append(o.stays.grids, lasting[gridConfig]{n, &in.GridNodeHighlightConfigs[i].GridHighlightConfig})
	}
	o.pick()
	return nil, nil
}

func (o *Overlay) setFlexes(c *Call) (any, error) {
	type one struct {
		NodeID                       int
		FlexContainerHighlightConfig flexConfig
	}
	var in struct{ FlexNodeHighlightConfigs []one }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	l, err := lasts(o, in.FlexNodeHighlightConfigs, func(c *one) int { return c.NodeID }, o.node)
	if err != nil {
		return nil, err
	}
	o.stays.flexes = nil
	for i, n := range l {
		o.stays.flexes = append(o.stays.flexes, lasting[flexConfig]{n, &in.FlexNodeHighlightConfigs[i].FlexContainerHighlightConfig})
	}
	o.pick()
	return nil, nil
}

func (o *Overlay) setSnaps(c *Call) (any, error) {
	type one struct {
		NodeID                             int
		ScrollSnapContainerHighlightConfig snapConfig
	}
	var in struct{ ScrollSnapHighlightConfigs []one }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	l, err := lasts(o, in.ScrollSnapHighlightConfigs, func(c *one) int { return c.NodeID }, o.node)
	if err != nil {
		return nil, err
	}
	o.stays.snaps = nil
	for i, n := range l {
		o.stays.snaps = append(o.stays.snaps, lasting[snapConfig]{n, &in.ScrollSnapHighlightConfigs[i].ScrollSnapContainerHighlightConfig})
	}
	o.pick()
	return nil, nil
}

func (o *Overlay) setContainers(c *Call) (any, error) {
	type one struct {
		NodeID                                 int
		ContainerQueryContainerHighlightConfig containerConfig
	}
	var in struct{ ContainerQueryHighlightConfigs []one }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	l, err := lasts(o, in.ContainerQueryHighlightConfigs, func(c *one) int { return c.NodeID }, o.node)
	if err != nil {
		return nil, err
	}
	o.stays.containers = nil
	for i, n := range l {
		o.stays.containers = append(o.stays.containers, lasting[containerConfig]{n, &in.ContainerQueryHighlightConfigs[i].ContainerQueryContainerHighlightConfig})
	}
	o.pick()
	return nil, nil
}

func (o *Overlay) setIsolated(c *Call) (any, error) {
	type one struct {
		NodeID                       int
		IsolationModeHighlightConfig isolationConfig
	}
	var in struct{ IsolatedElementHighlightConfigs []one }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	l, err := lasts(o, in.IsolatedElementHighlightConfigs, func(c *one) int { return c.NodeID }, o.s.Nodes().Element)
	if err != nil {
		return nil, err
	}
	o.stays.isolated = nil
	for i, n := range l {
		o.stays.isolated = append(o.stays.isolated, lasting[isolationConfig]{n, &in.IsolatedElementHighlightConfigs[i].IsolationModeHighlightConfig})
	}
	o.pick()
	return nil, nil
}

// resized is what the overlay's page says when an isolated element is made larger by its edge.
func (o *Overlay) resized(m json.RawMessage) {
	var in struct {
		HighlightType, NewWidth, NewHeight, ResizerType string
		HighlightIndex                                  int
	}
	if json.Unmarshal(m, &in) != nil || in.HighlightType != "isolatedElement" || in.HighlightIndex < 0 || in.HighlightIndex >= len(o.stays.isolated) {
		return
	}
	n := o.stays.isolated[in.HighlightIndex].n
	p := o.s.Nodes().Page(n)
	if p == nil {
		return
	}
	set := func(name, value string) {
		text := strings.TrimSpace(n.Get("style"))
		props := css.ReadDecls(text)
		for i := len(props) - 1; i >= 0; i-- {
			if d := props[i]; !d.Off && strings.EqualFold(d.Name, name) {
				text = text[:d.At.From] + text[d.At.To:]
			}
		}
		if text = strings.TrimSpace(text); text != "" && !strings.HasSuffix(text, ";") {
			text += ";"
		}
		p.SetInlineStyle(n, strings.TrimSpace(text+" "+name+": "+value+" !important;"))
	}
	if in.ResizerType != "height" {
		set("width", in.NewWidth)
	}
	if in.ResizerType != "width" {
		set("height", in.NewHeight)
	}
	o.changed()
}

// captured is what the overlay's page says when a part of the page was marked.
func (o *Overlay) captured(m json.RawMessage) {
	var in struct{ X, Y, Width, Height float64 }
	if json.Unmarshal(m, &in) != nil || in.X == 0 || in.Y == 0 || in.Width == 0 || in.Height == 0 || o.s.page == nil {
		return
	}
	left, top := o.corner()
	in.X, in.Width = min(in.X, in.X+in.Width), max(in.Width, -in.Width)
	in.Y, in.Height = min(in.Y, in.Y+in.Height), max(in.Height, -in.Height)
	o.s.Event("Overlay.screenshotRequested", obj{"viewport": obj{
		"x": in.X/o.scale + float64(int(left)), "y": in.Y/o.scale + float64(int(top)), "width": in.Width / o.scale, "height": in.Height / o.scale, "scale": 1,
	}})
}

func (o *Overlay) testNode(c *Call) (any, error) {
	var in struct {
		NodeID                int
		IncludeStyle          bool
		ColorFormat           string
		ShowAccessibilityInfo *bool
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := o.node(in.NodeID)
	if err != nil {
		return nil, err
	}
	config := testHighlight()
	config.ShowStyles, config.ColorFormat, config.ShowAccessibilityInfo = in.IncludeStyle, cmp.Or(in.ColorFormat, "hex"), in.ShowAccessibilityInfo
	return asOrdered(obj{"highlight": o.marks().node(n, config, true)}, highlightOrder), nil
}

func (o *Overlay) testGrids(c *Call) (any, error) {
	var in struct{ NodeIDs []int }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	l := []obj{}
	for _, id := range in.NodeIDs {
		n, err := o.node(id)
		if err != nil {
			return nil, err
		}
		if g := o.marks().grid(n, testGrid()); g != nil {
			l = append(l, g)
		}
	}
	if len(l) == 0 {
		return obj{"highlights": obj{}}, nil
	}
	return asOrdered(obj{"highlights": obj{"gridHighlights": l}}, highlightOrder), nil
}

func (o *Overlay) testOrder(c *Call) (any, error) {
	var in struct{ NodeID int }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := o.node(in.NodeID)
	if err != nil {
		return nil, err
	}
	return asOrdered(obj{"highlight": o.marks().order(n, &rgba{224, 90, 183, ptr(1 / 255.)}, 0)}, highlightOrder), nil
}

// Choosing an element.

func (o *Overlay) setMode(c *Call) (any, error) {
	var in struct {
		Mode            string
		HighlightConfig *highlightConfig
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if !slices.Contains([]string{"none", "searchForNode", "searchForUAShadowDOM", "captureAreaScreenshot"}, in.Mode) {
		return nil, errors.New("Unknown mode \"" + in.Mode + "\" was provided.")
	}
	if err := in.HighlightConfig.check(); err != nil {
		return nil, err
	}
	if in.Mode != "none" && !o.on {
		return nil, nil
	}
	o.mode, o.config, o.swallow = in.Mode, in.HighlightConfig, false
	o.pick()
	return nil, nil
}

func (o *Overlay) drawHovered() {
	n := o.hovered
	if n == nil {
		return
	}
	h := o.marks()
	m := h.node(n, o.config, !o.bare && o.config.ShowInfo && o.boxed(n))
	if o.target != nil {
		if q, ok := h.quads(o.target); ok {
			m["paths"] = append(m["paths"].([]obj), aPath(q.Border, o.config.EventTargetColor, nil, ""))
		}
	}
	o.draws.do("drawHighlight", m)
}

// host is n, or the element whose inside, made by the browser, n is in.
func (o *Overlay) host(n *dom.Node) *dom.Node {
	for {
		root := n.Root()
		if root == nil || root.ShadowHost == nil || shadowType(root) != "user-agent" {
			return n
		}
		n = root.ShadowHost
	}
}

// corner is the point of the document that the window shows at its top left.
func (o *Overlay) corner() (left, top float64) {
	_, _, left, top = o.s.page.Viewport()
	x, y, _, _, _ := o.s.page.Visual()
	return left + x, top + y
}

// at is the element at a point of the window, in the page's pixels.
func (o *Overlay) at(x, y float64, held content.Held) (n, target *dom.Node) {
	p := o.s.page
	if p == nil {
		return nil, nil
	}
	left, top := o.corner()
	up := func(n *dom.Node) *dom.Node {
		for n != nil && n.Type == dom.TypeText {
			n = n.Up()
		}
		return n
	}
	target = up(p.NodeAt(x+left, y+top))
	n = target
	if held.Shift { // also what lets the mouse through
		n = up(p.AnyNodeAt(x+left, y+top))
	}
	if n != nil && o.mode != "searchForUAShadowDOM" {
		n = o.host(n)
	}
	if n != nil && n.ShadowHost != nil {
		n = n.ShadowHost
	}
	return n, target
}

func (o *Overlay) chosen(n *dom.Node, held content.Held) {
	modifiers := 0
	for i, on := range []bool{held.Alt, held.Ctrl, held.Meta, held.Shift} {
		if on {
			modifiers |= 1 << i
		}
	}
	o.s.Event("Overlay.inspectNodeRequested", obj{"backendNodeId": o.s.Nodes().Backend(n), "modifiers": modifiers})
}

// Inspect has the client show n, as when it was chosen with the mouse. A client that isn't
// ready yet is told once it is.
func (o *Overlay) Inspect(n *dom.Node) {
	for n != nil && n.Type != dom.TypeElement {
		n = n.Up()
	}
	if n != nil {
		n = o.host(n)
	}
	if n == nil {
		return
	}
	if !o.on {
		o.wants, o.asked = n, o.s.page
		return
	}
	o.chosen(n, content.Held{})
}

// takeOver has o do what a session with the tab was told to Inspect before there was one
// with its page p.
func (o *Overlay) takeOver(tab *Session, p *content.Page) {
	was := tab.overlay
	if was == nil || was == o || was.wants == nil {
		return
	}
	n := was.wants
	was.wants = nil
	if p != nil && was.asked == p {
		o.Inspect(n)
	}
}

// MouseMove tells o where the mouse is in the window, in the page's pixels. It reports
// whether the page is not to hear of it, as the others do.
func (o *Overlay) MouseMove(x, y float64, held content.Held) bool {
	switch {
	case o.tool == nil:
		return false
	case o.tool.choose:
		n, target := o.at(x, y, held)
		if n == nil || held.Alt && (held.Ctrl || held.Meta) {
			return true
		}
		other := n != o.hovered
		o.hovered, o.target, o.bare = n, nil, held.Ctrl || held.Meta
		if held.Shift && target != n {
			o.target = target
		}
		if other {
			if id := o.s.Nodes().Push(n); id != 0 {
				o.s.Event("Overlay.nodeHighlightRequested", obj{"nodeId": id})
			}
		}
		o.changed()
		return true
	case o.tool.forward && o.forward(func(p *content.Page) content.ClickResult {
		return content.ClickResult{Changed: p.MouseMove(x*o.scale, y*o.scale)}
	}):
		return true
	case o.tool.flees:
		o.pick()
	}
	return false
}

// MouseLeave tells o that the mouse is out of the window.
func (o *Overlay) MouseLeave() {
	if o.tool != nil && o.tool.choose && o.hovered != nil {
		o.hovered, o.target = nil, nil
		o.changed()
	}
}

// MouseDown tells o that a button of the mouse was pressed.
func (o *Overlay) MouseDown(x, y float64, held content.Held) bool {
	switch {
	case o.tool == nil:
		return false
	case o.tool.choose:
		n := o.hovered
		if n == nil {
			n, _ = o.at(x, y, held)
		}
		if n == nil {
			return false
		}
		o.swallow, o.hovered, o.target = true, nil, nil
		o.chosen(n, held)
		o.changed()
		return true
	case o.tool.forward:
		return o.forward(func(p *content.Page) content.ClickResult { return p.Press(x*o.scale, y*o.scale, nil) })
	}
	return false
}

// MouseUp tells o that a button of the mouse was let go.
func (o *Overlay) MouseUp(x, y float64) bool {
	if o.swallow {
		o.swallow = false
		return true
	}
	if o.tool != nil && o.tool.forward {
		return o.forward(func(p *content.Page) content.ClickResult { return p.Release(x*o.scale, y*o.scale, nil) })
	}
	return false
}

// Escape tells o that the key was pressed. The page hears of it all the same.
func (o *Overlay) Escape() {
	if o.on && o.tool != nil {
		o.s.Event("Overlay.inspectModeCanceled", obj{})
	}
}

// forward gives the overlay's page an event, and reports whether it took it.
func (o *Overlay) forward(fn func(*content.Page) content.ClickResult) bool {
	if o.draws == nil || o.draws.p == nil {
		return false
	}
	o.draws.taken = false
	res := fn(o.draws.p)
	if o.draws.p.ConsumeDOMChanged() || res.Changed {
		o.changed()
	}
	return o.tool != nil && (o.tool.page == "screenshot" || o.draws.taken)
}
