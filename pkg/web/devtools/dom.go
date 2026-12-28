package devtools

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
)

// DOM is the tree that the Elements panel shows. What the client knows of it is in
// Nodes. It does as Blink's InspectorDOMAgent does, whose errors it has too.

func init() { Register("DOM", newTree) }

type tree struct {
	s *Session
	t *Nodes

	searches   map[string][]*dom.Node
	lastSearch int
	marked     []marked

	deaf func() // ends hearing of the ends of documents
	mu   sync.Mutex
	now  *content.Page // what the tab shows, while listening
	done *content.Page // one that was parsed before the tab has shown it
}

func newTree(s *Session) Part {
	d := &tree{s: s, t: s.Nodes()}
	return Part{
		Commands: Commands{
			"enable":                          d.enable,
			"disable":                         d.disable,
			"getDocument":                     d.document,
			"getFlattenedDocument":            d.flat,
			"requestChildNodes":               d.children,
			"describeNode":                    d.describe,
			"querySelector":                   d.query,
			"querySelectorAll":                d.queryAll,
			"getAttributes":                   d.attributes,
			"getOuterHTML":                    d.outerHTML,
			"collectClassNamesFromSubtree":    d.classes,
			"pushNodeByPathToFrontend":        d.pushPath,
			"pushNodesByBackendIdsToFrontend": d.pushBackend,
			"getFrameOwner":                   d.frameOwner,
			"requestNode":                     d.ofObject,
			"resolveNode":                     d.resolve,
			"getBoxModel":                     d.boxModel,
			"getContentQuads":                 d.contentQuads,
			"getNodeForLocation":              d.atPoint,
			"scrollIntoViewIfNeeded":          d.scrollTo,
			"focus":                           d.focus,
			"performSearch":                   d.search,
			"getSearchResults":                d.results,
			"discardSearchResults":            d.endSearch,
			"setAttributeValue":               d.edits(d.setAttribute),
			"setAttributesAsText":             d.edits(d.setAttributes),
			"removeAttribute":                 d.edits(d.removeAttribute),
			"removeNode":                      d.edits(d.removeNode),
			"setNodeName":                     d.edits(d.setName),
			"setNodeValue":                    d.edits(d.setValue),
			"setOuterHTML":                    d.edits(d.setHTML),
			"copyTo":                          d.edits(d.copyTo),
			"moveTo":                          d.edits(d.moveTo),
			"undo":                            d.edits(d.undo),
			"redo":                            d.edits(d.redo),
			"markUndoableState":               d.mark,
			"getTopLayerElements":             d.topLayer,
			"getContainerForNode":             d.containerOf,
			"getNodesForSubtreeByStyle":       d.byStyle,
			"getElementByRelation":            d.related,
			"setInspectedNode":                d.inspected,
			"setFileInputFiles":               d.putFiles,
			"forceShowPopover":                d.holdPopover,
			"setNodeStackTracesEnabled":       d.keepStacks,
			"getNodeStackTraces":              d.stackOf,

			"getQueryingDescendantsForContainer": d.querying,
			"getDetachedDomNodes":                d.detached,
			"getAnchorElement":                   d.anchor,
			"getRelayoutBoundary":                d.boundary,
			"getFileInfo":                        d.fileInfo,
			"setTextMarker":                      d.setMark,
			"clearTextMarkers":                   d.clearMarks,
			"getImplicitAnchorCandidates":        d.openersOf,
		},
		Page:  d.page,
		Close: func() { d.listen(false); d.t.letGo(); d.unmark(); d.t.unwatch() },
	}
}

func (d *tree) page(p *content.Page) {
	d.searches = nil
	d.t.past = history{}
	d.t.forget()
	// Not while there is no page: the frontend would ask for its document, and never again
	// after the error.
	d.mu.Lock()
	done := p != nil && d.done == p
	d.done, d.now = nil, p
	d.mu.Unlock()
	if d.t.on && p != nil {
		d.s.Event("DOM.documentUpdated", nil)
		if done {
			d.s.Event("DOM.documentUpdated", nil)
		}
	}
}

