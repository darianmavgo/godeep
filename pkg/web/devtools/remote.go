package devtools

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/v8"
	"github.com/darianmavgo/gomium/web/v8/ignition"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// What the protocol tells of the values of scripts (V8's injected-script.cc and
// value-mirror.cc).

// RemoteObject is a value of a script. One that isn't plain data has an id, by which
// later commands name it.
type RemoteObject struct {
	Type           string          `json:"type"`
	Subtype        string          `json:"subtype,omitempty"`
	ClassName      string          `json:"className,omitempty"`
	Value          json.RawMessage `json:"value,omitempty"`
	Unserializable string          `json:"unserializableValue,omitempty"`
	Description    string          `json:"description,omitempty"`
	ObjectID       string          `json:"objectId,omitempty"`
	Preview        *preview        `json:"preview,omitempty"`
	Custom         *customPreview  `json:"customPreview,omitempty"`
	Deep           *deepValue      `json:"deepSerializedValue,omitempty"`
}

type preview struct {
	Type        string            `json:"type"`
	Subtype     string            `json:"subtype,omitempty"`
	Description string            `json:"description"`
	Overflow    bool              `json:"overflow"`
	Properties  []propertyPreview `json:"properties"`
	Entries     *[]entryPreview   `json:"entries,omitempty"`
}

type propertyPreview struct {
	Name         string   `json:"name"`
	Type         string   `json:"type"`
	Value        *string  `json:"value,omitempty"`
	ValuePreview *preview `json:"valuePreview,omitempty"`
	Subtype      string   `json:"subtype,omitempty"`
}

type entryPreview struct {
	Key   *preview `json:"key,omitempty"`
	Value *preview `json:"value"`
}

// world is where the scripts of a page run, for one session.
type world struct {
	id      int
	by      *scripts
	page    *content.Page
	in      *v8.Inspector
	objects map[int]object
	groups  map[string][]int
	next    *int                            // counts the objects of the session
	last    value.Value                     // what the console's last expression gave, $_
	api     value.Value                     // the functions of the console
	heard   func(*dom.Node) *content.AXNode // what the page is for a screen reader, see asked
	stop    func()
	on      *bool                           // whether Runtime is enabled
	bound   map[string]func(payload string) // nil: taken back

	// Of an isolated world: its name, the global object, and what its scripts define there.
	name   string
	global value.Value
	realm  *value.Intrinsics // of its scripts, nil in the page's own world
	own    *value.Object     // nil in the page's own world
}

type object struct {
	v     value.Value
	group string
}

// How a value is told.
type wrap struct {
	how  int
	deep *deepOptions
}

var (
	idOnly      = wrap{}
	withPreview = wrap{how: 1}
	byValue     = wrap{how: 2}
)

func wrapAs(byVal, previewed bool) wrap {
	switch {
	case byVal:
		return byValue
	case previewed:
		return withPreview
	}
	return idOnly
}

func newInspector(r *js.Runtime) *v8.Inspector {
	return &v8.Inspector{Isolate: r.V8(), Client: hostText, Named: named, Members: members}
}

// hostText is what blink says of its objects (thread_debugger_common_impl.cc).
func hostText(in *v8.Inspector, v value.Value) (subtype, text string) {
	if v.Kind() != value.KindObject {
		return "", ""
	}
	if n := js.NodeOf(v); n != nil {
		return "node", nodeText(n)
	}
	o := v.Obj()
	if o.IsError && in.ClassName(v) == "DOMException" {
		return "error", ""
	}
	class := in.ClassName(v)
	switch class {
	case "Attr":
		if s := in.HostField(v, "#name"); s.Kind() == value.KindString {
			return "node", s.Str()
		}
	case "NodeList", "RadioNodeList", "DOMTokenList", "HTMLCollection", "HTMLOptionsCollection", "HTMLFormControlsCollection", "HTMLAllCollection":
		return "array", ""
	case "Blob", "File":
		return "blob", "" // this only makes a plain object of it
	case "TrustedHTML", "TrustedScript", "TrustedScriptURL":
		if s := in.HostField(v, "#text"); s.Kind() == value.KindString { // not what a toString of the page says
			return "trustedtype", s.Str()
		}
	}
	return "", ""
}

