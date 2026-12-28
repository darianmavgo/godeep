package devtools

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/js"
)

// Changes to sheets, and what else the domain CSS tells of an element.

const bogus = "-webkit-boguz-propertee"

// standsAlone reports whether text is one rule, with nothing left open.
func standsAlone(text string) bool {
	s := css.NewSource(text+" div { "+bogus+": none; }", css.OriginAuthor, nil, nil)
	return len(s.Rules) == 2 && len(s.Rules[1].Props) == 1 && s.Rules[1].Props[0].Name == bogus
}

// styleStands reports whether text can be the declarations of a rule of that kind.
func styleStands(kind, text string) bool {
	if kind == "property" {
		return standsAlone("@property --property {" + text + "}")
	}
	return standsAlone("div {" + text + "}")
}

// bareStands reports whether text can be bare declarations behind a rule in a rule.
func bareStands(in, text string) bool {
	s := css.NewSource(in+text+" }", css.OriginAuthor, nil, nil)
	if len(s.Rules) != 1 || len(s.Rules[0].Rules) == 0 {
		return false
	}
	last := s.Rules[0].Rules[len(s.Rules[0].Rules)-1]
	return last.Kind == "style" && last.Head.From == last.Head.To && slices.ContainsFunc(last.Props, func(p css.SourceProp) bool { return p.OK && !p.Off })
}

func inFunction(r *css.SourceRule) bool {
	for ; r != nil; r = r.Up {
		if r.Kind == "function" {
			return true
		}
	}
	return false
}

func selectorStands(text string) bool {
	s := css.NewSource(text+" { "+bogus+": none; }", css.OriginAuthor, nil, nil)
	return len(s.Rules) == 1 && s.Rules[0].Kind == "style" && len(s.Rules[0].Selectors) > 0 && len(s.Rules[0].Props) == 1 && s.Rules[0].Props[0].Name == bogus
}

func headStands(kind, text string) bool {
	s := css.NewSource("@"+kind+" "+text+" { div { "+bogus+": none; } }", css.OriginAuthor, nil, nil)
	if len(s.Rules) != 1 || s.Rules[0].Kind != kind || len(s.Rules[0].Rules) != 1 {
		return false
	}
	props := s.Rules[0].Rules[0].Props
	return len(props) == 1 && props[0].Name == bogus
}

// put replaces a part of the text of o.
func (a *styles) put(o *openSheet, at css.Span, text string) {
	o.p.SetSheetText(o.InspectedSheet, o.Text[:at.From]+text+o.Text[at.To:])
	a.sync()
}

// wrote has DOM.undo take back that text now stands in o, from a place on, for old. kind is
// what was changed there; changes of the same in a row are taken back at once.
func (a *styles) wrote(o *openSheet, kind string, from int, old, text string) {
	id := o.id
	a.nodes().Wrote(kind+" "+id+" "+strconv.Itoa(from), change{old: old, new: text, leaves: kind != "text"}, func(was, is string) error {
		o := a.named[id]
		if o == nil || from+len(was) > len(o.Text) || o.Text[from:from+len(was)] != was {
			return errors.New("NotFoundError Source range didn't match existing source range")
		}
		a.put(o, css.Span{From: from, To: from + len(was)}, is)
		return nil
	})
}

// wroteInline is wrote for the attribute style of n.
func (a *styles) wroteInline(n *dom.Node, old, text string) {
	a.nodes().Wrote("inline "+a.inlineID(n), change{old: old, new: text}, func(_, is string) error {
		a.pageOf(n).SetInlineStyle(n, is)
		a.s.Event("CSS.styleSheetChanged", obj{"styleSheetId": a.inlineID(n)})
		return nil
	})
}

// ruleAt is the rule of o that takes says is the one.
func ruleAt(o *openSheet, takes func(*css.SourceRule) bool) (found *css.SourceRule) {
	o.src.Walk(func(r *css.SourceRule) {
		if found == nil && takes(r) {
			found = r
		}
	})
	return found
}

type styleEdit struct {
	StyleSheetID string      `json:"styleSheetId" need:""`
	Range        sourceRange `json:"range" need:""`
	Text         string      `json:"text" need:""`
}

