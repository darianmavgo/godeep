package devtools

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/forms"
	"github.com/darianmavgo/gomium/web/layout"
)

// The insides of the browser's own controls ("Show user agent shadow DOM"). The page
// has none: layout draws a control as a whole. What the client is told of are nodes
// made here, as Chromium's html_*_element.cc and *_input_type.cc make theirs.

const uaMode = "user-agent"

// shadowOf is the shadow tree of n: its own, or else the inside of the control that it is.
func (t *Nodes) shadowOf(n *dom.Node) *dom.Node {
	if n.ShadowRoot != nil || n.Type != dom.TypeElement || n.NS != "" {
		return n.ShadowRoot
	}
	kids, has := inside(n)
	if n.Tag == "video" || n.Tag == "audio" {
		p := t.Page(n)
		if p == nil {
			return t.insides[n]
		}
		kids, has = t.insideMedia(n, p), true
	}
	root := t.insides[n]
	switch {
	case root == nil && !has:
		return nil
	case root == nil:
		root = &dom.Node{Type: dom.TypeFragment, Attr: map[string]string{"mode": uaMode}, ShadowHost: n, Owner: n.Owner}
		t.insides[n] = root
	}
	root.Owner = n.Owner
	kind := forms.Type(n)
	if n.Tag == "select" {
		kind = map[bool]string{true: "menu", false: "list"}[layout.IsMenu(n)]
	}
	if root.Attr["kind"] != kind { // another kind is made anew
		root.Attr["kind"], root.Children = kind, nil
	}
	become(root, kids)
	return root
}

// become gives n those children. The ones it has stay the same nodes where they fit.
func become(n *dom.Node, kids []*dom.Node) {
	old := n.Children
	n.Children = make([]*dom.Node, 0, len(kids))
	for _, k := range kids {
		for i, o := range old {
			if o.Type != k.Type || o.Tag != k.Tag || o.Get("id") != k.Get("id") || !strings.HasPrefix(k.Get("pseudo"), "-webkit-meter") && o.Get("pseudo") != k.Get("pseudo") {
				continue
			}
			old = old[i+1:]
			o.Text = k.Text
			if k.Get("id") == "details-content" && !strings.HasPrefix(k.Get("style"), "display") && strings.HasPrefix(o.Get("style"), "display") {
				k.SetAttr("style", "display: block; content-visibility: hidden;") // it was open before
			}
			if !maps.Equal(o.Attr, k.Attr) {
				for _, name := range o.AttrNames() {
					if !k.HasAttr(name) {
						o.RemoveAttr(name)
					}
				}
				for _, name := range k.AttrNames() {
					o.SetAttr(name, k.Get(name))
				}
			}
			become(o, k.Children)
			if k.ShadowRoot != nil {
				if o.ShadowRoot == nil {
					rooted(o)
				}
				o.ShadowRoot.Owner = n.Owner
				become(o.ShadowRoot, k.ShadowRoot.Children)
			}
			k = o
			break
		}
		k.Parent = n
		setOwner(k, n.Owner)
		n.Children = append(n.Children, k)
	}
}

func setOwner(n, doc *dom.Node) {
	n.Owner = doc
	for _, c := range n.Children {
		setOwner(c, doc)
	}
	if n.ShadowRoot != nil {
		setOwner(n.ShadowRoot, doc)
	}
}

// inUA is the control whose inside n is in, or nil.
func inUA(n *dom.Node) *dom.Node {
	if root := n.Root(); root != nil && root.ShadowHost != nil && root.Attr["mode"] == uaMode {
		return root.ShadowHost
	}
	return nil
}

