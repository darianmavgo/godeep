package css

import (
	"slices"
	"strings"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/forms"
)

// Match reports whether sel matches element n.
func Match(sel Selector, n *dom.Node) bool {
	return MatchScope(sel, n, nil)
}

// MatchScope reports whether sel matches element n with :scope bound to scope
// (when scope is an element; otherwise :scope matches :root).
// Selectors targeting a pseudo-element (::before / ::after) never match the
// host element directly.
func MatchScope(sel Selector, n, scope *dom.Node) bool {
	return sel.PseudoElem == "" && len(sel.Parts) > 0 && matchFrom(&sel, len(sel.Parts)-1, n, scope)
}

// MatchPseudoElem reports whether sel targets pseudoElem ("before" or "after")
// on element n.
func MatchPseudoElem(sel Selector, n *dom.Node, pseudoElem string) bool {
	return sel.PseudoElem == pseudoElem && len(sel.Parts) > 0 && matchFrom(&sel, len(sel.Parts)-1, n, nil)
}

// MatchAny reports whether any selector in the list matches n.
func MatchAny(list []Selector, n *dom.Node) bool {
	return MatchAnyScope(list, n, nil)
}

// MatchAnyScope reports whether any selector in the list matches n with :scope bound to scope.
func MatchAnyScope(list []Selector, n, scope *dom.Node) bool {
	for _, s := range list {
		if MatchScope(s, n, scope) {
			return true
		}
	}
	return false
}

// matchFrom matches Parts[:i+1] with Parts[i] on n, backtracking over the
// ancestors and siblings a loose combinator can reach.
func matchFrom(sel *Selector, i int, n, scope *dom.Node) bool {
	if !matchCompound(&sel.Parts[i], n, scope) {
		return false
	}
	if i == 0 {
		return true
	}
	if isHostIn(n, scope) {
		return false // a tree's rules see nothing around its host
	}
	switch sel.Combs[i-1] {
	case combSlotted:
		// A slot may itself be in a slot. That of the rule's tree counts.
		for slot := n.AssignedSlot(); slot != nil; slot = slot.AssignedSlot() {
			if scope == nil || slot.Root() == scope {
				return matchFrom(sel, i-1, slot, scope)
			}
		}
		return false
	case combPart:
		root := n.Root()
		if root.ShadowHost == nil {
			return false
		}
		if root == scope { // the tree's own rules: ":host::part(x)"
			return asksHost(&sel.Parts[i-1]) && matchFrom(sel, i-1, root.ShadowHost, scope)
		}
		return matchFrom(sel, i-1, root.ShadowHost, nil)
	case '>':
		if up := n.Parent; up != nil && up.ShadowHost != nil {
			return asksHost(&sel.Parts[i-1]) && matchFrom(sel, i-1, up.ShadowHost, up)
		}
		return matchFrom(sel, i-1, n.Parent, scope)
	case '+':
		return matchFrom(sel, i-1, prevElement(n), scope)
	case '~':
		for p := prevElement(n); p != nil; p = prevElement(p) {
			if matchFrom(sel, i-1, p, scope) {
				return true
			}
		}
	default:
		for p := n.Parent; p != nil; p = p.Parent {
			if p.ShadowHost != nil {
				return asksHost(&sel.Parts[i-1]) && matchFrom(sel, i-1, p.ShadowHost, p)
			}
			if matchFrom(sel, i-1, p, scope) {
				return true
			}
		}
	}
	return false
}

// isHostIn reports whether scope is the shadow tree of n: what is matched is
// then a selector of that tree.
func isHostIn(n, scope *dom.Node) bool { return scope != nil && scope.ShadowHost == n }

func prevElement(n *dom.Node) *dom.Node {
	if n == nil || n.Parent == nil {
		return nil
	}
	var prev *dom.Node
	for _, c := range n.Parent.Children {
		if c == n {
			return prev
		}
		if c.Type == dom.TypeElement {
			prev = c
		}
	}
	return nil
}

