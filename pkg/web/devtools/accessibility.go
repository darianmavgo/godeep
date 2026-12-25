package devtools

import (
	"encoding/json"
	"math"
	"strconv"

	"godeep/pkg/web/content"
	"godeep/pkg/web/dom"
)

// Accessibility: the tree that screen readers are told of, for the pane beside Styles
// and the tree in Elements (Chromium's inspector_accessibility_agent.cc). The rules
// are package content's (axtree.go, axname.go). Left out: loadComplete and
// nodesUpdated, so the tree in Elements is as it was when it was asked for, and
// frames, which have objects but nothing in them.

func init() { Register("Accessibility", newAccessibility) }

type accessibility struct {
	s  *Session
	on bool
	// ids are those of what isn't a node of the page: Chromium numbers them down from
	// -1000000000.
	ids  map[axKey]int
	next int
}

type axKey struct {
	host int
	part string
	at   int
}

type axPick struct {
	NodeID        int
	BackendNodeID int
	ObjectID      string
}

func newAccessibility(s *Session) Part {
	a := &accessibility{s: s, ids: map[axKey]int{}, next: -1000000000}
	return Part{Commands: Commands{
		"enable":                func(*Call) (any, error) { a.on = true; return nil, nil },
		"disable":               func(*Call) (any, error) { a.on = false; return nil, nil },
		"getPartialAXTree":      a.partial,
		"getFullAXTree":         a.full,
		"getRootAXNode":         a.root,
		"getAXNodeAndAncestors": a.ancestors,
		"getChildAXNodes":       a.children,
		"queryAXTree":           a.query,
	}}
}

func (a *accessibility) id(o *content.AXNode) int {
	if o.Node != nil {
		return a.s.nodeID(o.Node)
	}
	key := axKey{a.s.nodeID(o.Host), o.Part, o.At}
	if a.ids[key] == 0 {
		a.next--
		a.ids[key] = a.next
	}
	return a.ids[key]
}

// find is the node that a command is about.
func (a *accessibility) find(pick axPick) (*dom.Node, error) {
	var n *dom.Node
	switch {
	case pick.NodeID != 0:
		n = a.s.nodeOf(pick.NodeID)
		if n == nil {
			return nil, &Error{Code: serverError, Message: "Could not find node with given id"}
		}
	case pick.BackendNodeID != 0:
		n = a.s.nodeOf(pick.BackendNodeID)
		if n == nil {
			return nil, &Error{Code: serverError, Message: "No node found for given backend id"}
		}
	default:
		return nil, &Error{Code: serverError, Message: "Either nodeId, backendNodeId or objectId must be specified"}
	}
	return n, nil
}

func (a *accessibility) enabled() error {
	if !a.on {
		return &Error{Code: serverError, Message: "Accessibility has not been enabled."}
	}
	return nil
}

func (a *accessibility) frame(id *string) error {
	if id != nil && *id != a.s.FrameID() {
		return invalid("Frame with the given frameId is not found.")
	}
	return nil
}

func (a *accessibility) root(c *Call) (any, error) {
	var in struct{ FrameID *string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if err := a.frame(in.FrameID); err != nil {
		return nil, err
	}
	if err := a.enabled(); err != nil {
		return nil, err
	}
	root, _ := c.Page.Accessibility()
	return fields{"node": a.say(root, false)}, nil
}

func (a *accessibility) full(c *Call) (any, error) {
	var in struct {
		Depth   *int
		FrameID *string
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if err := a.frame(in.FrameID); err != nil {
		return nil, err
	}
	root, _ := c.Page.Accessibility()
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
		if c.Ignored || c.Node == nil {
			l = append(l, a.under(c)...)
		}
	}
	return l
}

func (a *accessibility) partial(c *Call) (any, error) {
	var in struct {
		axPick
		FetchRelatives *bool
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := a.find(in.axPick)
	if err != nil {
		return nil, err
	}
	_, of := c.Page.Accessibility()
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
				id = strconv.Itoa(a.id(o))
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
	var in axPick
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := a.find(in)
	if err != nil {
		return nil, err
	}
	_, of := c.Page.Accessibility()
	o := of(n)
	if o == nil {
		return fields{"nodes": []fields{a.none(n)}}, nil
	}
	var l []fields
	for ; o != nil; o = o.Parent {
		l = append(l, a.say(o, false))
	}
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
	if err := a.frame(in.FrameID); err != nil {
		return nil, err
	}
	root, _ := c.Page.Accessibility()
	id, _ := strconv.Atoi(in.ID)
	var o *content.AXNode
	each(root, func(k *content.AXNode) {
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
	return fields{"nodes": l}, nil
}

func each(o *content.AXNode, f func(*content.AXNode)) {
	f(o)
	for _, c := range o.Children {
		each(c, f)
	}
}

func (a *accessibility) query(c *Call) (any, error) {
	var in struct {
		axPick
		AccessibleName *string
		Role           *string
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := a.find(in.axPick)
	if err != nil {
		return nil, err
	}
	if n.ShadowHost != nil {
		n = n.ShadowHost
	}
	_, of := c.Page.Accessibility()
	l := []fields{}
	if o := of(n); o != nil {
		each(o, func(k *content.AXNode) {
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

func value(typ string, v any) fields { return fields{"type": typ, "value": v} }

func roleOf(role string) (name, number fields) {
	s, own, n := content.AXRole(role)
	typ := "role"
	if own {
		typ = "internalRole"
	}
	return value(typ, s), value("internalRole", n)
}

// none says that a node has no object.
func (a *accessibility) none(n *dom.Node) fields {
	role, number := roleOf("None")
	return fields{"nodeId": "0", "ignored": true, "role": role, "chromeRole": number, "backendDOMNodeId": a.s.nodeID(n),
		"ignoredReasons": []fields{{"name": "notRendered", "value": value("boolean", true)}}}
}

func (a *accessibility) related(l []content.AXRelated) []fields {
	out := []fields{}
	for _, r := range l {
		if r.Node == nil || r.Node.Node == nil {
			continue
		}
		f := fields{"backendDOMNodeId": a.s.nodeID(r.Node.Node)}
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
	f := fields{"nodeId": strconv.Itoa(a.id(o)), "ignored": o.Ignored}
	kids := []string{}
	for _, c := range o.Children {
		kids = append(kids, strconv.Itoa(a.id(c)))
	}
	f["childIds"] = kids
	if o.Node != nil {
		f["backendDOMNodeId"] = a.s.nodeID(o.Node)
	}
	if o.Parent != nil {
		f["parentId"] = strconv.Itoa(a.id(o.Parent))
	} else {
		f["frameId"] = a.s.FrameID()
	}
	if o.Ignored {
		role := "None"
		if all {
			role = o.Role
			name, _, _ := o.Name()
			f["name"] = value("computedString", name)
		}
		f["role"], f["chromeRole"] = roleOf(role)
		why := []fields{}
		for _, r := range o.Reasons {
			v := value("boolean", true)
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
	name := value("computedString", text)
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
			v["value"] = value("computedString", *s.Text)
		}
		switch {
		case len(s.Nodes) == 0:
			if s.Said != nil {
				v["attributeValue"] = value("string", *s.Said)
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
		f["description"] = value("computedString", d)
	}
	if v, ranged, ok := o.Number(); ranged {
		if ok {
			f["value"] = value("number", number(v))
		}
	} else if v := o.Value(); v != "" {
		f["value"] = value("string", v)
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
