package devtools

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"time"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// Accessibility: the tree that screen readers are told of, for the pane beside Styles
// and the tree in Elements (Chromium's inspector_accessibility_agent.cc). The rules
// are package content's (axtree.go, axname.go). Frames have trees of their own.

func init() { Register("Accessibility", newAccessibility) }

type accessibility struct {
	s  *Session
	on bool
	// ids are those of what isn't a node of the page: Chromium numbers them down from
	// -1000000000.
	ids  map[axKey]int
	next int

	// See axlive.go.
	said          map[string]string // by the IDs, what the client knows of the objects that it follows
	told          *content.Page     // whose loadComplete has been sent
	pages         []*content.Page   // that are watched
	last          time.Time
	waits, inside bool
	stop          func()
}

type axKey struct {
	host int
	part string
	at   int
}

func newAccessibility(s *Session) Part {
	a := &accessibility{s: s, ids: map[axKey]int{}, next: -1000000000, said: map[string]string{}}
	return Part{Page: func(*content.Page) { a.loaded() }, Close: a.disable, Commands: Commands{
		"enable":                func(*Call) (any, error) { a.enable(); return nil, nil },
		"disable":               func(*Call) (any, error) { a.disable(); return nil, nil },
		"getPartialAXTree":      a.partial,
		"getFullAXTree":         a.full,
		"getRootAXNode":         a.root,
		"getAXNodeAndAncestors": a.ancestors,
		"getChildAXNodes":       a.children,
		"queryAXTree":           a.query,
	}}
}

func axID(id int) string { return strconv.Itoa(id) }

// inner is the node in Chromium's own shadow tree of a control that o is of, or nil.
func (a *accessibility) inner(o *content.AXNode) *dom.Node {
	if o.Part != "editor" && o.Part != "editor text" && o.Part != "label text" {
		return nil
	}
	root := a.s.Nodes().shadowOf(o.Host)
	if root == nil {
		return nil
	}
	var in *dom.Node
	root.Walk(func(n *dom.Node) {
		if in == nil && (o.Part == "label text" && n.Type == dom.TypeText || o.Part != "label text" && n.Tag == "div" && len(n.Attr) == 0) {
			in = n
		}
	})
	if in != nil && o.Part == "editor text" {
		if len(in.Children) == 0 || in.Children[0].Type != dom.TypeText {
			return nil
		}
		in = in.Children[0]
	}
	return in
}

func (a *accessibility) id(o *content.AXNode) int {
	if o.Node != nil {
		return a.s.Nodes().Backend(o.Node)
	}
	if n := a.inner(o); n != nil {
		return a.s.Nodes().Backend(n)
	}
	part := o.Part
	switch part {
	case "line": // of a node, or of a part
		part += " " + o.Parent.Part
	case "content", "lines": // of a details element that is open; else that is a slot
		part = "slot"
	}
	key := axKey{a.s.Nodes().Backend(o.Host), part, o.At}
	if a.ids[key] == 0 {
		a.next--
		a.ids[key] = a.next
	}
	return a.ids[key]
}

// find is the node that a command is about.
func (a *accessibility) find(r NodeRef) (*dom.Node, error) {
	n, err := a.s.Nodes().Find(r)
	if err == nil && n.Document() != nil && a.s.Nodes().Page(n) == nil {
		return nil, errors.New("Document is not active.")
	}
	return n, err
}

func (a *accessibility) enabled() error {
	if !a.on {
		return &Error{Code: serverError, Message: "Accessibility has not been enabled."}
	}
	return nil
}

// frame is the page in the frame with an id, or that of the tab.
func (a *accessibility) frame(c *Call, id *string) (*content.Page, error) {
	if id == nil {
		return c.Page, nil
	}
	p := a.s.pageOf(*id)
	if p == nil || p.Doc == nil {
		return nil, invalid("Frame with the given frameId is not found.")
	}
	return p, nil
}

// of is the tree of the page that n is in.
func (a *accessibility) of(c *Call, n *dom.Node) func(*dom.Node) *content.AXNode {
	p := a.s.Nodes().Page(n)
	if p == nil {
		p = c.Page
	}
	_, of := p.Accessibility()
	return of
}

