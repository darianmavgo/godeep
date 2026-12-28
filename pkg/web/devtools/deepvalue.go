package devtools

import (
	"encoding/json"
	"errors"
	"math"
	"slices"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/v8"
	"github.com/darianmavgo/gomium/web/v8/ignition"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// deepOptions are Runtime.SerializationOptions.
type deepOptions struct {
	Serialization string         `json:"serialization"`
	Depth         *int           `json:"maxDepth"`
	More          map[string]any `json:"additionalParameters"`
}

// wrapFor is wrapAs, unless o says how (getWrapOptions).
func wrapFor(o *deepOptions, byVal, previewed bool) (wrap, error) {
	if o == nil {
		return wrapAs(byVal, previewed), nil
	}
	switch o.Serialization {
	case "json":
		return byValue, nil
	case "idOnly":
		return idOnly, nil
	case "deep":
		for _, x := range o.More {
			n, number := x.(float64)
			if _, ok := x.(string); !ok && !(number && n == math.Trunc(n)) {
				return idOnly, &Error{Code: invalidParams, Message: "Values of serializationOptions.additionalParameters can be only of type string or integer."}
			}
		}
		return wrap{deep: o}, nil
	}
	return idOnly, &Error{Code: invalidParams, Message: "Unknown serializationOptions.serialization value " + o.Serialization}
}

// deepValue is Runtime.DeepSerializedValue.
type deepValue struct {
	Type  string `json:"type"`
	Value any    `json:"value,omitempty"`
	Ref   int    `json:"weakLocalObjectReference,omitempty"`
}

// ownKinds are the subtypes with a serialization of V8's own.
var ownKinds = []string{"regexp", "date", "map", "set", "weakmap", "weakset", "error", "proxy", "promise", "typedarray", "arraybuffer", "generator"}

var errDeep = errors.New("exception during deep serialization")

// deepener makes the deepValue of a value (V8DeepSerializer).
type deepener struct {
	w         *world
	more      map[string]any
	left      budget
	known     map[any]*deepValue
	refs      int
	nodeDepth int
	shadows   string
}

func (w *world) deep(v value.Value, o *deepOptions) (*deepValue, error) {
	d := &deepener{w: w, more: o.More, left: budget{10_000_000, 1<<29 - 24}, known: map[any]*deepValue{}}
	depth := math.MaxInt32
	if o.Depth != nil {
		depth = *o.Depth
	}
	return d.of(v, depth)
}

func (d *deepener) of(v value.Value, depth int) (*deepValue, error) {
	switch v.Kind() {
	case value.KindUndefined:
		return &deepValue{Type: "undefined"}, nil
	case value.KindNull:
		return &deepValue{Type: "null"}, nil
	case value.KindBool:
		return &deepValue{Type: "boolean", Value: json.RawMessage(v.ToString())}, nil
	case value.KindString:
		if err := d.left.take(0, v.StrLen()); err != nil {
			return nil, err
		}
		return &deepValue{Type: "string", Value: v.Str()}, nil
	case value.KindNumber, value.KindSmi:
		n := v.ToNumber()
		if math.IsNaN(n) || math.IsInf(n, 0) || n == 0 && math.Signbit(n) {
			return &deepValue{Type: "number", Value: d.w.in.Text(d.w.in.Context(), v)}, nil
		}
		return &deepValue{Type: "number", Value: n}, nil
	case value.KindBigInt:
		s := v.ToString()
		if err := d.left.take(0, len(s)); err != nil {
			return nil, err
		}
		return &deepValue{Type: "bigint", Value: s}, nil
	}
	var id any
	switch v.Kind() {
	case value.KindSymbol:
		id = v.Sym()
	case value.KindArray:
		id = v.Arr()
	case value.KindFunction:
		id = v.Fn()
	default:
		id = v.Obj()
	}
	if was := d.known[id]; was != nil {
		if was.Ref == 0 {
			d.refs++
			was.Ref = d.refs
		}
		return &deepValue{Type: was.Type, Ref: was.Ref}, nil
	}
	out := &deepValue{Type: "symbol"}
	d.known[id] = out
	if v.Kind() == value.KindSymbol {
		return out, nil
	}
	depth = min(depth, 1000)
	if done, err := d.ofHost(v, depth, out); done || err != nil {
		return out, err
	}
	return out, d.object(v, depth, out)
}

func (d *deepener) object(v value.Value, depth int, out *deepValue) (err error) {
	ctx, iso := d.w.in.Context(), d.w.in.Isolate
	list := func(n int, at func(i int) (value.Value, error)) error {
		if err := d.left.take(n, 0); err != nil {
			return err
		}
		l := make([]*deepValue, 0, min(n, 1024))
		for i := range n {
			x, err := at(i)
			if err != nil {
				return errDeep
			}
			e, err := d.of(x, depth-1)
			if err != nil {
				return err
			}
			l = append(l, e)
		}
		out.Value = l
		return nil
	}
	if v.Kind() == value.KindArray {
		if out.Type = "array"; depth <= 0 {
			return nil
		}
		if n := v.Arr().Len(); n <= 10_000_000 {
			return list(n, func(i int) (value.Value, error) { return ignition.GetIdx(ctx, iso, v, i) })
		}
		return errors.New("Array length exceeds maximum limit for deep serialization")
	}
	kind, _ := d.w.in.Describe(ctx, v)
	switch kind {
	case "regexp":
		r := v.Obj().Data.(*value.JSRegExp)
		if err := d.left.take(0, len(r.Pattern)); err != nil {
			return err
		}
		x := map[string]string{"pattern": r.Pattern}
		if f := v8.FlagsInOrder(r.Flags); f != "" {
			x["flags"] = f
		}
		out.Type, out.Value = kind, x
		return nil
	case "date":
		if out.Type = kind; math.IsNaN(v.Obj().Data.(*value.JSDate).Ms) {
			out.Value = "Invalid Date"
			return nil
		}
		out.Value = v8.ISOString(v)
		return nil
	case "map", "set":
		if out.Type = kind; depth <= 0 {
			return nil
		}
		entries, _, _ := d.w.in.Entries(v, 0)
		if kind == "set" {
			return list(len(entries), func(i int) (value.Value, error) { return entries[i].Value, nil })
		}
		if err := d.left.take(2*len(entries), 0); err != nil {
			return err
		}
		l := make([][2]any, 0, len(entries))
		for _, e := range entries {
			pair, err := d.pair(e.Key, e.Value, depth)
			if err != nil {
				return err
			}
			l = append(l, pair)
		}
		out.Value = l
		return nil
	}
	if slices.Contains(ownKinds[4:], kind) {
		out.Type = kind
		return nil
	}
	if v.IsCallable() {
		out.Type = "function"
		return nil
	}
	if out.Type = "object"; depth <= 0 {
		return nil
	}
	keys, err := ignition.OwnKeys(ctx, iso, v)
	if err != nil {
		return errDeep
	}
	l := make([][2]any, 0, len(keys))
	for _, k := range keys {
		if value.IsSymbolKey(k) {
			continue
		}
		p, err := ignition.GetOwn(ctx, iso, v, k)
		if err != nil {
			return errDeep
		} else if p == nil || !p.Enumerable {
			continue
		}
		if err := d.left.take(1, 0); err != nil {
			return err
		}
		x, err := ignition.GetV(ctx, iso, v, k)
		if err != nil {
			return errDeep
		}
		pair, err := d.pair(value.FromString(k), x, depth)
		if err != nil {
			return err
		}
		l = append(l, pair)
	}
	out.Value = l
	return nil
}

// pair is an entry of a map, or a property. A key that is a string is only that.
func (d *deepener) pair(k, v value.Value, depth int) (out [2]any, err error) {
	if k.Kind() == value.KindString {
		if err := d.left.take(0, k.StrLen()); err != nil {
			return out, err
		}
		out[0] = k.Str()
	} else if out[0], err = d.of(k, depth-1); err != nil {
		return out, err
	}
	out[1], err = d.of(v, depth-1)
	return out, err
}

// ofHost is ThreadDebuggerCommonImpl::deepSerialize; done is false for what is V8's own.
func (d *deepener) ofHost(v value.Value, depth int, out *deepValue) (done bool, err error) {
	d.nodeDepth, d.shadows = 0, "none"
	switch s := d.more["includeShadowTree"].(type) {
	case nil:
	case string:
		if d.shadows = s; s != "none" && s != "open" && s != "all" {
			return false, errors.New("Unknown value includeShadowTree:" + s)
		}
	default:
		return false, errors.New("Parameter includeShadowTree should be of type string.")
	}
	switch n := d.more["maxNodeDepth"].(type) {
	case nil:
	case float64:
		d.nodeDepth = int(n)
	default:
		return false, errors.New("Parameter maxNodeDepth should be of type int.")
	}
	if v.Kind() != value.KindObject {
		return false, nil
	}
	in := d.w.in
	if n := js.NodeOf(v); n != nil {
		out.Type, out.Value = "node", d.node(n, d.nodeDepth)
		return true, nil
	}
	if p := v.Obj().ProxyData(); p != nil && !p.Host {
		return false, nil
	}
	get := func(k string) value.Value {
		x, err := ignition.GetV(in.Context(), in.Isolate, v, k)
		if err != nil {
			return value.Undefined()
		}
		return x
	}
	class := in.Interface(in.Context(), v)
	if kind, _ := in.Describe(in.Context(), v); class == "" || class != "DOMException" && slices.Contains(ownKinds, kind) {
		return false, nil
	}
	switch class {
	case "Attr":
		if in.HostField(v, "#name").Kind() != value.KindString {
			return false, nil
		}
		x := map[string]any{"nodeType": 2, "nodeValue": get("value").ToString(), "childNodeCount": 0, "localName": get("localName").ToString(), "namespaceURI": nil,
			"loaderId":      d.w.by.s.LoaderID(),
			"backendNodeId": d.w.by.s.Nodes().Backend(&dom.Node{}), // DOM knows of no attributes, so it finds nothing
		}
		if ns := get("namespaceURI"); ns.Kind() == value.KindString {
			x["namespaceURI"] = ns.Str()
		}
		out.Type, out.Value = "node", x
		return true, nil
	case "NodeList", "RadioNodeList", "HTMLCollection", "HTMLOptionsCollection", "HTMLFormControlsCollection":
		if out.Type = "htmlcollection"; class == "NodeList" || class == "RadioNodeList" {
			out.Type = "nodelist"
		}
		if depth <= 0 {
			return true, nil
		}
		l := []any{}
		for i := range int(get("length").ToNumber()) {
			x, err := ignition.GetIdx(in.Context(), in.Isolate, v, i)
			if err != nil {
				return true, errDeep
			}
			if n := js.NodeOf(x); n != nil {
				l = append(l, map[string]any{"type": "node", "value": d.node(n, d.nodeDepth)})
			}
		}
		out.Value = l
		return true, nil
	case "Window":
		if n := js.NodeOf(get("document")); n != nil {
			out.Type, out.Value = "window", map[string]any{"context": d.w.by.s.Nodes().FrameIDOf(n)}
			return true, nil
		}
	}
	out.Type = "platformobject"
	return true, nil
}

var namespaces = map[string]string{"": "http://www.w3.org/1999/xhtml", "svg": "http://www.w3.org/2000/svg", "math": "http://www.w3.org/1998/Math/MathML"}

// node is SerializeNodeToV8Object, with depth levels of children.
func (d *deepener) node(n *dom.Node, depth int) map[string]any {
	t := d.w.by.s.Nodes()
	x := map[string]any{"nodeType": nodeType(n), "childNodeCount": len(n.Children), "backendNodeId": t.Backend(n), "loaderId": d.w.by.s.LoaderID()}
	kids := depth > 0
	switch n.Type {
	case dom.TypeText, dom.TypeComment:
		x["nodeValue"] = n.Text
	case dom.TypeElement:
		x["localName"], x["shadowRoot"], x["namespaceURI"] = n.Tag, nil, n.NS
		if ns, ok := namespaces[n.NS]; ok {
			x["namespaceURI"] = ns
		}
		if id := t.FrameIn(n); id != "" && (n.Tag == "iframe" || n.Tag == "frame") {
			x["frameId"] = id
		}
		if root := t.shadowOf(n); root != nil {
			x["shadowRoot"] = map[string]any{"type": "node", "value": d.node(root, depth)}
		}
		attrs := map[string]string{}
		for l := attributes(n); len(l) > 0; l = l[2:] {
			attrs[l[0]] = l[1]
		}
		x["attributes"] = attrs
	case dom.TypeFragment:
		if n.ShadowHost == nil {
			break
		}
		mode := shadowType(n)
		if mode != "open" {
			mode = "closed"
		}
		x["mode"] = mode
		kids = kids && (d.shadows == "all" || d.shadows == "open" && mode == "open")
	}
	if kids {
		l := []any{}
		for _, c := range n.Children {
			l = append(l, map[string]any{"type": "node", "value": d.node(c, depth-1)})
		}
		x["children"] = l
	}
	return x
}