// slotOf is the slot that n is shown in.
func (t *Nodes) slotOf(n *dom.Node) *dom.Node {
	if n.Parent == nil || n.Parent.ShadowRoot != nil || n.Type != dom.TypeElement && n.Type != dom.TypeText {
		return n.AssignedSlot()
	}
	root := t.shadowOf(n.Parent)
	if root == nil {
		return nil
	}
	want := ""
	switch n.Parent.Tag {
	case "details":
		if want = "details-content"; firstOf(n.Parent, "summary") == n {
			want = "details-summary"
		}
	case "select":
		if want = "select-options"; len(root.Children) > 2 && firstOf(n.Parent, "button") == n {
			want = "-internal-select-button-slot"
		}
	}
	var slot *dom.Node
	root.Walk(func(s *dom.Node) {
		if slot == nil && s.Tag == "slot" && (want == "" || s.Get("id") == want || s.Get("pseudo") == want) {
			slot = s
		}
	})
	return slot
}

// inSlot is what the slot shows.
func (t *Nodes) inSlot(slot *dom.Node) []*dom.Node {
	host := inUA(slot)
	if host == nil {
		return slot.AssignedNodes()
	}
	var l []*dom.Node
	for _, c := range host.Children {
		if t.slotOf(c) == slot {
			l = append(l, c)
		}
	}
	return l
}

func firstOf(n *dom.Node, tag string) *dom.Node {
	for _, c := range n.Children {
		if c.Type == dom.TypeElement && c.Tag == tag && c.NS == "" {
			return c
		}
	}
	return nil
}

// part makes an element. attrs are names and values, "" for none of that name.
func part(tag string, attrs []string, kids ...*dom.Node) *dom.Node {
	n := &dom.Node{Type: dom.TypeElement, Tag: tag}
	for i := 0; i+1 < len(attrs); i += 2 {
		n.SetAttr(attrs[i], attrs[i+1])
	}
	for _, k := range kids {
		if k != nil {
			k.Parent = n
			n.Children = append(n.Children, k)
		}
	}
	return n
}

func words(s string) *dom.Node {
	if s == "" {
		return nil
	}
	return &dom.Node{Type: dom.TypeText, Text: s}
}

type nv = []string

const plainBidi = "unicode-bidi: normal;"

// inside is what the control n is made of, and whether it has an inside at all.
func inside(n *dom.Node) ([]*dom.Node, bool) {
	one := func(l ...*dom.Node) ([]*dom.Node, bool) {
		kids := l[:0]
		for _, k := range l {
			if k != nil {
				kids = append(kids, k)
			}
		}
		return kids, true
	}
	if n.IsPicture() && n.State&dom.Broken != 0 {
		alt := n.Get("alt")
		return one(part("span", nv{"id", "alttext-container"},
			part("img", nv{"id", "alttext-image", "width", "16", "height", "16", "align", "left", "style", "margin: 0px;"}),
			part("span", nv{"id", "alttext"}, words(alt))))
	}
	switch n.Tag {
	case "input":
		return insideInput(n)
	case "textarea":
		return one(placeholder(n, n.AreaText()), part("div", nil, areaLines(n.AreaText())...))
	case "select":
		preview := part("div", nv{"pseudo", "-internal-select-autofill-preview", "popover", "manual"},
			part("div", nv{"pseudo", "-internal-select-autofill-preview-text"}))
		options := part("slot", nv{"id", "select-options"})
		if !layout.IsMenu(n) {
			return one(options, preview)
		}
		said := ""
		if o := n.ChosenOption(); o != nil {
			said = layout.OptionLabel(o)
		}
		return one(part("div", nv{"aria-hidden", "true", "pseudo", "-internal-select-inner-element"}, words(said)),
			part("slot", nv{"pseudo", "-internal-select-button-slot"}),
			part("div", nv{"pseudo", "picker(select)", "popover", "auto"}, options), preview)
	case "option":
		return one(part("span", nv{"pseudo", "-internal-option-label-container", "aria-hidden", "true"}, words(layout.OptionLabel(n))),
			part("slot", nv{"pseudo", "-internal-option-slot"}))
	case "optgroup":
		label := n.Get("label")
		says := nv{"aria-hidden", "true", "pseudo", "-internal-optgroup-label", "aria-label", label}
		if firstOf(n, "legend") != nil {
			says = append(says, "style", "display: none;")
		}
		return one(part("div", says, words(label)), part("slot", nil))
	case "details":
		style := "content-visibility: hidden; display: block;"
		if n.HasAttr("open") {
			style = "display: block;"
		}
		return one(part("slot", nv{"id", "details-summary"}, part("summary", nil, words("Details"))),
			part("slot", nv{"id", "details-content", "pseudo", "details-content", "style", style}),
			part("style", nil, words(detailsStyle)))
	case "progress":
		done, known := layout.ProgressPart(n)
		if !known {
			done = -1
		}
		return one(gauge("progress", "-webkit-progress-value", done))
	case "meter":
		full, worse := layout.MeterPart(n)
		return one(gauge("meter", [...]string{"-webkit-meter-optimum-value", "-webkit-meter-suboptimum-value", "-webkit-meter-even-less-good-value"}[worse], full))
	case "marquee":
		return one(part("style", nil, words(marqueeStyle)), part("div", nv{"style", ""}, part("slot", nil)))
	case "object":
		return one(part("slot", nil))
	}
	return nil, false
}