func nodeText(n *dom.Node) string {
	switch name, doctype := js.NodeName(n); {
	case doctype:
		return "<!DOCTYPE " + name + ">"
	case strings.HasPrefix(name, "#"):
		return name
	default:
		s := n.Tag
		if id := n.Get("id"); id != "" {
			s += "#" + id
		}
		for _, c := range n.Classes() {
			s += "." + c
		}
		return s
	}
}

// text is s in JSON. Strings of a page have half a pair of surrogates in three bytes.
func text(s string) json.RawMessage {
	var out []byte
	from := 0
	for i := 0; i+2 < len(s); i++ {
		if s[i] != 0xed || s[i+1] < 0xa0 {
			continue
		}
		b, _ := json.Marshal(s[from:i])
		out = append(append(out, b[1:len(b)-1]...), fmt.Sprintf(`\u%04x`, 0xd000|int(s[i+1]&0x3f)<<6|int(s[i+2]&0x3f))...)
		i += 2
		from = i + 1
	}
	b, _ := json.Marshal(s[from:])
	if from == 0 {
		return b
	}
	return append(append([]byte{'"'}, out...), b[1:]...)
}

// oneByOne is s with a character for half a pair, where a client only shows it.
func oneByOne(s string) string {
	for i := 0; i+2 < len(s); i++ {
		if s[i] == 0xed && s[i+1] >= 0xa0 {
			s = s[:i] + "\ufffd" + s[i+3:]
		}
	}
	return s
}

// pageText is a string of a page.
type pageText string

func (t pageText) MarshalJSON() ([]byte, error) { return text(string(t)), nil }

func (t *pageText) UnmarshalJSON(b []byte) error {
	units, ok := unitsOf(b)
	if !ok {
		var s string
		return json.Unmarshal(b, &s) // which says what is wrong
	}
	var out []byte
	for i := 0; i < len(units); i++ {
		u := rune(units[i])
		if i+1 < len(units) && utf16.DecodeRune(u, rune(units[i+1])) != utf8.RuneError {
			u = utf16.DecodeRune(u, rune(units[i+1]))
			i++
		} else if utf16.IsSurrogate(u) {
			out = append(out, 0xed, byte(0x80|u>>6&0x3f), byte(0x80|u&0x3f))
			continue
		}
		out = utf8.AppendRune(out, u)
	}
	*t = pageText(out)
	return nil
}

func typeName(v value.Value) string {
	switch v.Kind() {
	case value.KindArray, value.KindObject:
		if v.IsCallable() {
			return "function"
		}
		return "object"
	}
	return v.Typeof()
}

// remote tells of v, which goes in the group.
func (w *world) remote(v value.Value, group string, as wrap) (r *RemoteObject, err error) {
	w.in.AsPage(func() { r, err = w.remoteIn(v, group, as, nil) })
	return r, err
}

