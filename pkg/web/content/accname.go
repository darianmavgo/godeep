package content

import (
	"image/color"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// The role and the name of an element for those who don't see the page, as "HTML
// Accessibility API Mappings" and "Accessible Name and Description Computation" say.

// roles are those that elements have by themselves.
var roles = map[string]string{
	"a": "generic", "address": "group", "article": "article", "aside": "complementary", "audio": "", "b": "generic",
	"bdi": "generic", "bdo": "generic", "blockquote": "blockquote", "body": "generic", "button": "button", "canvas": "",
	"caption": "caption", "code": "code", "data": "generic", "datalist": "listbox", "dd": "definition", "del": "deletion",
	"details": "group", "dfn": "term", "dialog": "dialog", "div": "generic", "dl": "", "dt": "term",
	"em": "emphasis", "fieldset": "group", "figcaption": "", "figure": "figure", "form": "form",
	"h1": "heading", "h2": "heading", "h3": "heading", "h4": "heading", "h5": "heading", "h6": "heading", "hr": "separator", "html": "generic",
	"i": "generic", "iframe": "", "ins": "insertion", "label": "", "legend": "", "li": "listitem",
	"main": "main", "mark": "mark", "math": "math", "menu": "list", "meter": "meter", "nav": "navigation", "ol": "list",
	"optgroup": "group", "option": "option", "output": "status", "p": "paragraph", "pre": "generic", "progress": "progressbar",
	"q": "generic", "ruby": "", "s": "deletion", "samp": "generic", "search": "search", "section": "region", "small": "generic", "span": "generic",
	"strong": "strong", "sub": "subscript", "summary": "", "sup": "superscript", "table": "table", "tbody": "rowgroup",
	"td": "cell", "textarea": "textbox", "tfoot": "rowgroup", "th": "columnheader", "thead": "rowgroup", "time": "time",
	"tr": "row", "u": "generic", "ul": "list", "var": "generic", "video": "",
}

// fromContent are the roles that get their name from what is in them.
var fromContent = map[string]bool{
	"button": true, "cell": true, "checkbox": true, "columnheader": true, "gridcell": true, "heading": true, "link": true,
	"menuitem": true, "menuitemcheckbox": true, "menuitemradio": true, "option": true, "radio": true, "row": true, "rowheader": true,
	"switch": true, "tab": true, "tooltip": true, "treeitem": true,
}

// Role is what n is for: "" if that isn't told.
func (p *Page) Role(n *dom.Node) string {
	if n.Type != dom.TypeElement || p.unheard(n) {
		return ""
	}
	own := p.ownRole(n)
	for _, r := range strings.Fields(strings.ToLower(n.Get("role"))) {
		switch r {
		case "none", "presentation":
			if n.Get("aria-label") == "" && !takesFocus(n) {
				return "none"
			}
			return own
		case "image":
			return "image"
		case "img":
			return "image"
		}
		if ariaRoles[r] {
			return r
		}
	}
	return own
}

func (p *Page) ownRole(n *dom.Node) string {
	if n.NS != "" {
		switch n.Tag {
		case "text", "tspan":
			return "generic"
		case "svg":
			if n.Parent != nil && n.Parent.NS == n.NS {
				return "group"
			}
			return "image"
		case "image":
			return "image"
		case "rect", "circle", "ellipse", "line", "polyline", "polygon", "path":
			return "graphics-symbol"
		case "foreignObject":
			return "group"
		case "use":
			return "graphics-object"
		}
		return "group"
	}
	if n.Tag == "th" && !p.ofData(tableOf(n)) {
		return ""
	}
	named := func(role, otherwise string) string {
		if n.Get("aria-label") != "" || n.Get("aria-labelledby") != "" || n.Get("title") != "" {
			return role
		}
		return otherwise
	}
	switch n.Tag {
	case "a", "area":
		if has(n, "href") {
			return "link"
		}
	case "img":
		if has(n, "alt") && strings.TrimSpace(n.Get("alt")) == "" && n.Get("title") == "" {
			return "none"
		}
		return "image"
	case "section":
		return named("region", "generic")
	case "form":
		return named("form", "form")
	case "header", "footer":
		for up := n.Up(); up != nil; up = up.Up() {
			switch up.Tag {
			case "article", "aside", "main", "nav", "section":
				return map[string]string{"header": "sectionheader", "footer": "sectionfooter"}[n.Tag]
			}
		}
		return map[string]string{"header": "banner", "footer": "contentinfo"}[n.Tag]
	case "select":
		if layout.IsMenu(n) {
			return "combobox"
		}
		return "listbox"
	case "table", "tbody", "thead", "tfoot", "tr", "td":
		if !p.ofData(tableOf(n)) {
			return ""
		}
	case "th":
		if strings.HasPrefix(strings.ToLower(n.Get("scope")), "row") {
			return "rowheader"
		}
	case "input":
		switch t := inputType(n); t {
		case "button", "submit", "reset", "image":
			return "button"
		case "checkbox", "radio":
			return t
		case "range":
			return "slider"
		case "number":
			return "spinbutton"
		case "color":
			return ""
		case "date", "month", "week", "datetime-local":
			return ""
		case "time":
			return ""
		case "file":
			return "button"
		case "hidden":
			return "none"
		case "search":
			if has(n, "list") {
				return "combobox"
			}
			return "searchbox"
		}
		if has(n, "list") {
			return "combobox"
		}
		return "textbox"
	}
	if r, ok := roles[n.Tag]; ok {
		return r
	}
	return "generic"
}

// unheard reports whether n is kept from those who don't see the page.
func (p *Page) unheard(n *dom.Node) bool {
	if st := p.Styles[n]; st == nil || st.Display == "none" || st.Visibility == "hidden" {
		return true
	}
	for up := n; up != nil; up = up.Up() {
		if strings.EqualFold(up.Get("aria-hidden"), "true") {
			return true
		}
	}
	return false
}

// Name is what n is called.
func (p *Page) Name(n *dom.Node) string {
	if n.Type != dom.TypeElement || p.unheard(n) {
		return ""
	}
	return p.calledOf(n, map[*dom.Node]bool{}, false)
}

func words(s string) string { return strings.Join(strings.Fields(s), " ") }

func (p *Page) calledOf(n *dom.Node, seen map[*dom.Node]bool, part bool) string {
	if seen[n] {
		return ""
	}
	seen[n] = true
	if !part {
		var l []string
		for _, id := range strings.Fields(n.Get("aria-labelledby")) {
			if by := p.Doc.ByID(id); by != nil {
				at := map[*dom.Node]bool{n: true}
				s := words(by.Get("aria-label"))
				if s == "" {
					s = p.namesInside(by, at)
				}
				l = append(l, s)
			}
		}
		if s := words(strings.Join(l, " ")); s != "" {
			return s
		}
	}
	if s := words(n.Get("aria-label")); s != "" {
		return s
	}
	if s := p.nativeName(n, seen); s != "" {
		return s
	}
	if part || fromContent[p.Role(n)] || n.Tag == "summary" || n.Tag == "td" || n.Tag == "th" {
		if s := p.namesInside(n, seen); s != "" {
			return s
		}
	}
	if n.Tag == "img" && has(n, "alt") {
		return ""
	}
	if s := words(n.Get("title")); s != "" {
		return s
	}
	if n.Tag == "input" || n.Tag == "textarea" {
		return words(n.Get("placeholder"))
	}
	return ""
}

// nativeName is the name that the language gives n.
func (p *Page) nativeName(n *dom.Node, seen map[*dom.Node]bool) string {
	child := func(tag string) string {
		for _, c := range n.Children {
			if c.Tag == tag {
				return p.namesInside(c, seen)
			}
		}
		return ""
	}
	switch n.Tag {
	case "img", "area":
		return words(n.Get("alt"))
	case "fieldset":
		return child("legend")
	case "table":
		return child("caption")
	case "figure":
		return child("figcaption")
	case "svg":
		return child("title")
	case "input", "select", "textarea", "button", "meter", "output", "progress":
		t := ""
		if n.Tag == "input" {
			t = inputType(n)
		}
		switch t {
		case "button", "submit", "reset":
			if v := words(n.Get("value")); v != "" {
				return v
			}
			return map[string]string{"submit": "Submit", "reset": "Reset"}[t]
		case "image":
			if v := words(n.Get("alt")); v != "" {
				return v
			}
		}
		var l []string
		id := n.Get("id")
		p.Doc.Walk(func(c *dom.Node) {
			if c.Tag == "label" && p.labelTarget(c) == n && (c.Get("for") != "" && c.Get("for") == id || c.Get("for") == "") {
				l = append(l, p.namesInside(c, seen))
			}
		})
		return words(strings.Join(l, " "))
	}
	return ""
}

// namesInside is the text of what is in n.
func (p *Page) namesInside(n *dom.Node, seen map[*dom.Node]bool) string {
	var b strings.Builder
	var walk func(l []*dom.Node)
	walk = func(l []*dom.Node) {
		for _, c := range l {
			switch {
			case c.Type == dom.TypeText:
				b.WriteString(c.Text)
			case c.Type != dom.TypeElement || p.unheard(c) || seen[c]:
			default:
				st := p.Styles[c]
				apart := st.Display != "inline" && st.Display != "contents"
				if apart {
					b.WriteByte(' ')
				}
				b.WriteString(p.calledOf(c, seen, true))
				if apart {
					b.WriteByte(' ')
				}
			}
		}
	}
	walk(n.Children)
	return words(b.String())
}

func has(n *dom.Node, attr string) bool {
	_, ok := n.Attr[attr]
	return ok
}

// ariaRoles are the roles that the attribute may say.
var ariaRoles = func() map[string]bool {
	m := map[string]bool{}
	for _, r := range strings.Fields(`alert alertdialog application article banner blockquote button caption cell checkbox code
		columnheader combobox comment complementary contentinfo definition deletion dialog document emphasis feed figure form
		generic grid gridcell group heading insertion link list listbox listitem log main mark marquee math menu menubar
		menuitem menuitemcheckbox menuitemradio meter navigation note option paragraph progressbar radio radiogroup region
		row rowgroup rowheader scrollbar search searchbox sectionfooter sectionheader separator slider spinbutton status
		strong subscript suggestion superscript switch tab table tablist tabpanel term textbox time timer toolbar tooltip
		tree treegrid treeitem`) {
		m[r] = true
	}
	return m
}()

// tableOf is the table that n, a part of one, is in.
func tableOf(n *dom.Node) *dom.Node {
	for ; n != nil && n.Tag != "table"; n = n.Up() {
	}
	return n
}

// ofData reports whether the table n is one of data, by what Chromium goes by
// (AXNodeObject::IsDataTable): others are there to put things in their places.
func (p *Page) ofData(n *dom.Node) bool {
	st := p.Styles[n]
	if n == nil || st == nil || has(n, "role") || n.Get("summary") != "" || n.Get("rules") != "" {
		return n != nil
	}
	for up := n; up != nil; up = up.Up() {
		if v, ok := up.Attr["contenteditable"]; ok {
			if !strings.EqualFold(v, "false") {
				return true
			}
			break
		}
	}
	var rows [][]*dom.Node
	add := func(row *dom.Node) {
		var l []*dom.Node
		for _, c := range row.Children {
			if c.Tag == "td" || c.Tag == "th" {
				l = append(l, c)
			}
		}
		rows = append(rows, l)
	}
	for _, c := range n.Children {
		switch c.Tag {
		case "thead", "tfoot", "caption", "colgroup", "col":
			return true
		case "tr":
			add(c)
		case "tbody":
			for _, c := range c.Children {
				if c.Tag == "tr" {
					add(c)
				}
			}
		}
	}
	if len(rows) >= 20 {
		return true
	}
	if len(rows) == 0 || len(rows) == 1 && len(rows[0]) == 1 {
		return false
	}
	cells, bordered, colored := 0, 0, 0
	var sides [4]int
	var stripes []color.NRGBA
	spaced := true
	for _, v := range strings.Fields(p.ComputedStyle(n, "border-spacing")) {
		spaced = spaced && v != "0px"
	}
	for i, row := range rows {
		for _, c := range row {
			if c.Tag == "th" || c.Get("headers") != "" || c.Get("abbr") != "" || c.Get("axis") != "" || c.Get("scope") != "" {
				return true
			}
			b, cs := p.boxIndex().Box(c), p.Styles[c]
			if b == nil || cs == nil || b.W < 1 || b.H < 1 {
				continue
			}
			cells++
			if p.ComputedStyle(c, "empty-cells") == "hide" {
				return true
			}
			if b.BorderW[0] > 0 && b.BorderW[2] > 0 || b.BorderW[1] > 0 && b.BorderW[3] > 0 {
				bordered++
			}
			for k, w := range b.BorderW {
				if w > 0 {
					sides[k]++
				}
			}
			if spaced && cs.Background != st.Background && cs.Background.A > 0 {
				colored++
			}
			if bordered >= 10 || colored >= 10 {
				return true
			}
			if rs := p.Styles[c.Parent]; i < 5 && i == len(stripes) && rs != nil {
				stripes = append(stripes, rs.Background)
			}
		}
	}
	if cells <= 1 {
		return false
	}
	if most := cells / 2; max(bordered, colored, sides[0], sides[1], sides[2], sides[3]) >= most {
		return true
	}
	for i, c := range stripes {
		if (c == stripes[0]) != (i%2 == 0) {
			return false
		}
	}
	return len(stripes) > 2
}