func (a *accessibility) root(c *Call) (any, error) {
	var in struct{ FrameID *string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	p, err := a.frame(c, in.FrameID)
	if err != nil {
		return nil, err
	}
	if err := a.enabled(); err != nil {
		return nil, err
	}
	root, _ := p.Accessibility()
	f := a.say(root, false)
	a.asked(f)
	return fields{"node": f}, nil
}

func (a *accessibility) full(c *Call) (any, error) {
	var in struct {
		Depth   *int
		FrameID *string
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	p, err := a.frame(c, in.FrameID)
	if err != nil {
		return nil, err
	}
	root, _ := p.Accessibility()
	l := []fields{a.say(root, false)}
	type step struct {
		o     *content.AXNode
		depth int
	}
	for queue := []step{{root, 1}}; len(queue) > 0; queue = queue[1:] {
		at := queue[0]
		l = append(l, a.under(at.o)...)
		if in.Depth == nil || *in.Depth == -1 || at.depth < *in.Depth {
			for _, k := range heard(at.o) {
				queue = append(queue, step{k, at.depth + 1})
			}
		}
	}
	return fields{"nodes": l}, nil
}

// heard are the nearest objects in o that aren't ignored.
func heard(o *content.AXNode) (l []*content.AXNode) {
	for _, c := range o.Children {
		if c.Ignored {
			l = append(l, heard(c)...)
		} else {
			l = append(l, c)
		}
	}
	return l
}

// under says what is in o, and in those of it that are ignored.
func (a *accessibility) under(o *content.AXNode) (l []fields) {
	for _, c := range o.Children {
		l = append(l, a.say(c, false))
		if c.Ignored || c.Node == nil && c.Part != "popup" { // that has a node in Chromium
			l = append(l, a.under(c)...)
		}
	}
	return l
}

func (a *accessibility) partial(c *Call) (any, error) {
	var in struct {
		NodeRef
		FetchRelatives *bool
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := a.find(in.NodeRef)
	if err != nil {
		return nil, err
	}
	of := a.of(c, n)
	o := of(n)
	var l []fields
	if o != nil {
		l = append(l, a.say(o, false))
	} else {
		l = append(l, a.none(n))
	}
	if in.FetchRelatives != nil && !*in.FetchRelatives {
		return fields{"nodes": l}, nil
	}
	if o != nil && !o.Ignored {
		l = append(l, a.under(o)...)
	}
	var up *content.AXNode
	if o != nil {
		up = o.Parent
	} else {
		for p := n.Above(); p != nil && up == nil; p = p.Above() {
			up = of(p)
		}
	}
	for first := true; up != nil; up, first = up.Parent, false {
		f := a.say(up, false)
		if first && (o == nil || o.Ignored) {
			id := "0"
			if o != nil {
				id = axID(a.id(o))
			}
			f["childIds"] = append([]string{id}, f["childIds"].([]string)...)
		}
		l = append(l, f)
	}
	return fields{"nodes": l}, nil
}

func (a *accessibility) ancestors(c *Call) (any, error) {
	if err := a.enabled(); err != nil {
		return nil, err
	}
	var in NodeRef
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := a.find(in)
	if err != nil {
		return nil, err
	}
	o := a.of(c, n)(n)
	if o == nil {
		return fields{"nodes": []fields{a.none(n)}}, nil
	}
	var l []fields
	for ; o != nil; o = o.Parent {
		l = append(l, a.say(o, false))
	}
	a.asked(l...)
	return fields{"nodes": l}, nil
}

func (a *accessibility) children(c *Call) (any, error) {
	if err := a.enabled(); err != nil {
		return nil, err
	}
	var in struct {
		ID      string
		FrameID *string
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	p, err := a.frame(c, in.FrameID)
	if err != nil {
		return nil, err
	}
	root, _ := p.Accessibility()
	id, _ := strconv.Atoi(in.ID)
	var o *content.AXNode
	eachAX(root, func(k *content.AXNode) {
		if o == nil && a.id(k) == id {
			o = k
		}
	})
	if o == nil {
		return nil, invalid("Invalid ID")
	}
	l := a.under(o)
	if l == nil {
		l = []fields{}
	}
	a.asked(l...)
	return fields{"nodes": l}, nil
}

func eachAX(o *content.AXNode, f func(*content.AXNode)) {
	f(o)
	for _, c := range o.Children {
		eachAX(c, f)
	}
}

func (a *accessibility) query(c *Call) (any, error) {
	var in struct {
		NodeRef
		AccessibleName *string
		Role           *string
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := a.find(in.NodeRef)
	if err != nil {
		return nil, err
	}
	if n.ShadowHost != nil {
		n = n.ShadowHost
	}
	l := []fields{}
	if o := a.of(c, n)(n); o != nil {
		eachAX(o, func(k *content.AXNode) {
			if k.Part == "line" {
				return
			}
			if role, _, _ := content.AXRole(k.Role); in.Role != nil && *in.Role != role {
				return
			}
			if in.AccessibleName != nil {
				if name, _, _ := k.Name(); name != *in.AccessibleName {
					return
				}
			}
			l = append(l, a.say(k, true))
		})
	}
	return fields{"nodes": l}, nil
}

// ---- how they are told -----------------------------------------------------

func axGiven(typ string, v any) fields { return fields{"type": typ, "value": v} }

func roleOf(role string) (name, number fields) {
	s, own, n := content.AXRole(role)
	typ := "role"
	if own {
		typ = "internalRole"
	}
	return axGiven(typ, s), axGiven("internalRole", n)
}

// none says that a node has no object.
func (a *accessibility) none(n *dom.Node) fields {
	role, number := roleOf("None")
	return fields{"nodeId": "0", "ignored": true, "role": role, "chromeRole": number, "backendDOMNodeId": a.s.Nodes().Backend(n),
		"ignoredReasons": []fields{{"name": "notRendered", "value": axGiven("boolean", true)}}}
}

func (a *accessibility) related(l []content.AXRelated) []fields {
	out := []fields{}
	for _, r := range l {
		if r.Node == nil || r.Node.Node == nil {
			continue
		}
		f := fields{"backendDOMNodeId": a.s.Nodes().Backend(r.Node.Node)}
		if id := r.Node.Node.Get("id"); r.Node.Node.Type == dom.TypeElement && id != "" {
			f["idref"] = id
		}
		if r.Text != nil && r.Node.Node.Type == dom.TypeElement {
			f["text"] = *r.Text
		}
		out = append(out, f)
	}
	return out
}

// say is o as an AXNode of the protocol. all gives the role and the name of what is
// ignored too.
func (a *accessibility) say(o *content.AXNode, all bool) fields {
	f := fields{"nodeId": axID(a.id(o)), "ignored": o.Ignored}
	kids := []string{}
	for _, c := range o.Children {
		kids = append(kids, axID(a.id(c)))
	}
	f["childIds"] = kids
	if o.Node != nil {
		f["backendDOMNodeId"] = a.s.Nodes().Backend(o.Node)
	} else if n := a.inner(o); n != nil {
		f["backendDOMNodeId"] = a.s.Nodes().Backend(n)
	} else {
		for _, n := range a.s.Nodes().pseudos(o.Host) {
			if n.Tag == o.Part {
				f["backendDOMNodeId"] = a.s.Nodes().Backend(n)
			}
		}
	}
	if o.Parent != nil {
		f["parentId"] = axID(a.id(o.Parent))
	} else {
		f["frameId"] = a.s.Nodes().FrameIDOf(o.Node)
	}
	if o.Ignored {
		role := "None"
		if all {
			role = o.Role
			name, _, _ := o.Name()
			f["name"] = axGiven("computedString", name)
		}
		f["role"], f["chromeRole"] = roleOf(role)
		why := []fields{}
		for _, r := range o.Reasons {
			v := axGiven("boolean", true)
			if r.By != nil {
				v = fields{"type": "idref", "relatedNodes": a.related([]content.AXRelated{{Node: r.By}})}
			}
			why = append(why, fields{"name": r.Name, "value": v})
		}
		f["ignoredReasons"] = why
		return f
	}
	f["role"], f["chromeRole"] = roleOf(o.Role)
	props := []fields{}
	for _, s := range o.States() {
		v := fields{"type": s.Type}
		if s.Value != nil {
			v["value"] = s.Value
		}
		if s.Nodes != nil {
			v["relatedNodes"] = a.related(s.Nodes)
		}
		props = append(props, fields{"name": s.Name, "value": v})
	}
	text, from, sources := o.Name()
	name := axGiven("computedString", text)
	var said []fields
	for _, s := range sources {
		v := fields{"type": s.Type}
		if s.Attribute != "" {
			v["attribute"] = s.Attribute
		}
		if s.Native != "" {
			v["nativeSource"] = s.Native
		}
		if s.Text != nil {
			v["value"] = axGiven("computedString", *s.Text)
		}
		switch {
		case len(s.Nodes) == 0:
			if s.Said != nil {
				v["attributeValue"] = axGiven("string", *s.Said)
			}
		case s.Attribute != "":
			v["attributeValue"] = fields{"type": "idrefList", "value": *s.Said, "relatedNodes": a.related(s.Nodes)}
		default:
			v["nativeSourceValue"] = fields{"type": "nodeList", "relatedNodes": a.related(s.Nodes)}
		}
		if s.Superseded {
			v["superseded"] = true
		}
		if s.Invalid {
			v["invalid"] = true
		}
		said = append(said, v)
		if s.Text != nil && !s.Superseded && len(s.Nodes) > 0 {
			props = append(props, fields{"name": "labelledby", "value": fields{"type": "nodeList", "relatedNodes": a.related(s.Nodes)}})
		}
	}
	if said != nil {
		name["sources"] = said
	}
	f["name"], f["properties"] = name, props
	if d := o.Description(from); d != "" {
		f["description"] = axGiven("computedString", d)
	}
	if v, ranged, ok := o.Number(); ranged {
		if ok {
			f["value"] = axGiven("number", number(v))
		}
	} else if v := o.Value(); v != "" {
		f["value"] = axGiven("string", v)
	}
	return f
}

// number is v as a float of 32 bits says it.
func number(v float64) any {
	if v == math.Trunc(v) {
		return v
	}
	return json.Number(strconv.FormatFloat(float64(float32(v)), 'g', -1, 64))
}