func matchCompound(c *Compound, n, scope *dom.Node) bool {
	if n == nil || n.Type != dom.TypeElement {
		return false
	}
	if c.Tag != "" && c.Tag != "*" && c.Tag != n.Tag && (n.NS == "" || !strings.EqualFold(c.Tag, dom.Local(n.Tag))) {
		return false
	}
	if c.NoNS && n.NS != dom.NSNone {
		return false
	}
	if c.ID != "" && n.Get("id") != c.ID && n.IDName() != n.FoldName(c.ID) {
		return false
	}
	if len(c.Classes) > 0 {
		clsAttr := n.ClassNames()
		if clsAttr == "" {
			return false
		}
		for _, cl := range c.Classes {
			if dom.HasClassWord(clsAttr, cl) {
				continue
			}
			if low := n.FoldName(cl); low == cl || !dom.HasClassWord(clsAttr, low) {
				return false
			}
		}
	}
	for i := range c.Attrs {
		if !matchAttr(&c.Attrs[i], n) {
			return false
		}
	}
	for i := range c.Pseudos {
		if !matchPseudo(&c.Pseudos[i], n, scope) {
			return false
		}
	}
	return true
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func matchAttr(a *AttrSel, n *dom.Node) bool {
	if !n.HasAttr(a.Name) {
		return false
	}
	got, want := n.Get(a.Name), a.Value
	if a.FoldCase {
		got, want = strings.ToLower(got), strings.ToLower(want)
	}
	switch a.Op {
	case "":
		return true
	case "=":
		return got == want
	case "~=":
		return want != "" && contains(strings.FieldsFunc(got, func(r rune) bool { return r == ' ' || r >= '\t' && r <= '\r' && r != '\v' }), want)
	case "|=":
		return got == want || strings.HasPrefix(got, want+"-")
	case "^=":
		return want != "" && strings.HasPrefix(got, want)
	case "$=":
		return want != "" && strings.HasSuffix(got, want)
	case "*=":
		return want != "" && strings.Contains(got, want)
	}
	return false
}

// opposite are the states of which an element that is forced to be in one isn't in the
// other.
var opposite = map[string]string{
	"enabled": "disabled", "disabled": "enabled", "valid": "invalid", "invalid": "valid", "user-valid": "user-invalid", "user-invalid": "user-valid",
	"required": "optional", "optional": "required", "read-only": "read-write", "read-write": "read-only",
	"in-range": "out-of-range", "out-of-range": "in-range", "link": "visited", "visited": "link",
}

func matchPseudo(p *Pseudo, n, scope *dom.Node) bool {
	if n.Own != nil && n.Own.Forced != nil {
		if slices.Contains(n.Own.Forced, strings.TrimPrefix(p.Name, "-webkit-")) {
			return true
		}
		if not := opposite[p.Name]; not != "" && slices.Contains(n.Own.Forced, not) {
			return false
		}
	}
	switch p.Name {
	case "first-child":
		return nth(n, 0, 1, false, false)
	case "last-child":
		return nth(n, 0, 1, false, true)
	case "only-child":
		return nth(n, 0, 1, false, false) && nth(n, 0, 1, false, true)
	case "first-of-type":
		return nth(n, 0, 1, true, false)
	case "last-of-type":
		return nth(n, 0, 1, true, true)
	case "only-of-type":
		return nth(n, 0, 1, true, false) && nth(n, 0, 1, true, true)
	case "nth-child":
		return nthOf(n, p, scope, false)
	case "nth-last-child":
		return nthOf(n, p, scope, true)
	case "state":
		return n.Own != nil && slices.Contains(n.Own.States, p.Words[0])
	case "nth-of-type":
		return nth(n, p.A, p.B, true, false)
	case "nth-last-of-type":
		return nth(n, p.A, p.B, true, true)
	case "not":
		return !MatchAnyScope(p.Args, n, scope)
	case "-in-scope": // names what else counts
		return true
	case "is", "where":
		return MatchAnyScope(p.Args, n, scope)
	case "has":
		if rec, _ := n.StyleRec.(*record); rec != nil && rec.s.restyling {
			return rec.s.hasAny(p.Args, n)
		}
		return matchHas(p.Args, n)
	case anyNS:
		if matchAttr(p.Attr, n) {
			return true
		}
		for key := range n.Attr {
			name := dom.AttrName(key)
			if len(name) == len(key) && strings.IndexByte(name, ':') < 0 {
				continue
			}
			if strings.EqualFold(name[strings.LastIndexByte(name, ':')+1:], p.Attr.Name) {
				a := *p.Attr
				if a.Name = key; matchAttr(&a, n) {
					return true
				}
			}
		}
		return false
	case "dir":
		return DirectionOf(n) == p.Words[0]
	case "lang":
		return inLanguage(n, p.Words)
	case "indeterminate":
		if n.NS != "" {
			return false
		}
		if n.Tag == "input" && forms.Type(n) == "radio" {
			return !n.HasAttr("checked") && n.OnInGroup() == nil
		}
		return n.Tag == "input" && forms.Type(n) == "checkbox" && n.State&dom.Mixed != 0 || n.Tag == "progress" && !n.HasAttr("value")
	case "autofill", "-webkit-autofill", "hover", "active", "focus", "focus-visible", "focus-within", "modal", "popover-open", "fullscreen", "-webkit-full-screen", "picture-in-picture", "target", "valid", "invalid":
		return n.State&stateOf[p.Name] != 0
	case "playing", "seeking", "buffering":
		return n.State&stateOf[p.Name] != 0
	case "paused":
		return isMedia(n) && n.State&dom.Plays == 0
	case "muted":
		return n.State&dom.Mutes != 0 || isMedia(n) && n.State&dom.Loud == 0 && n.HasAttr("muted")
	case "user-valid", "user-invalid":
		return n.State&stateOf[p.Name] == stateOf[p.Name]
	case "read-write":
		return forms.Writable(n)
	case "read-only":
		return !forms.Writable(n)
	case "in-range", "out-of-range":
		return ranged(n) && forms.Checked(n) && (forms.Flaws(n)&(forms.RangeUnderflow|forms.RangeOverflow) == 0) == (p.Name == "in-range")
	case "root":
		return n.Parent != nil && n.Parent.Type == dom.TypeDocument
	case "scope":
		if scope != nil && scope.Type == dom.TypeElement {
			return n == scope
		}
		return n.Parent != nil && n.Parent.Type == dom.TypeDocument
	case "empty":
		for _, c := range n.Children {
			if c.Type == dom.TypeElement || c.Type == dom.TypeText && c.Text != "" {
				return false
			}
		}
		return true
	case "link", "any-link", "-webkit-any-link":
		return (n.Tag == "a" || n.Tag == "area") && n.HasAttr("href")
	case "checked":
		return n.Tag == "input" && n.HasAttr("checked") || n.Tag == "option" && n.HasAttr("selected")
	case "host":
		return isHostIn(n, scope) && (len(p.Args) == 0 || MatchAnyScope(p.Args, n, nil))
	case "host-context":
		return isHostIn(n, scope) && matchAround(p.Args, n)
	case "slotted":
		return MatchAnyScope(p.Args, n, nil)
	case "part":
		return matchPart(p, n)
	case "defined":
		return n.State&dom.Defined != 0 || n.NS != "" || !dom.CustomName(n.Tag) && !n.HasIs()
	case "open":
		return (n.Tag == "details" || n.Tag == "dialog") && n.HasAttr("open")
	case "disabled":
		return (isControl(n.Tag) || n.IsField()) && n.NS == "" && isOff(n)
	case "enabled":
		return (isControl(n.Tag) || n.IsField()) && n.NS == "" && !isOff(n)
	case "placeholder-shown":
		if n.Tag == "input" {
			return n.Get("placeholder") != "" && n.Get("value") == "" && n.Suggested == ""
		}
		if n.Tag == "textarea" {
			return n.Get("placeholder") != "" && n.AreaText() == ""
		}
		return false
	case "required":
		return (n.Tag == "input" || n.Tag == "select" || n.Tag == "textarea") && n.HasAttr("required")
	case "optional":
		return (n.Tag == "input" || n.Tag == "select" || n.Tag == "textarea") && !n.HasAttr("required")
	}
	// :visited, :volume-locked and others parse but never match.
	return false
}

func isOff(n *dom.Node) bool {
	switch n.Tag {
	case "option":
		sel := dom.SelectOf(n)
		return dom.OptionOff(n) || sel != nil && forms.Disabled(sel)
	case "optgroup":
		if n.HasAttr("disabled") {
			return true
		}
		for up := n.Parent; up != nil; up = up.Parent {
			if up.Tag == "select" {
				return forms.Disabled(up)
			}
		}
		return false
	}
	return forms.Disabled(n)
}

func isMedia(n *dom.Node) bool { return (n.Tag == "video" || n.Tag == "audio") && n.NS == "" }

var stateOf = map[string]dom.State{"autofill": dom.Autofilled, "-webkit-autofill": dom.Autofilled, "hover": dom.Hover, "active": dom.Active, "focus": dom.Focus, "focus-visible": dom.FocusVisible, "focus-within": dom.FocusWithin, "indeterminate": dom.Mixed, "modal": dom.Modal | dom.Full, "popover-open": dom.Popped, "fullscreen": dom.Full, "-webkit-full-screen": dom.Full, "defined": dom.Defined, "picture-in-picture": dom.Floats, "target": dom.Target, "state": dom.Named,
	"valid": dom.Valid, "invalid": dom.Invalid, "user-valid": dom.Valid | dom.Touched, "user-invalid": dom.Invalid | dom.Touched,
	"playing": dom.Plays, "paused": dom.Plays, "seeking": dom.Seeks, "buffering": dom.Buffers, "muted": dom.Mutes | dom.Loud}

// ranged reports whether n has a lowest or a highest value.
func ranged(n *dom.Node) bool {
	if n.Tag != "input" {
		return false
	}
	switch forms.Type(n) {
	case "range":
		return true
	case "number", "date", "month", "week", "time", "datetime-local":
		return n.Get("min") != "" || n.Get("max") != ""
	}
	return false
}

// Disabled reports whether the field n is off: by itself, or by the fieldset or
// the optgroup that it is in.
func Disabled(n *dom.Node) bool {
	switch n.Tag {
	case "optgroup":
		return n.HasAttr("disabled")
	case "option":
		return dom.OptionOff(n)
	}
	return forms.Disabled(n)
}

func isControl(tag string) bool {
	switch tag {
	case "button", "input", "select", "textarea", "option", "optgroup", "fieldset":
		return true
	}
	return false
}

// nth reports whether n's 1-based position among its siblings is a*k+b for
// some k >= 0, counting only its own type and from the end when asked.
// nthOf is nth among the siblings that the selectors of p match, if it has some.
func nthOf(n *dom.Node, p *Pseudo, scope *dom.Node, fromEnd bool) bool {
	if len(p.Args) == 0 {
		return nth(n, p.A, p.B, false, fromEnd)
	}
	if !MatchAnyScope(p.Args, n, scope) {
		return false
	}
	pos := 1
	if n.Parent != nil {
		before := !fromEnd
		for _, c := range n.Parent.Children {
			if c == n {
				before = !before
			} else if before && c.Type == dom.TypeElement && MatchAnyScope(p.Args, c, scope) {
				pos++
			}
		}
	}
	if p.A == 0 {
		return pos == p.B
	}
	return (pos-p.B)%p.A == 0 && (pos-p.B)/p.A >= 0
}

func nth(n *dom.Node, a, b int, sameType, fromEnd bool) bool {
	pos := 1
	if n.Parent != nil {
		total, at := 0, 0
		for _, c := range n.Parent.Children {
			if c.Type != dom.TypeElement || sameType && (c.Tag != n.Tag || c.NS != n.NS) {
				continue
			}
			total++
			if c == n {
				at = total
			}
		}
		pos = at
		if fromEnd {
			pos = total - at + 1
		}
	}
	if a == 0 {
		return pos == b
	}
	return (pos-b)%a == 0 && (pos-b)/a >= 0
}

func matchHas(args []Selector, anchor *dom.Node) bool {
	if anchor == nil {
		return false
	}
	var walkSubtree func(*dom.Node, Selector) bool
	walkSubtree = func(cur *dom.Node, sel Selector) bool {
		for _, c := range cur.Children {
			if c.Type != dom.TypeElement {
				continue
			}
			if MatchScope(sel, c, anchor) {
				return true
			}
			if walkSubtree(c, sel) {
				return true
			}
		}
		return false
	}
	for _, sel := range args {
		if len(sel.Combs) == 0 {
			continue
		}
		switch sel.Combs[0] {
		case '+':
			if anchor.Parent == nil {
				continue
			}
			foundSelf := false
			for _, sib := range anchor.Parent.Children {
				if sib == anchor {
					foundSelf = true
					continue
				}
				if foundSelf && sib.Type == dom.TypeElement {
					if MatchScope(sel, sib, anchor) || (len(sel.Parts) > 2 && walkSubtree(sib, sel)) {
						return true
					}
					break
				}
			}
		case '~':
			if anchor.Parent == nil {
				continue
			}
			foundSelf := false
			for _, sib := range anchor.Parent.Children {
				if sib == anchor {
					foundSelf = true
					continue
				}
				if foundSelf && sib.Type == dom.TypeElement {
					if MatchScope(sel, sib, anchor) || (len(sel.Parts) > 2 && walkSubtree(sib, sel)) {
						return true
					}
				}
			}
		case '>':
			if len(sel.Parts) == 2 {
				for _, c := range anchor.Children {
					if c.Type == dom.TypeElement && MatchScope(sel, c, anchor) {
						return true
					}
				}
			} else if walkSubtree(anchor, sel) {
				return true
			}
		default:
			if walkSubtree(anchor, sel) {
				return true
			}
		}
	}
	return false
}