// remoteIn is remote for v that is in what a formatter made, if in is set.
func (w *world) remoteIn(v value.Value, group string, as wrap, in *nested) (*RemoteObject, error) {
	if as.deep != nil {
		r, err := w.remoteIn(v, group, idOnly, in)
		if err != nil {
			return nil, err
		}
		r.Value, r.Unserializable = nil, ""
		r.Deep, err = w.deep(v, as.deep)
		return r, err
	}
	r := &RemoteObject{Type: typeName(v)}
	switch v.Kind() {
	case value.KindUndefined:
		return r, nil
	case value.KindNull:
		r.Subtype, r.Value = "null", json.RawMessage("null")
		return r, nil
	case value.KindBool:
		r.Value = json.RawMessage(v.ToString())
		return r, nil
	case value.KindString:
		r.Value = text(v.Str())
		return r, nil
	case value.KindNumber, value.KindSmi:
		r.Description = w.in.Text(w.in.Context(), v)
		if n := v.ToNumber(); math.IsNaN(n) || math.IsInf(n, 0) || n == 0 && math.Signbit(n) {
			r.Unserializable = r.Description
		} else {
			r.Value = json.RawMessage(r.Description)
			if !json.Valid(r.Value) {
				r.Value, _ = json.Marshal(n)
			}
		}
		return r, nil
	case value.KindBigInt:
		r.Unserializable, r.Description = v8.BigText(v), w.in.Text(w.in.Context(), v)
		return r, nil
	case value.KindSymbol:
		if as == byValue {
			return nil, errors.New("Object couldn't be returned by value")
		}
		r.Description, r.ObjectID = w.in.Text(w.in.Context(), v), w.bind(v, group)
		return r, nil
	}
	if as == byValue {
		b, err := w.json(v, 1000, &budget{10_000_000, 1<<29 - 24})
		if err != nil {
			return nil, err
		}
		r.Value = b
		return r, nil
	}
	r.ClassName = w.in.ClassName(v)
	if r.Type == "function" {
		if v.Kind() == value.KindFunction {
			r.Description = w.in.FunctionText(v.Fn())
		} else if r.Subtype, r.Description = w.in.Describe(w.in.Context(), v); r.Subtype == "array" {
			r.Type = "object" // document.all
			if as == withPreview {
				names, indices := 5, 100
				r.Preview = w.preview(v, r.Subtype, r.Description, false, false, &names, &indices)
			}
		} else {
			r.Subtype = ""
		}
	} else {
		r.Subtype, r.Description = w.in.Describe(w.in.Context(), v)
		if as == withPreview {
			names, indices := 5, 100
			r.Preview = w.preview(v, r.Subtype, r.Description, false, false, &names, &indices)
		}
	}
	r.ObjectID = w.bind(v, group)
	if w.by.formats && (as == withPreview || in != nil) {
		r.Custom = w.custom(v, group, in)
	}
	return r, nil
}

func (w *world) bind(v value.Value, group string) string {
	*w.next++
	n := *w.next
	w.objects[n] = object{v, group}
	if group != "" {
		w.groups[group] = append(w.groups[group], n)
	}
	return fmt.Sprintf("1.%d.%d", w.id, n)
}

func (w *world) release(group string) {
	if group == "console" {
		w.last = value.Undefined()
	}
	for _, n := range w.groups[group] {
		delete(w.objects, n)
	}
	delete(w.groups, group)
}

func cutID(id string) (world, n int, err error) {
	p := strings.Split(id, ".")
	if len(p) == 3 {
		world, _ = strconv.Atoi(p[1])
		n, _ = strconv.Atoi(p[2])
	}
	if world == 0 || n == 0 {
		return 0, 0, errors.New("Invalid remote object id")
	}
	return world, n, nil
}

// json is v by value, which may run its getters.
// budget is how many elements and properties, and characters, of a value are still told
// (V8's ProtocolValueBudget).
type budget struct{ values, characters int }

func (b *budget) take(values, characters int) error {
	if values > b.values || characters > b.characters {
		return errors.New("Object is too large to be returned by value")
	}
	b.values, b.characters = b.values-values, b.characters-characters
	return nil
}