const detailsStyle = `
:host summary {
  display: list-item;
  counter-increment: list-item 0;
  list-style: disclosure-closed inside;
}
:host([open]) summary {
  list-style-type: disclosure-open;
}
`

const marqueeStyle = `:host { display: inline-block; overflow: hidden;text-align: initial; white-space: nowrap; }` +
	`:host([direction="up"]), :host([direction="down"]) { overflow: initial; overflow-y: hidden; white-space: initial; }` +
	`:host > div { will-change: transform; }`

func gauge(what, pseudo string, full float64) *dom.Node {
	return part("div", nv{"pseudo", "-webkit-" + what + "-inner-element"},
		part("div", nv{"pseudo", "-webkit-" + what + "-bar"},
			part("div", nv{"pseudo", pseudo, "style", "inline-size: " + strconv.FormatFloat(full*100, 'g', 6, 64) + "%; block-size: 100%;"})))
}

// placeholder is the text that shows as long as nothing is in the field.
func placeholder(n *dom.Node, value string) *dom.Node {
	text := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(n.Get("placeholder"))
	if n.Tag == "input" {
		text = strings.ReplaceAll(text, "\n", "")
	}
	if text == "" {
		return nil
	}
	style := "display: block !important;"
	if value != "" || n.Suggested != "" {
		style = "display: none !important;"
	}
	return part("div", nv{"pseudo", "-webkit-input-placeholder", "id", "placeholder", "style", style}, words(text))
}

func areaLines(text string) (l []*dom.Node) {
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			l = append(l, part("br", nil))
		}
		if line != "" {
			l = append(l, words(line))
		}
	}
	switch {
	case text == "":
		l = append(l, part("br", nv{"id", "textarea-placeholder-break", "aria-hidden", "true"}))
	case strings.HasSuffix(text, "\n"):
		l = append(l, part("br", nv{"id", "textarea-placeholder-break"}))
	}
	return l
}