// listen has the client told once more of a document that has been parsed: it asks for the
// tree again then (DomContentLoadedEventFired of inspector_dom_agent.cc).
func (d *tree) listen(on bool) {
	if on == (d.deaf != nil) {
		return
	}
	if !on {
		d.deaf()
		d.deaf = nil
		return
	}
	d.mu.Lock()
	d.now, d.done = d.s.page, nil
	d.mu.Unlock()
	d.deaf = d.s.target.Watch().Listen(func(step any) {
		t, ok := step.(*content.FrameStep)
		if !ok || t.Event != content.Parsed {
			return
		}
		d.mu.Lock()
		shown := t.Of == d.now
		if !shown {
			d.done = t.Of
		}
		d.mu.Unlock()
		if !shown {
			return
		}
		d.searches = nil
		d.t.forget()
		d.s.Event("DOM.documentUpdated", nil)
	})
}

func (d *tree) enable(c *Call) (any, error) {
	var in struct {
		White string `json:"includeWhitespace"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if !d.t.on {
		d.t.on, d.t.white = true, in.White == "all"
		d.listen(true)
	}
	return nil, nil
}

var errOff = errors.New("DOM agent hasn't been enabled")

func (d *tree) disable(*Call) (any, error) {
	if !d.t.on {
		return nil, errOff
	}
	d.t.letGo()
	d.unmark()
	d.t.on, d.t.white = false, false
	d.listen(false)
	d.searches, d.t.past = nil, history{}
	d.t.unwatch()
	d.t.forget()
	return nil, nil
}

// depth is how a command says how many levels it wants.
type depth struct {
	Depth  *int `json:"depth"`
	Pierce bool `json:"pierce"`
}

func (d depth) or(usual int) int {
	switch {
	case d.Depth == nil:
		return usual
	case *d.Depth == -1:
		return whole
	}
	return *d.Depth
}

var errNoDocument = errors.New("Document is not available")

func (d *tree) document(c *Call) (any, error) {
	var in depth
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	d.listen(true)
	d.t.on = true
	if c.Page == nil {
		return nil, errNoDocument
	}
	d.t.forget()
	d.t.watch()
	return map[string]any{"root": d.t.build(c.Page.Doc, in.or(2), in.Pierce, d.t.doc, nil)}, nil
}

func (d *tree) flat(c *Call) (any, error) {
	var in depth
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if !d.t.on {
		return nil, errOff
	}
	if c.Page == nil {
		return nil, errNoDocument
	}
	d.t.forget()
	d.t.watch()
	l := []*node{}
	root := d.t.build(c.Page.Doc, in.or(whole), in.Pierce, d.t.doc, &l)
	return map[string]any{"nodes": append(l, root)}, nil
}

func (d *tree) children(c *Call) (any, error) {
	var in struct {
		ID int `json:"nodeId"`
		depth
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	levels := in.or(1)
	if levels <= 0 {
		return nil, errors.New("Please provide a positive integer as a depth or -1 for entire subtree")
	}
	if b := d.t.byID[in.ID]; b != nil {
		d.t.children(b, levels, in.Pierce)
	}
	return nil, nil
}

func (d *tree) describe(c *Call) (any, error) {
	var in struct {
		NodeRef
		depth
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := d.t.Find(in.NodeRef)
	if err != nil {
		return nil, err
	}
	return map[string]any{"node": d.t.build(n, in.or(0), in.Pierce, nil, nil)}, nil
}

// find is the elements below a node that a selector finds, or only the first.
func (d *tree) find(c *Call, first bool) (ids []int, err error) {
	var in struct {
		ID       int    `json:"nodeId"`
		Selector string `json:"selector"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n := d.t.Node(in.ID)
	switch {
	case n == nil:
		return nil, errNoNode
	case !holds(n):
		return nil, errors.New("Not a container node")
	}
	sels, err := css.ParseSelectors(in.Selector)
	if err != nil {
		return nil, errors.New("DOM Error while querying")
	}
	var scope *dom.Node
	if n.Type == dom.TypeElement {
		scope = n
	}
	var found []*dom.Node
	n.Walk(func(e *dom.Node) {
		if e != n && e.Type == dom.TypeElement && !(first && found != nil) && css.MatchAnyScope(sels, e, scope) {
			found = append(found, e)
		}
	})
	ids = []int{}
	for _, e := range found {
		ids = append(ids, d.t.Push(e))
	}
	return ids, nil
}

func (d *tree) query(c *Call) (any, error) {
	ids, err := d.find(c, true)
	if err != nil {
		return nil, err
	}
	return map[string]int{"nodeId": append(ids, 0)[0]}, nil
}

func (d *tree) queryAll(c *Call) (any, error) {
	ids, err := d.find(c, false)
	if err != nil {
		return nil, err
	}
	return map[string][]int{"nodeIds": ids}, nil
}

// one is the parameters of a command for a node that the client knows.
type one struct {
	ID int `json:"nodeId"`
}

func (d *tree) attributes(c *Call) (any, error) {
	var in one
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := d.t.Element(in.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"attributes": attributes(n)}, nil
}

func (d *tree) outerHTML(c *Call) (any, error) {
	var in struct {
		NodeRef
		Shadows bool `json:"includeShadowDOM"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := d.t.Find(in.NodeRef)
	if err != nil {
		return nil, err
	}
	if n.IsXML() {
		return map[string]string{"outerHTML": n.XML()}, nil
	}
	if in.Shadows {
		return map[string]string{"outerHTML": n.ShadowHTML()}, nil
	}
	return map[string]string{"outerHTML": n.OuterHTML()}, nil
}

func (d *tree) classes(c *Call) (any, error) {
	var in one
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n := d.t.Node(in.ID)
	if n == nil || !holds(n) {
		return nil, errors.New("No suitable node with given id found")
	}
	names := map[string]bool{}
	var walk func(n *dom.Node)
	walk = func(n *dom.Node) {
		if n.Type == dom.TypeElement {
			for _, w := range strings.Fields(n.Get("class")) {
				names[w] = true
			}
		}
		if n.ShadowRoot != nil {
			walk(n.ShadowRoot)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(n)
	l := slices.Sorted(maps.Keys(names))
	return map[string]any{"classNames": slices.AppendSeq([]string{}, slices.Values(l))}, nil
}

// ofPath finds a node by a path such as "1,HTML,2,BODY,1,DIV": the place in its
// parent and its name. In place of a number, "a" is a shadow root and "d" the
// document of a frame.
func (d *tree) ofPath(path string) *dom.Node {
	words := strings.FieldsFunc(path, func(r rune) bool { return r == ',' })
	if d.s.page == nil || len(words) == 0 {
		return nil
	}
	n := d.s.page.Doc
	for i := 0; i+1 < len(words); i += 2 {
		var c *dom.Node
		if at, err := strconv.Atoi(words[i]); err == nil {
			if in := d.t.inner(n); at >= 0 && at < len(in) {
				c = in[at]
			}
		} else if words[i] == "d" {
			c = d.t.frameDoc(n)
		} else if root := d.t.shadowOf(n); root != nil && (words[i] == "u" || words[i] == "a" && shadowType(root) != uaMode) {
			c = root
		}
		if c == nil || c.NodeName() != words[i+1] {
			return nil
		}
		n = c
	}
	return n
}

func (d *tree) pushPath(c *Call) (any, error) {
	var in struct {
		Path string `json:"path"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if !d.t.on {
		return nil, errors.New("DOM agent is not enabled")
	}
	n := d.ofPath(in.Path)
	if n == nil {
		return nil, errors.New("No node with given path found")
	}
	return map[string]int{"nodeId": d.t.Push(n)}, nil
}

func (d *tree) pushBackend(c *Call) (any, error) {
	var in struct {
		IDs []int `json:"backendNodeIds"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if c.Page == nil || d.t.Known(c.Page.Doc) == 0 {
		return nil, errors.New("Document needs to be requested first")
	}
	ids := make([]int, len(in.IDs))
	for i, id := range in.IDs {
		if n := d.t.OfBackend(id); n != nil && d.t.Page(n) != nil {
			ids[i] = d.t.Push(n)
		}
	}
	return map[string][]int{"nodeIds": ids}, nil
}

func (d *tree) frameOwner(c *Call) (any, error) {
	var in struct {
		Frame string `json:"frameId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.Frame == d.s.FrameID() {
		return nil, errors.New("Frame with the given id does not belong to the target.")
	}
	if at := frameAt(c.Page, in.Frame); at != nil {
		out := map[string]int{"backendNodeId": d.t.Backend(at)}
		if c.Page != nil && d.t.on && d.t.Known(c.Page.Doc) != 0 {
			out["nodeId"] = d.t.Push(at)
		}
		return out, nil
	}
	return nil, errors.New("Frame with the given id was not found.")
}

func (d *tree) ofObject(c *Call) (any, error) {
	var in struct {
		Object string `json:"objectId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := d.t.Find(NodeRef{ObjectID: &in.Object})
	if err != nil {
		return nil, err
	}
	return map[string]int{"nodeId": d.t.Push(n)}, nil
}