func (w *world) json(v value.Value, deep int, left *budget) (json.RawMessage, error) {
	if deep <= 0 {
		return nil, errors.New("Object reference chain is too long")
	}
	ctx := w.in.Context()
	switch v.Kind() {
	case value.KindUndefined, value.KindNull:
		return json.RawMessage("null"), nil
	case value.KindBool:
		return json.RawMessage(v.ToString()), nil
	case value.KindNumber, value.KindSmi:
		n := v.ToNumber()
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return json.RawMessage("null"), nil
		}
		return json.Marshal(n)
	case value.KindString:
		if err := left.take(0, v.StrLen()); err != nil {
			return nil, err
		}
		return text(v.Str()), nil
	case value.KindArray:
		if v.Arr().Len() > 10_000_000 {
			return nil, errors.New("Array length exceeds maximum limit")
		}
		if err := left.take(v.Arr().Len(), 0); err != nil {
			return nil, err
		}
		b := []byte{'['}
		for i := range v.Arr().Len() {
			x, err := ignition.GetIdx(ctx, w.in.Isolate, v, i)
			if err != nil {
				return nil, &Error{Code: internalError, Message: "Internal error"}
			}
			e, err := w.json(x, deep-1, left)
			if err != nil {
				return nil, err
			}
			if i > 0 {
				b = append(b, ',')
			}
			b = append(b, e...)
		}
		return append(b, ']'), nil
	case value.KindObject, value.KindFunction:
		keys, err := ignition.OwnKeys(ctx, w.in.Isolate, v)
		if err != nil {
			return nil, &Error{Code: internalError, Message: "Internal error"}
		}
		if err := left.take(len(keys), 0); err != nil {
			return nil, err
		}
		b := []byte{'{'}
		named := isProxy(v) // no name in it is a real one (HasRealNamedProperty), nor in a dataset
		for _, k := range keys {
			if value.IsSymbolKey(k) || named && !isIndex(k) {
				continue
			}
			d, err := ignition.GetOwn(ctx, w.in.Isolate, v, k)
			if err == nil && (d == nil || !d.Enumerable) {
				continue
			}
			var x value.Value
			if err == nil {
				x, err = ignition.GetV(ctx, w.in.Isolate, v, k)
			}
			if err != nil {
				return nil, &Error{Code: internalError, Message: "Internal error"}
			}
			if x.Kind() == value.KindUndefined {
				continue
			}
			e, err := w.json(x, deep-1, left)
			if err != nil {
				return nil, err
			}
			if len(b) > 1 {
				b = append(b, ',')
			}
			b = append(append(append(b, text(k)...), ':'), e...)
		}
		return append(b, '}'), nil
	}
	return nil, errors.New("Object couldn't be returned by value")
}

func (w *world) propertyPreview(name string, v value.Value) propertyPreview {
	p := propertyPreview{Name: name, Type: typeName(v)}
	s := ""
	switch v.Kind() {
	case value.KindNull:
		p.Subtype, s = "null", "null"
	case value.KindString:
		s = oneByOne(v8.Short(v.Str(), true))
	case value.KindArray, value.KindObject, value.KindFunction:
		if p.Type == "function" {
			break
		}
		p.Subtype, s = w.in.Describe(w.in.Context(), v)
		s = v8.Short(s, p.Subtype == "regexp")
	case value.KindBigInt:
		s = v8.Short(w.in.Text(w.in.Context(), v), true)
	default:
		s = v8.Short(w.in.Text(w.in.Context(), v), false)
	}
	p.Value = &s
	return p
}

// entryPreview is the preview of a key or a value in a collection.
func (w *world) entryPreview(v value.Value, names, indices *int) *preview {
	p := &preview{Type: typeName(v), Properties: []propertyPreview{}}
	switch {
	case v.Kind() == value.KindNull:
		p.Subtype, p.Description = "null", "null"
	case p.Type == "function", !v.IsObject():
		p.Description = w.in.Text(w.in.Context(), v)
		if v.Kind() == value.KindString {
			p.Description = v8.Short(p.Description, true)
		}
	default:
		sub, s := w.in.Describe(w.in.Context(), v)
		return w.preview(v, sub, s, true, false, names, indices)
	}
	return p
}