// edited is the rule whose declarations stand at a place of o, for which text is to be put
// there. The errors are Chromium's.
func edited(o *openSheet, at css.Span, text string) (*css.SourceRule, error) {
	r := ruleAt(o, func(r *css.SourceRule) bool { return r.Decls == at && slices.Contains(stylable, r.Kind) })
	switch {
	case r == nil:
		return nil, errors.New("NotFoundError Source range didn't match existing style source range")
	case !styleStands(r.Kind, text):
		return nil, errors.New("SyntaxError Style text is not valid.")
	case r.Kind != "style" || r.Head.From != r.Head.To:
		return r, nil
	}
	in := ".a { .b {} "
	if inFunction(r) {
		in = "@function --func() { "
	}
	if !bareStands(in, text) {
		return nil, errors.New("SyntaxError Style text would cause rule to disappear")
	}
	return r, nil
}

// stylable are the kinds of rules whose declarations can be changed: not @page.
var stylable = []string{"style", "keyframe", "property", "font-palette-values", "position-try", "font-feature", "font-face", "counter-style"}

// quietly has a command not tell the client of what it changes in sheets.
func (a *styles) quietly(do Command) Command {
	return func(c *Call) (any, error) {
		a.quiet = true
		defer func() { a.quiet = false }()
		return do(c)
	}
}