func insideInput(n *dom.Node) ([]*dom.Node, bool) {
	typ := forms.Type(n)
	var l []*dom.Node
	switch typ {
	case "hidden", "checkbox", "radio", "image":
		return nil, false
	case "submit", "reset", "button":
		says := n.Get("value")
		if !n.HasAttr("value") {
			says = map[string]string{"submit": "Submit", "reset": "Reset"}[typ]
		}
		if says != "" {
			l = append(l, words(says))
		}
		return l, true
	case "file":
		button := part("input", nv{"type", "button", "value", layout.FileButton(n), "pseudo", "-webkit-file-upload-button", "id", "file-upload-button", "aria-hidden", "true"})
		says := n.Chosen
		if says == "" {
			says = "No file chosen"
		}
		return []*dom.Node{button, part("span", nv{"aria-hidden", "true"}, words(says))}, true
	case "color":
		var r, g, b int
		_, _ = fmt.Sscanf(forms.Clean(n), "#%02x%02x%02x", &r, &g, &b)
		return []*dom.Node{part("div", nv{"pseudo", "-webkit-color-swatch-wrapper"},
			part("div", nv{"pseudo", "-webkit-color-swatch", "style", fmt.Sprintf("background-color: rgb(%d, %d, %d);", r, g, b)}))}, true
	case "range":
		return []*dom.Node{part("div", nil,
			part("div", nv{"pseudo", "-webkit-slider-runnable-track", "id", "track"}, part("div", nv{"id", "thumb"})))}, true
	}
	if kinds := forms.DateKinds(typ); kinds != "" {
		return []*dom.Node{insideDate(n, typ, kinds)}, true
	}
	value := n.Get("value")
	editor := part("div", nil, words(value))
	if p := placeholder(n, value); p != nil {
		l = append(l, p)
	}
	list := suggests(n)
	if typ != "number" && typ != "search" && !list {
		return append(l, editor), true
	}
	in := part("div", nv{"id", "text-field-container", "pseudo", "-webkit-textfield-decoration-container", "style", plainBidi},
		part("div", nv{"id", "editing-view-port"}, editor))
	add := func(k *dom.Node) { k.Parent = in; in.Children = append(in.Children, k) }
	if typ == "search" {
		attrs := nv{"pseudo", "-webkit-search-cancel-button", "id", "search-clear"}
		if value == "" {
			attrs = append(attrs, "style", "opacity: 0; pointer-events: none;")
		}
		add(part("div", attrs))
	}
	if list {
		add(part("div", nv{"pseudo", "-webkit-calendar-picker-indicator", "id", "picker", "aria-hidden", "true", "style", "display: list-item; list-style: inside disclosure-open; counter-increment: list-item 0; block-size: 1em;"}))
	}
	if typ == "number" {
		add(part("div", nv{"pseudo", "-webkit-inner-spin-button", "id", "spin"}))
	}
	return append(l, in), true
}

// suggests reports whether a datalist has something for the field n (HasValidDataListOptions).
func suggests(n *dom.Node) (has bool) {
	id := n.Get("list")
	if id == "" {
		return false
	}
	n.Root().Walk(func(l *dom.Node) {
		if l.Tag == "datalist" && l.Get("id") == id {
			id = "" // the first with that id counts
			l.Walk(func(o *dom.Node) {
				has = has || o.Tag == "option" && o.Get("value") != "" && !o.HasAttr("disabled")
			})
		}
	})
	return has
}

// dateLooks is how Chromium writes each type for American English, with what is between
// the parts.
var dateLooks = map[string]struct {
	format, title string
	between       []string
}{
	"date":           {"yyyy-MM-dd", "Show date picker", []string{"", "-", "-"}},
	"time":           {"h:mm a", "Show time picker", []string{"", ":", " "}},
	"datetime-local": {"yyyy-MM-dd h:mm a", "Show local date and time picker", []string{"", "-", "-", " ", ":", " "}},
	"month":          {"MMMM yyyy", "Show month picker", []string{"", " "}},
	"week":           {"'Week 'ww, yyyy", "Show week picker", []string{"Week ", ", "}},
}

var dateFields = map[rune]struct {
	name, pseudo string
	from, to     int
}{
	'Y': {"Year", "year", 1, 275760}, 'M': {"Month", "month", 1, 12}, 'N': {"Month", "month", 1, 12}, 'D': {"Day", "day", 1, 31},
	'W': {"Week", "week", 1, 53}, 'h': {"Hours", "hour", 1, 12}, 'm': {"Minutes", "minute", 0, 59}, 'p': {"AM/PM", "ampm", 1, 2},
}