// innerShown are the internal properties that previews have, by the kind of object.
var innerShown = map[string]bool{"[[PrimitiveValue]]": true, "[[PromiseState]]": true, "[[PromiseResult]]": true,
	"[[GeneratorState]]": true, "[[WeakRefTarget]]": true, "[[ModuleStatus]]": true}

func (w *world) preview(v value.Value, subtype, description string, forEntry, forTable bool, names, indices *int) *preview {
	p := &preview{Type: "object", Subtype: subtype, Description: description, Properties: []propertyPreview{}}
	ctx := w.in.Context()
	take := func(limit *int) bool {
		if *limit == 0 {
			p.Overflow = true
			return false
		}
		*limit--
		return true
	}
	for v.Kind() == value.KindObject && subtype == "proxy" {
		d := v.Obj().ProxyData()
		if d == nil || d.Host {
			break
		}
		v = d.Target
	}
	if !v.IsObject() {
		return p
	}
	for _, x := range w.in.Inside(ctx, v) {
		if innerShown[x.Name] {
			if !take(names) {
				break
			}
			p.Properties = append(p.Properties, w.propertyPreview(x.Name, x.Value))
		}
	}
	for _, x := range w.in.Private(v, false) {
		if !take(names) {
			break
		}
		if x.HasValue {
			p.Properties = append(p.Properties, w.propertyPreview(x.Name, x.Value))
		} else {
			p.Properties = append(p.Properties, propertyPreview{Name: x.Name, Type: "accessor"})
		}
	}
	hide, skip := "", 0
	if _, ok := w.in.ArrayLike(v); ok {
		hide = "length"
	} else if s, ok := stringOf(v); ok {
		hide, skip = "length", len(value.UTF16(s))+1
	} else if w.in.Client != nil {
		if sub, _ := w.in.Client(w.in, v); sub == "array" {
			hide = "length"
		}
	}
	// The list ends with the first element that is one too many, so there is no need to
	// have all of a large array.
	most, had := *indices+1, *p
	left, leftIndices, skips := *names, *indices, skip
	if skip > 0 {
		most = 0
	}
	all, _ := w.in.Properties(ctx, v, v8.PropertiesOf{Most: most})
again:
	elements := 0
	for i := range all {
		if all[i].Index {
			elements++
		}
		x := &all[i]
		if x.Err != nil || !x.HasValue && !x.Get.IsCallable() || !x.Own && !x.Synthetic || x.Name == "constructor" || x.Name == hide {
			continue
		}
		limit := names
		if x.Index {
			if skip > 0 {
				if skip--; skip > 0 {
					continue
				}
			}
			limit = indices
		}
		if !take(limit) {
			break
		}
		if !x.HasValue {
			p.Properties = append(p.Properties, propertyPreview{Name: x.Name, Type: "accessor"})
			continue
		}
		pp := w.propertyPreview(x.Name, x.Value)
		if forTable && x.Value.IsObject() && pp.Type == "object" {
			most, too := 1000, 1000
			sub, s := w.in.Describe(ctx, x.Value)
			pp.ValuePreview = w.preview(x.Value, sub, s, false, false, &most, &too)
		}
		p.Properties = append(p.Properties, pp)
	}
	if most > 0 && elements >= most && !p.Overflow { // some don't count, such as those with only a setter
		*p, *names, *indices, skip, most = had, left, leftIndices, skips, 0
		all, _ = w.in.Properties(ctx, v, v8.PropertiesOf{})
		goto again
	}
	l, more, _ := w.in.Entries(v, 5)
	p.Overflow = p.Overflow || more
	switch {
	case len(l) == 0:
	case forEntry:
		p.Overflow = true
	default:
		es := []entryPreview{}
		for _, e := range l {
			x := entryPreview{Value: w.entryPreview(e.Value, names, indices)}
			if e.HasKey {
				x.Key = w.entryPreview(e.Key, names, indices)
			}
			es = append(es, x)
		}
		p.Entries = &es
	}
	return p
}