func (a *styles) setStyles(c *Call) (any, error) {
	var in struct {
		Edits []styleEdit `json:"edits" need:""`
		For   *int        `json:"nodeForPropertySyntaxValidation"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if len(in.Edits) == 0 {
		return nil, errors.New("Edits should not be empty")
	}
	type undo struct {
		n    *dom.Node
		o    *openSheet
		text string
		did  func() // notes it
	}
	var undos []undo
	at := make([]css.Span, len(in.Edits)) // in the texts as they are now
	for i, e := range in.Edits {
		text := ""
		if n := a.inline[e.StyleSheetID]; n != nil {
			text = n.Get("style")
		} else if o := a.named[e.StyleSheetID]; o != nil {
			text = o.Text
		} else {
			return nil, fmt.Errorf("StyleSheet not found for edit #%d of %d", i+1, len(in.Edits))
		}
		var err error
		if at[i], err = e.Range.span(text); err != nil {
			return nil, err
		}
	}
	fail := func(i int, why string) (any, error) {
		for _, u := range slices.Backward(undos) {
			if u.n != nil {
				a.pageOf(u.n).SetInlineStyle(u.n, u.text)
			} else {
				a.put(u.o, css.Span{From: 0, To: len(u.o.Text)}, u.text)
			}
		}
		return nil, fmt.Errorf("Failed applying edit #%d: %s", i, why)
	}
	kinds := make([]string, len(in.Edits))
	for i, e := range in.Edits {
		if n := a.inline[e.StyleSheetID]; n != nil {
			if !styleStands("style", e.Text) {
				return fail(i, "SyntaxError Style text is not valid.")
			}
			was := n.Get("style")
			undos = append(undos, undo{n: n, text: was, did: func() { a.wroteInline(n, was, e.Text) }})
			a.pageOf(n).SetInlineStyle(n, e.Text)
			continue
		}
		o, at := a.named[e.StyleSheetID], at[i]
		if o == nil {
			return fail(i, "NotFoundError Source range didn't match existing style source range")
		}
		r, err := edited(o, at, e.Text)
		if err != nil {
			return fail(i, err.Error())
		}
		was := at.Of(o.Text)
		undos = append(undos, undo{o: o, text: o.Text, did: func() { a.wrote(o, "style", at.From, was, e.Text) }})
		a.put(o, at, e.Text)
		if styleAt(o, r.Kind, at.From) == nil {
			return fail(i, "SyntaxError Style text would cause rule to disappear")
		}
		kinds[i] = r.Kind
	}
	out := []obj{}
	for i, e := range in.Edits {
		undos[i].did()
		if n := a.inline[e.StyleSheetID]; n != nil {
			out = append(out, a.inlineStyle(n))
			continue
		}
		from := at[i].From
		for k, later := range in.Edits[i+1:] {
			if was := at[i+1+k]; later.StyleSheetID == e.StyleSheetID && was.From < from {
				from += len(later.Text) - (was.To - was.From)
			}
		}
		o := a.named[e.StyleSheetID]
		if r := styleAt(o, kinds[i], from); r != nil {
			style := styleOf(o, r)
			a.p = o.p
			a.fitted(style, in.For)
			out = append(out, style)
		}
	}
	return obj{"styles": out}, nil
}

// styleAt is the rule of a kind whose declarations start at from.
func styleAt(o *openSheet, kind string, from int) *css.SourceRule {
	return ruleAt(o, func(r *css.SourceRule) bool { return r.Decls.From == from && r.Kind == kind })
}

// styleOf is the style of any rule that has one.
func styleOf(o *openSheet, r *css.SourceRule) obj {
	switch r.Kind {
	case "style", "keyframe", "position-try":
		return ruleStyle(o, r)
	}
	return described(o, r)
}

func (a *styles) setSheet(c *Call) (any, error) {
	var in struct{ StyleSheetID, Text string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if n := a.inline[in.StyleSheetID]; n != nil {
		was := n.Get("style")
		a.pageOf(n).SetInlineStyle(n, in.Text)
		a.wroteInline(n, was, in.Text)
		return nil, nil
	}
	o, err := a.sheet(in.StyleSheetID)
	if err != nil {
		return nil, err
	}
	was := o.Text
	a.put(o, css.Span{From: 0, To: len(o.Text)}, in.Text)
	a.wrote(o, "text", 0, was, in.Text)
	if u := lastPragma(o.Text, "sourceMappingURL"); u != "" {
		return obj{"sourceMapURL": u}, nil
	}
	return nil, nil
}

// headEdit is a change of what stands before the block of a rule.
type headEdit struct {
	StyleSheetID                          string      `json:"styleSheetId" need:""`
	Range                                 sourceRange `json:"range" need:""`
	Selector, KeyText, PropertyName, Text string
}

func (a *styles) setHeadOf(c *Call, kind string, text func(headEdit) string, stands func(string) bool, invalid string) (*openSheet, *css.SourceRule, error) {
	var in headEdit
	if err := c.Bind(&in); err != nil {
		return nil, nil, err
	}
	o, err := a.sheet(in.StyleSheetID)
	if err != nil {
		return nil, nil, err
	}
	at, err := in.Range.span(o.Text)
	if err != nil {
		return nil, nil, err
	}
	if !stands(text(in)) {
		return nil, nil, errors.New("SyntaxError " + invalid)
	}
	r := ruleAt(o, func(r *css.SourceRule) bool { return r.Kind == kind && r.Head == at })
	if r == nil {
		if ruleAt(o, func(r *css.SourceRule) bool { return r.Head == at && slices.Contains(stylable, r.Kind) }) != nil { // of another kind
			return nil, nil, errors.New("NotFoundError Source range didn't match existing style source range")
		}
		return nil, nil, errors.New("NotFoundError Source range didn't match existing source range")
	}
	was := at.Of(o.Text)
	a.put(o, at, text(in))
	if r = ruleAt(o, func(r *css.SourceRule) bool { return r.Kind == kind && r.Head.From == at.From }); r == nil {
		return nil, nil, errors.New("NotFoundError Source range didn't match existing source range")
	}
	a.wrote(o, kind, at.From, was, text(in))
	return o, r, nil
}

func (a *styles) setSelector(c *Call) (any, error) {
	o, r, err := a.setHeadOf(c, "style", func(e headEdit) string { return e.Selector }, selectorStands, "Selector or media text is not valid.")
	if err != nil {
		return nil, err
	}
	return obj{"selectorList": selectorList(o, r)}, nil
}

func (a *styles) setKey(c *Call) (any, error) {
	o, r, err := a.setHeadOf(c, "keyframe", func(e headEdit) string { return e.KeyText }, func(s string) bool {
		k := css.NewSource("@keyframes x { "+s+" { "+bogus+": none; } }", css.OriginAuthor, nil, nil)
		return len(k.Rules) == 1 && len(k.Rules[0].Rules) == 1 && len(k.Rules[0].Rules[0].Props) == 1
	}, "Keyframe key text is not valid.")
	if err != nil {
		return nil, err
	}
	return obj{"keyText": headValue(o, r, keyText(r.Head.Of(o.Text)))}, nil
}

func (a *styles) setPropertyName(c *Call) (any, error) {
	o, r, err := a.setHeadOf(c, "property", func(e headEdit) string { return e.PropertyName }, func(s string) bool {
		return strings.HasPrefix(s, "--") && !strings.ContainsAny(s, "{};, \t\n")
	}, "Property name text is not valid.")
	if err != nil {
		return nil, err
	}
	return obj{"propertyName": headValue(o, r, r.Head.Of(o.Text))}, nil
}

func (a *styles) setHead(kind, name string) Command {
	what := map[string]string{"media": "media", "supports": "supports rule", "scope": "scope rule", "container": "container query"}[kind]
	return a.quietly(func(c *Call) (any, error) {
		o, r, err := a.setHeadOf(c, kind, func(e headEdit) string { return e.Text }, func(s string) bool { return headStands(kind, s) }, "Selector or "+what+" text is not valid.")
		if err != nil {
			return nil, err
		}
		text := strings.TrimSpace(css.WithoutComments(r.Head.Of(o.Text)))
		q := obj{"text": text, "range": o.at(r.Head), "styleSheetId": o.id}
		switch kind {
		case "media":
			q = a.media(o, text, "mediaRule", r)
		case "supports":
			q["active"] = css.Supports == nil || css.Supports(text)
		case "container":
			q = container(q, text)
		}
		return obj{name: q}, nil
	})
}

func (a *styles) addRule(c *Call) (any, error) {
	var in struct {
		StyleSheetID string      `json:"styleSheetId" need:""`
		RuleText     string      `json:"ruleText" need:""`
		Location     sourceRange `json:"location" need:""`
		For          *int        `json:"nodeForPropertySyntaxValidation"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	o, err := a.sheet(in.StyleSheetID)
	if err != nil {
		return nil, err
	}
	at, err := in.Location.span(o.Text)
	switch {
	case err != nil:
		return nil, err
	case at.From != at.To:
		return nil, errors.New("NotFoundError Source range must be collapsed.")
	case !standsAlone(in.RuleText):
		return nil, errors.New("SyntaxError Rule text is not valid.")
	case ruleAt(o, func(r *css.SourceRule) bool { return r.Head.From < at.From && at.From < r.Body.From }) != nil:
		return nil, errors.New("NotFoundError Cannot insert rule inside rule selector.")
	}
	var around *css.SourceRule // the innermost around it
	o.src.Walk(func(r *css.SourceRule) {
		if r.Body.From <= at.From && at.From <= r.Body.To && r.Head.From < r.Body.From {
			around = r
		}
	})
	if around != nil && around.Kind != "media" {
		return nil, errors.New("NotFoundError Cannot insert rule in non-media rule.")
	}
	a.put(o, at, in.RuleText)
	r := ruleAt(o, func(r *css.SourceRule) bool {
		return r.Kind == "style" && len(r.Selectors) > 0 && r.Head.From >= at.From && r.Head.To <= at.From+len(in.RuleText)
	})
	if r == nil {
		return nil, errors.New("SyntaxError Rule text is not valid.")
	}
	a.wrote(o, "rule "+strconv.Itoa(len(o.Text)), at.From, "", in.RuleText)
	out := a.rule(o, r, o.Root)
	a.fitted(out["style"].(obj), in.For)
	return obj{"rule": out}, nil
}

// fitted is for the node that a call names, if it does.
func (a *styles) fitted(style obj, id *int) {
	var n *dom.Node
	part := ""
	if id != nil {
		n, part, _ = a.styled(*id)
	}
	fitted(a.p, style, n, part)
}

func (a *styles) create(c *Call) (any, error) {
	var in struct {
		FrameID string
		Force   bool
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	a.p = nil
	for p := range a.heard {
		if a.nodes().FrameIDOf(p.Doc) == in.FrameID {
			a.p = p
		}
	}
	if a.p == nil {
		return nil, errors.New("Frame not found")
	}
	if !in.Force {
		for _, o := range a.sheets {
			if a.ours[o.Key()] && o.p == a.p {
				return obj{"styleSheetId": o.id}, nil
			}
		}
	}
	key := a.p.AddInspectorSheet()
	if !in.Force {
		a.ours[key] = true
	}
	a.sync()
	return obj{"styleSheetId": a.by[key].id}, nil
}

// places are where the rules with a selector stand in their document.
func (a *styles) places(c *Call) (any, error) {
	var in struct{ StyleSheetID, SelectorText string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	o, err := a.sheet(in.StyleSheetID)
	if err != nil {
		return nil, err
	}
	out := []*sourceRange{}
	o.src.Walk(func(r *css.SourceRule) {
		if len(r.Selectors) == 0 {
			return
		}
		for _, s := range css.SplitTop(ruleSelector(o, r), ',') {
			if strings.TrimSpace(s) != in.SelectorText {
				continue
			}
			at := o.at(r.Head)
			if at.StartLine == 0 {
				at.StartColumn += o.Col
			}
			if at.EndLine == 0 {
				at.EndColumn += o.Col
			}
			at.StartLine, at.EndLine = at.StartLine+o.Line, at.EndLine+o.Line
			out = append(out, at)
		}
	})
	if len(out) == 0 {
		return nil, &Error{Code: invalidParams, Message: "Failed to find selector '" + in.SelectorText + "' in style sheet " + o.Address}
	}
	return obj{"ranges": out}, nil
}

var className = regexp.MustCompile(`\.(-?[_a-zA-Z\x{80}-\x{10ffff}][-\w\x{80}-\x{10ffff}]*)`)

func (a *styles) classNames(c *Call) (any, error) {
	var in struct{ StyleSheetID string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	o, err := a.sheet(in.StyleSheetID)
	if err != nil {
		return nil, err
	}
	out := []string{}
	o.src.Walk(func(r *css.SourceRule) {
		for _, s := range r.Selectors {
			for _, m := range className.FindAllStringSubmatch(css.WithoutComments(s.Of(o.Text)), -1) {
				if !slices.Contains(out, m[1]) {
					out = append(out, m[1])
				}
			}
		}
	})
	return obj{"classNames": out}, nil
}

var forcible = strings.Fields(`active hover focus focus-visible focus-within target target-current enabled disabled valid invalid user-valid user-invalid
	required optional read-only read-write in-range out-of-range visited checked indeterminate placeholder-shown autofill link open buffering stalled`)

func (a *styles) force(c *Call) (any, error) {
	var in struct {
		NodeID              int
		ForcedPseudoClasses []string
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, _, err := a.styled(in.NodeID)
	if err != nil {
		return nil, err
	}
	l := slices.DeleteFunc(in.ForcedPseudoClasses, func(s string) bool { return !slices.Contains(forcible, s) })
	if len(l) == 0 {
		delete(a.forced, n)
	} else {
		a.forced[n] = l
	}
	a.applyForced(a.p, n)
	return nil, nil
}

// applyForced gives n and what is around it the states that they are to be in: what
// something with the focus is in has :focus-within.
func (a *styles) applyForced(p *content.Page, n *dom.Node) {
	p.ForceStates(n, a.forced[n])
	was := a.above
	a.above = nil
	for f, l := range a.forced {
		if slices.Contains(l, "focus") || slices.Contains(l, "focus-within") {
			for up := f.Above(); up != nil; up = up.Above() {
				if up.Type == dom.TypeElement && !slices.Contains(a.above, up) {
					a.above = append(a.above, up)
				}
			}
		}
	}
	for _, up := range append(was, a.above...) {
		l := slices.Clone(a.forced[up])
		if slices.Contains(a.above, up) && !slices.Contains(l, "focus-within") {
			l = append(l, "focus-within")
		}
		p.ForceStates(up, l)
	}
}

func (a *styles) forceStarting(c *Call) (any, error) {
	var in struct {
		NodeID int
		Forced bool
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, part, err := a.styled(in.NodeID)
	if err != nil {
		return nil, err
	}
	was := a.starting[n]
	if slices.Contains(was, part) == in.Forced {
		return nil, nil
	}
	now := slices.DeleteFunc(slices.Clone(was), func(s string) bool { return s == part })
	if in.Forced {
		now = append(now, part)
	}
	if a.starting[n] = now; len(now) == 0 {
		delete(a.starting, n)
	}
	a.p.ForceStarting(n, now)
	return nil, nil
}

func (a *styles) forcePlace(c *Call) (any, error) {
	var in struct {
		NodeID int
		Index  *int
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, part, err := a.styled(in.NodeID)
	if err != nil {
		return nil, err
	}
	if in.Index != nil && *in.Index < 0 {
		return nil, invalid("Index must be non-negative")
	}
	at := -1
	if in.Index != nil {
		at = *in.Index
	}
	if part != "" || n.PlacedAt() == at {
		return nil, nil
	}
	if a.placed[n] = true; at < 0 {
		delete(a.placed, n)
	}
	a.p.ForcePlace(n, at)
	return nil, nil
}

// restore ends the forced states.
func (a *styles) restore() {
	if a.s.page == nil {
		return
	}
	l := a.forced
	for n := range a.placed {
		a.pageOf(n).ForcePlace(n, -1)
	}
	a.placed = map[*dom.Node]bool{}
	for n := range a.starting {
		a.pageOf(n).ForceStarting(n, nil)
	}
	a.starting = map[*dom.Node][]string{}
	a.forced = map[*dom.Node][]string{}
	for n := range l {
		a.applyForced(a.pageOf(n), n)
	}
}

func (a *styles) setEffective(c *Call) (any, error) {
	var in struct {
		NodeID              int
		PropertyName, Value string
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, part, err := a.styled(in.NodeID)
	if err != nil {
		return nil, err
	}
	if part != "" {
		return nil, errors.New("Elements is pseudo")
	}
	name := in.PropertyName
	if !strings.HasPrefix(name, "--") {
		if name = js.CanonicalProperty(name); name == "" {
			return nil, errors.New("Invalid property name")
		}
	}
	// The last declaration that sets it, which an important one is before others.
	find := func(props []css.SourceProp) (at int, important bool) {
		at = -1
		for i, p := range props {
			if p.Off || !p.OK || important && !p.Important {
				continue
			}
			if is := js.CanonicalProperty(p.Name); is == name || p.Name == name || slices.Contains(js.ShorthandParts(is), name) {
				at, important = i, p.Important
			}
		}
		return at, important
	}
	text := n.Get("style")
	inline := css.ReadDecls(text)
	at, important := find(inline)
	var o *openSheet
	var rule *css.SourceRule
	own, _ := a.inspector().For(n)
	for _, m := range slices.Backward(own) {
		if isAgent(m) {
			break
		}
		if i, strong := find(m.Rule.Props); i >= 0 && (at < 0 || strong && !important) {
			o, rule, at, important = a.sheetOf(m.Rule), m.Rule, i, strong
		}
	}
	props, body := inline, css.Span{From: 0, To: len(text)}
	if rule != nil {
		props, body, text = rule.Props, rule.Decls, o.Text
	}
	var with string
	where := css.Span{From: body.To, To: body.To}
	if at < 0 {
		with = "\n" + name + ": " + in.Value + ";"
		if s := strings.TrimSpace(body.Of(text)); s != "" && !strings.HasSuffix(s, ";") {
			with = ";" + with
		}
	} else {
		p := props[at]
		value := in.Value
		if p.Name != name {
			long := js.Longhands(p.Name, strings.TrimSpace(strings.Split(p.Value, "!")[0]))
			for i := range long {
				if long[i].Name == name {
					long[i].Value = in.Value
				}
			}
			if s := js.ShorthandOf(js.CanonicalProperty(p.Name), long); s != "" {
				value = s
			} else {
				value = strings.TrimSpace(strings.Split(p.Value, "!")[0])
			}
		}
		where, with = p.At, p.Name+": "+plain(value, p.Important)+";"
	}
	if rule == nil {
		now := text[:where.From] + with + text[where.To:]
		a.p.SetInlineStyle(n, now)
		a.wroteInline(n, text, now)
		a.s.Event("CSS.styleSheetChanged", map[string]any{"styleSheetId": a.inlineID(n)})
	} else {
		was := where.Of(o.Text)
		a.put(o, where, with)
		a.wrote(o, "style", where.From, was, with)
	}
	return nil, nil
}

func (a *styles) fonts(c *Call) (any, error) {
	n, _, err := a.node(c)
	if err != nil {
		return nil, err
	}
	out := []obj{}
	for _, f := range a.p.UsedFonts(n) {
		out = append(out, obj{"familyName": f.Family, "postScriptName": f.PostScript, "isCustomFont": f.Web, "glyphCount": f.Glyphs})
	}
	return obj{"fonts": out}, nil
}

func (a *styles) backgrounds(c *Call) (any, error) {
	n, _, err := a.node(c)
	if err != nil {
		return nil, err
	}
	out := obj{"computedFontSize": a.p.ComputedStyle(n, "font-size"), "computedFontWeight": a.p.ComputedStyle(n, "font-weight")}
	var l []string
	for _, b := range a.nodes().behind(a.p, n) {
		l = append(l, css.RGBText(b))
	}
	if l != nil {
		out["backgroundColors"] = l
	}
	return out, nil
}

func (a *styles) resolve(c *Call) (any, error) {
	var in struct {
		NodeID       int
		Values       []string
		PropertyName string
		PseudoType   string
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, _, err := a.styled(in.NodeID)
	if err != nil {
		return nil, err
	}
	if part := in.PseudoType; part != "" {
		i := slices.IndexFunc(pseudos, func(x [2]string) bool { return x[0] == part })
		switch {
		case i < 0 && !slices.Contains(rarePseudos, part):
			return nil, invalid("Invalid pseudoType")
		case i < 0 || !a.p.HasPart(n, pseudos[i][1]):
			return nil, errors.New("Could not retrieve pseudo element.")
		}
	}
	if name := in.PropertyName; name != "" && !strings.HasPrefix(name, "--") && js.CanonicalProperty(name) == "" {
		return nil, errors.New("Could not resolve property name.")
	}
	if in.PropertyName != "" && js.ShorthandParts(js.CanonicalProperty(in.PropertyName)) != nil {
		return nil, errors.New("Property name must be a longhand property.")
	}
	out := []string{}
	for _, v := range in.Values {
		out = append(out, a.p.ResolveValue(n, in.PropertyName, v))
	}
	return obj{"results": out}, nil
}

// rarePseudos are the pseudo-elements that the protocol has besides pseudos.
var rarePseudos = strings.Fields(`expand-icon interest-button first-line-inherited input-list-button view-transition view-transition-group
	view-transition-image-pair view-transition-group-children view-transition-old view-transition-new picker select-listbox permission-icon
	overscroll-area-parent skeleton`)

func setBy(props [][2]string) obj {
	l := []declaration{}
	for _, p := range props {
		l = append(l, declaration{Name: p[0], Value: p[1]})
	}
	return obj{"cssProperties": l, "shorthandEntries": []obj{}}
}

func (a *styles) animated(c *Call) (any, error) {
	n, _, err := a.node(c)
	if err != nil {
		return nil, err
	}
	of := func(n *dom.Node) (l []obj, transitions obj) {
		moves, turns := a.p.AnimatedStyles(n)
		l = []obj{}
		for _, m := range moves {
			e := obj{"style": setBy(m.Props)}
			if m.Name != "" {
				e["name"] = m.Name
			}
			l = append(l, e)
		}
		return l, setBy(turns)
	}
	out := obj{}
	out["animationStyles"], out["transitionsStyle"] = of(n)
	inherited := []obj{}
	for up := n.Above(); up != nil; up = up.Above() {
		if up.Type != dom.TypeElement {
			continue
		}
		l, turns := of(up)
		e := obj{"animationStyles": l}
		if len(turns["cssProperties"].([]declaration)) > 0 {
			e["transitionsStyle"] = turns
		}
		inherited = append(inherited, e)
	}
	out["inherited"] = inherited
	return out, nil
}

// The properties that the client watches, as display for the marks at grids in the tree.

func (a *styles) trackComputed(c *Call) (any, error) {
	var in struct {
		PropertiesToTrack []struct{ Name, Value string }
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	a.watched, a.seen, a.styledAt = nil, nil, 0
	if len(in.PropertiesToTrack) == 0 {
		if a.asked != nil {
			a.asked(obj{"nodeIds": []int{}}, nil)
			a.asked = nil
		}
		return nil, nil
	}
	for _, p := range in.PropertiesToTrack {
		a.watched = append(a.watched, [2]string{p.Name, p.Value})
	}
	a.look(a.p)
	return nil, nil
}

// look finds the elements with a watched value, and gives those of which that changed.
func (a *styles) look(p *content.Page) (changed []*dom.Node) {
	now := map[*dom.Node]string{}
	p.Doc.WalkShadow(func(n *dom.Node) {
		if n.Type != dom.TypeElement {
			return
		}
		has := ""
		for _, w := range a.watched {
			if p.ComputedValue(n, w[0]) == w[1] {
				has += w[0] + ":" + w[1] + ";"
			}
		}
		if has != a.seen[n] {
			changed = append(changed, n)
		}
		if has != "" {
			now[n] = has
		}
	})
	a.seen, a.styledAt = now, p.Styled()
	return changed
}

// takeComputed answers when there is something to tell.
func (a *styles) takeComputed(c *Call) (any, error) {
	if a.watched == nil {
		return nil, errors.New("No computed styles are being tracked right now.")
	}
	if a.asked != nil {
		return nil, errors.New("A previous request has not been resolved yet.")
	}
	a.p.RefreshStylesIfDue()
	if ids := a.changedIDs(); len(ids) > 0 {
		return obj{"nodeIds": ids}, nil
	}
	a.asked = c.Later()
	return nil, nil
}

func (a *styles) changedIDs() []int {
	ids := []int{}
	if a.s.page != nil && a.styledAt != a.s.page.Styled() {
		for _, n := range a.look(a.s.page) {
			if id := a.nodes().Known(n); id != 0 {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// trackNode has the client told of updates of the style of one node.
func (a *styles) trackNode(c *Call) (any, error) {
	var in struct{ NodeID int }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if a.told = in.NodeID; a.told != 0 {
		if n := a.nodes().Node(a.told); n != nil {
			if p := a.nodes().Page(n); p != nil {
				a.toldSeen, _ = p.SeeStyle(n, content.StyleSeen{})
			}
		}
	}
	return nil, nil
}

// restyled is called in the middle of finding the styles of p.
func (a *styles) restyled(p *content.Page) {
	if a.told != 0 {
		if n := a.nodes().Node(a.told); n != nil && a.nodes().Page(n) == p {
			now, fresh := p.SeeStyle(n, a.toldSeen)
			a.toldSeen = now
			if id := a.told; fresh && !a.telling {
				a.telling = true
				tell := func() {
					if a.telling = false; a.on && a.told == id {
						a.s.Event("CSS.computedStyleUpdated", obj{"nodeId": id})
					}
				}
				if p.Runtime != nil {
					p.Runtime.After(50*time.Millisecond, tell)
				} else {
					a.s.target.Do(func(*content.Page) { tell() })
				}
			}
		}
	}
	if a.asked != nil && !a.looks {
		a.looks = true
		a.s.target.Do(func(*content.Page) {
			a.looks = false
			if a.asked == nil || a.s.over {
				return
			}
			if ids := a.changedIDs(); len(ids) > 0 {
				a.asked(obj{"nodeIds": ids}, nil)
				a.asked = nil
			}
		})
	}
}

// Which rules are used, for the panel Coverage.

func (a *styles) use(l []css.Matched) {
	for _, m := range l {
		for r := m.Rule; r != nil; r = r.Up {
			if _, known := a.used[r]; !known {
				a.used[r] = false
			}
		}
	}
}

func (a *styles) startUsage(c *Call) (any, error) {
	a.track, a.used = true, map[*css.SourceRule]bool{}
	return nil, nil
}

func (a *styles) usage() []obj {
	for p := range a.heard {
		if a.nodes().Page(p.Doc) != p {
			continue
		}
		a.p = p
		in := a.inspector()
		p.Doc.WalkShadow(func(n *dom.Node) {
			if n.Type == dom.TypeElement {
				own, parts := in.For(n)
				a.use(own)
				for _, l := range parts {
					a.use(l)
				}
			}
		})
	}
	out := []obj{}
	for _, o := range a.sheets {
		o.src.Walk(func(r *css.SourceRule) {
			if told, is := a.used[r]; !is || told {
				return
			}
			a.used[r] = true
			end := r.Body.To + 1
			switch {
			case r.Kind != "style" && r.Kind != "keyframe":
				end = r.Head.To + 1
			case len(r.Selectors) == 0:
				end = r.Decls.To
			case len(r.Rules) > 0 && len(r.Props) == 0:
				end = r.Head.To + 1
			case len(r.Rules) > 0:
				end = r.Decls.To
			}
			out = append(out, obj{"styleSheetId": o.id, "startOffset": units(o.Text[:r.Head.From]), "endOffset": units(o.Text[:min(end, len(o.Text))]), "used": true})
		})
	}
	return out
}

func (a *styles) takeUsage(c *Call) (any, error) {
	if !a.track {
		return nil, errors.New("CSS rule usage tracking is not enabled")
	}
	return obj{"coverage": a.usage(), "timestamp": float64(time.Since(usageFrom).Microseconds()) / 1e6}, nil
}

func (a *styles) stopUsage(c *Call) (any, error) {
	if !a.track {
		return nil, errors.New("CSS rule usage tracking is not enabled")
	}
	l := a.usage()
	a.track, a.used = false, nil
	return obj{"ruleUsage": l}, nil
}

var usageFrom = time.Now()