func insideDate(n *dom.Node, typ, kinds string) *dom.Node {
	looks := dateLooks[typ]
	vals := forms.DateValues(typ, n.Get("value"))
	if n.Date != nil {
		vals = n.Date.Parts
	}
	fields := part("div", nv{"pseudo", "-webkit-datetime-edit-fields-wrapper", "style", plainBidi})
	add := func(k *dom.Node) { k.Parent = fields; fields.Children = append(fields.Children, k) }
	for i, k := range kinds {
		if s := looks.between[i]; s != "" {
			add(part("div", nv{"pseudo", "-webkit-datetime-edit-text", "style", plainBidi}, words(s)))
		}
		f, v := dateFields[k], -1
		if i < len(vals) {
			v = vals[i]
		}
		if k == 'Y' {
			for name, to := range map[string]*int{"min": &f.from, "max": &f.to} {
				if l := forms.DateValues(typ, n.Get(name)); i < len(l) && l[i] > 0 {
					*to = l[i]
				}
			}
		}
		attrs := nv{"role", "spinbutton", "aria-placeholder", datePart(k, -1, typ), "aria-valuemin", strconv.Itoa(f.from), "aria-valuemax", strconv.Itoa(f.to),
			"aria-label", f.name, "pseudo", "-webkit-datetime-edit-" + f.pseudo + "-field"}
		says := datePart(k, v, typ)
		if v >= 0 {
			if k == 'p' {
				v++
			}
			attrs = append(attrs, "aria-valuenow", strconv.Itoa(v), "aria-valuetext", says)
		}
		add(part("span", attrs, words(says)))
	}
	return part("div", nv{"pseudo", "-internal-datetime-container", "style", plainBidi},
		part("div", nv{"pseudo", "-webkit-datetime-edit", "id", "date-time-edit", "datetimeformat", looks.format, "style", plainBidi}, fields),
		part("div", nv{"pseudo", "-webkit-calendar-picker-indicator", "id", "picker", "tabindex", "0", "aria-haspopup", "menu", "role", "button", "title", looks.title}))
}

// datePart is how a part of a date shows, as layout writes it; -1 is an empty one.
func datePart(kind rune, v int, typ string) string {
	switch {
	case v < 0 && kind == 'N':
		return "---------"
	case v < 0 && kind == 'Y' && typ != "month" && typ != "week":
		return "yyyy"
	case v < 0 && kind == 'Y':
		return "----"
	case v < 0 && kind == 'M':
		return "mm"
	case v < 0 && kind == 'D':
		return "dd"
	case v < 0:
		return "--"
	case kind == 'Y':
		return fmt.Sprintf("%04d", v)
	case kind == 'N':
		return time.Month(max(1, v)).String()
	case kind == 'p':
		return [2]string{"AM", "PM"}[min(v, 1)]
	}
	return fmt.Sprintf("%02d", v)
}

// throughHost are the rules for n, which is inside a control, that the control's rules
// have for it, as input::-webkit-datetime-edit. The strongest are last.
func throughHost(in *css.Inspector, n *dom.Node) []css.Matched {
	host, name := inUA(n), n.Get("pseudo")
	if host == nil || name == "" {
		return nil
	}
	_, parts := in.For(host)
	return parts[name]
}

// displayInside is the display of n, which is inside a control, if Chromium's sheets for
// controls (html.css, mediaControls.css) make it a grid.
func displayInside(n *dom.Node) string {
	const item = "-internal-media-controls-overflow-menu-list-item"
	if n.Tag != "div" {
		return ""
	}
	if n.Get("pseudo") == "-webkit-meter-inner-element" {
		return "grid"
	}
	for up := n.Parent; up != nil; up = up.Parent {
		if up.Tag == "label" && up.Get("pseudo") == item {
			return "inline-grid"
		}
	}
	return ""
}