// stringOf is the text in a String object.
func stringOf(v value.Value) (string, bool) {
	if v.Kind() == value.KindObject {
		if p, ok := v.Obj().Data.(*value.Value); ok && p.Kind() == value.KindString {
			return p.Str(), true
		}
	}
	return "", false
}

// table is what console.table is told with: previews of the rows, with only the
// columns if there are any.
func (w *world) table(v value.Value, columns []string) (*RemoteObject, error) {
	r, err := w.remote(v, "console", idOnly)
	if err != nil || r.Type != "object" {
		return r, err
	}
	names, indices := 1000, 1000
	r.Preview = w.preview(v, r.Subtype, r.Description, false, true, &names, &indices)
	if len(columns) == 0 {
		return r, nil
	}
	for _, row := range r.Preview.Properties {
		if row.ValuePreview == nil {
			continue
		}
		l := []propertyPreview{}
		seen := map[string]bool{}
		for _, c := range columns {
			for _, x := range row.ValuePreview.Properties {
				if x.Name == c && !seen[c] {
					seen[c] = true
					l = append(l, x)
				}
			}
		}
		row.ValuePreview.Properties = l
	}
	return r, nil
}

type callFrame struct {
	Function string `json:"functionName"`
	Script   string `json:"scriptId"`
	URL      string `json:"url"`
	Line     int    `json:"lineNumber"`
	Column   int    `json:"columnNumber"`
}

type callStack struct {
	Description string      `json:"description,omitempty"`
	Frames      []callFrame `json:"callFrames"`
	Parent      *callStack  `json:"parent,omitempty"`
	ParentID    *stackID    `json:"parentId,omitempty"`
}

type stackID struct {
	ID       string `json:"id"`
	Debugger string `json:"debuggerId,omitempty"`
}

// trace describes the functions l, which led has led to.
func trace(r *js.Runtime, l []v8.Frame, led *v8.Chain) *callStack {
	depth := 0
	if led != nil {
		if depth = r.V8().ChainDepth(); depth == 0 {
			led = nil
		}
	}
	if len(l) == 0 && led == nil {
		return nil
	}
	return chained(r, l, "", led, depth)
}

// ledBy describes c with depth more that led to it.
func ledBy(r *js.Runtime, c *v8.Chain, depth int) *callStack {
	return chained(r, c.Frames(), c.Description, c.Parent(), depth)
}

func chained(r *js.Runtime, l []v8.Frame, name string, led *v8.Chain, depth int) *callStack {
	if led != nil && len(l) == 0 && led.Away() == "" && name == led.Description {
		return ledBy(r, led, depth)
	}
	t := &callStack{Description: name, Frames: []callFrame{}}
	switch {
	case led == nil:
	case led.Away() != "":
		t.ParentID = &stackID{strconv.Itoa(led.ID()), led.Away()}
	case depth > 0:
		t.Parent = ledBy(r, led, depth-1)
	default:
		t.ParentID = &stackID{ID: strconv.Itoa(led.ID())}
	}
	for _, f := range l {
		of := r
		if f.Of != nil { // a function of another frame
			if o, ok := f.Of.Owner.(*js.Runtime); ok {
				of = o
			}
		}
		url := of.URLOf(f.Script)
		if strings.HasPrefix(url, "data:") { // StackFrame::buildInspectorObject
			url = ""
		}
		t.Frames = append(t.Frames, callFrame{f.Function, strconv.Itoa(f.Script.ID), url, f.Line, f.Column})
	}
	return t
}

type exceptionDetails struct {
	ID        int           `json:"exceptionId"`
	Text      string        `json:"text"`
	Line      int           `json:"lineNumber"`
	Column    int           `json:"columnNumber"`
	Script    string        `json:"scriptId,omitempty"`
	URL       string        `json:"url,omitempty"`
	Stack     *callStack    `json:"stackTrace,omitempty"`
	Exception *RemoteObject `json:"exception,omitempty"`
	World     int           `json:"executionContextId,omitempty"`

	Facts map[string]string `json:"exceptionMetaData,omitempty"`
}

// navigated is the answer to a script that a page has left behind (kTargetClosedMessage).
const navigated = "Inspected target navigated or closed"

// thrown tells of an exception as evaluate does: what was thrown, and its details.
func (w *world) thrown(err error, group string) (*RemoteObject, *exceptionDetails, error) {
	real, _ := w.in.Thrown(err)
	var je *ignition.JSException
	if !errors.As(real, &je) {
		w.in.Isolate.Ended()
		if h, _ := w.page.Tools.(*shared); h != nil && h.left.Load() {
			return nil, nil, errors.New(navigated)
		}
		return nil, nil, errors.New("Execution was terminated")
	}
	as := withPreview
	if je.Val.Kind() == value.KindObject && je.Val.Obj().IsError {
		as = idOnly
	}
	r, e := w.remote(je.Val, group, as)
	if e != nil {
		return nil, nil, e
	}
	d, e := w.details(err, je.Val, group)
	return r, d, e
}

// details are those of err, for which v was thrown (createExceptionDetails).
func (w *world) details(err error, v value.Value, group string) (*exceptionDetails, error) {
	src, line, col, frames, led := w.in.Fault(err)
	if src == nil {
		line, col = max(line, 0), max(col, 0)
	}
	d := &exceptionDetails{ID: w.page.Runtime.NextFault(), Text: "Uncaught", Line: line, Column: col}
	if *w.on { // else V8 doesn't keep them
		d.Stack = trace(w.page.Runtime, frames, led)
	}
	if src != nil {
		d.Script = strconv.Itoa(src.ID)
	}
	var e error
	d.Exception, e = w.exception(v, group)
	return d, e
}

func (w *world) exception(v value.Value, group string) (*RemoteObject, error) {
	if v.Kind() == value.KindObject && v.Obj().IsError {
		return w.remote(v, group, idOnly)
	}
	return w.remote(v, group, withPreview)
}

// refused answers for v, which the promise p was rejected with (ProtocolPromiseHandler).
// typed is whether the promise is that of a script that somebody typed.
func (w *world) refused(p, v value.Value, group string, as wrap, typed bool) (any, error) {
	o, err := w.remote(v, group, as)
	if err != nil {
		return nil, err
	}
	iso := w.in.Isolate
	if e := iso.MessageOf(p); e != nil {
		d, err := w.details(&ignition.JSException{Val: v, Code: e.Code, PC: e.PC, At: e.At, Stack: e.Stack}, v, group)
		return answer{o, d}, err
	}
	d := &exceptionDetails{ID: w.page.Runtime.NextFault(), Text: "Uncaught"}
	if !typed {
		d.Text = "Uncaught (in promise)"
	}
	var frames []v8.Frame
	led := iso.LedHere()
	if v.Kind() == value.KindObject && v.Obj().IsError {
		if !typed {
			t, err := w.remote(v, "", idOnly)
			if err != nil {
				return nil, err
			}
			s, _, _ := strings.Cut(t.Description, "\n    at ")
			d.Text += " " + s
		}
		if _, _, _, l, by := w.in.Fault(&ignition.JSException{Val: v}); len(l) > 0 {
			frames, led = l, by
		}
	}
	if *w.on {
		if d.Stack = trace(w.page.Runtime, frames, led); len(frames) > 0 { // V8 counts from 1 here
			d.Script, d.Line, d.Column = strconv.Itoa(frames[0].Script.ID), frames[0].Line+1, frames[0].Column+1
		}
	}
	d.Exception, err = w.exception(v, group)
	return answer{o, d}, err
}

// isIndex reports whether k is that of an element of an array.
func isIndex(k string) bool {
	n, err := strconv.ParseUint(k, 10, 32)
	return err == nil && n < 1<<32-1 && strconv.FormatUint(n, 10) == k
}
