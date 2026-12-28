package css

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
)

// keyframes is what a @keyframes rule holds.
type keyframes struct {
	name   string
	frames []keyframe // from the start on
}

type keyframe struct {
	at    float64
	decls []Decl
	rest  []Decl // for properties that are not among the animatables
	ease  Ease
	eased bool // it has a timing function of its own
	adds  string
}

// Keyframes are those of an animation that no style sheet has.
type Keyframes struct {
	keyframes
	text []KeyframeText
}

// KeyframeText is one of them: the declarations at a part of the time from 0 to
// 1, and the timing function up to the next.
type KeyframeText struct {
	At          float64
	Decls, Ease string
	Adds        string // see Frame.Adds
}

// NewKeyframes reads frames, which are in order. No two may have one name.
func NewKeyframes(name string, frames []KeyframeText) *Keyframes {
	k := &Keyframes{keyframes{name: name}, frames}
	order := 0
	for _, t := range frames {
		var rest []Decl
		f := keyframe{at: t.At, decls: parseDeclsRest(t.Decls, &order, &rest, false), adds: t.Adds}
		f.rest = restDecls(f.decls, rest)
		for i := range f.decls {
			f.decls[i].Important = false
		}
		f.ease, f.eased = parseEase(t.Ease)
		k.frames = append(k.frames, f)
	}
	return k
}

// Same reports whether k was made of frames.
func (k *Keyframes) Same(frames []KeyframeText) bool { return slices.Equal(k.text, frames) }

// Covers reports whether k sets all that o sets.
func (k *Keyframes) Covers(o *Keyframes) bool {
	for i := range animatables {
		if name := animatables[i].name; o.sets(name) && !k.sets(name) {
			return false
		}
	}
	return true
}

func (k *keyframes) sets(prop string) bool {
	return slices.ContainsFunc(k.frames, func(f keyframe) bool {
		return slices.ContainsFunc(f.decls, func(d Decl) bool { return covers(d.Prop, prop) })
	})
}

// KeyframesName is the name in the prelude of @keyframes: an identifier, or any
// string but an empty one. ok is false if the rule isn't one.
func KeyframesName(prelude string) (name string, ok bool) {
	s := strings.TrimSpace(prelude)
	if s == "" {
		return "", false
	}
	if s[0] == '"' || s[0] == '\'' {
		end := skipString(s, 0)
		if end != len(s) || s[end-1] != s[0] || end < 3 {
			return "", false
		}
		return unescape(s[1 : end-1]), true
	}
	p := &selParser{s: s}
	if name = p.ident(); name == "" || p.i < len(s) {
		return "", false
	}
	switch strings.ToLower(name) {
	case "none", "initial", "inherit", "unset", "revert", "revert-layer", "revert-rule", "default":
		return "", false
	}
	return name, true
}

// PlainBody is the body of a rule without its important declarations.
func PlainBody(body string) string {
	if !strings.Contains(body, "!") {
		return body
	}
	var out []string
	for _, d := range splitSemi(body) {
		if i := strings.LastIndexByte(d, '!'); i >= 0 && strings.EqualFold(strings.TrimSpace(d[i+1:]), "important") {
			continue
		}
		out = append(out, strings.TrimSpace(d))
	}
	return strings.Join(out, "; ")
}

func parseKeyframes(name, body string, order *int) *keyframes {
	name, _ = KeyframesName(name)
	k := &keyframes{name: name}
	for i := 0; i < len(body); {
		j := strings.IndexByte(body[i:], '{')
		if j < 0 {
			break
		}
		inner, after := readBlock(body, i+j)
		decls, rest := parseRule(inner, order)
		f := keyframe{}
		for n := range decls {
			decls[n].Important = false
			if decls[n].Prop == "animation-timing-function" {
				f.ease, f.eased = parseEase(decls[n].Value)
			} else if decls[n].Prop == "animation-composition" {
				f.adds = strings.ToLower(strings.TrimSpace(decls[n].Value))
			}
		}
		f.decls = slices.DeleteFunc(decls, func(d Decl) bool {
			return strings.HasPrefix(d.Prop, "animation-") || strings.HasPrefix(d.Prop, "transition-")
		})
		f.rest = restDecls(f.decls, rest)
		for _, at := range strings.Split(body[i:i+j], ",") {
			switch at = strings.ToLower(strings.TrimSpace(at)); at {
			case "from":
				f.at = 0
			case "to":
				f.at = 1
			default:
				v, err := strconv.ParseFloat(strings.TrimSuffix(at, "%"), 64)
				if err != nil || !strings.HasSuffix(at, "%") || v < 0 || v > 100 {
					continue
				}
				f.at = v / 100
			}
			k.frames = append(k.frames, f)
		}
		i = after
	}
	slices.SortStableFunc(k.frames, func(a, b keyframe) int { return cmp.Compare(a.at, b.at) })
	return k
}

// Frame is a keyframe of an animation, for one element.
type Frame struct {
	At    float64  // from 0 to 1
	Style *Style   // of the element there
	Props []string // that the keyframe sets
	Rest  []Decl   // of other properties, see Step.RestValue
	Ease  Ease     // up to the next one
	Eased bool     // Ease is the keyframe's own, not the animation's
	Adds  string   // add, accumulate or replace; "": as the animation says

	said map[string]string // computed values of the Rest
}

// stepFrames are the frames of an animation an element has had.
type stepFrames struct {
	pseudo string
	name   string
	base   *Style
	sheets uint32
	frames []Frame
}

// Step is an element whose style may be animated. Old and New are what the
// rules gave and give it, and Shown is what it has shown. Old and Shown are
// nil if it had no style.
type Step struct {
	Node            *dom.Node
	Pseudo          string // ::before or ::after, if it is that of Node
	Old, Shown, New *Style
	Hidden          bool // it is in something with display: none

	// Below is what the animations before this one make of what no Style has a
	// place for, and Moved what all do of custom properties, for the var() of
	// others.
	Below, Moved map[string]string

	s      *Styler
	rec    *record
	parent *Style
	starts []startingPart
}

// Frames are the keyframes of the animation name, or nil if there are none.
func (st Step) Frames(name string) []Frame {
	return st.framesOf(name, func() *keyframes { return st.keyframes(name) })
}

func (st Step) keyframes(name string) (from *keyframes) {
	for _, of := range []*Styler{st.s, st.s.outer, st.rec.shadow} { // :host may use what is inside
		if of == nil || from != nil {
			continue
		}
		for _, c := range of.rs.frames { // the last one counts
			if c.r.frames.name == name && (c.media < 0 || of.mediaOn[c.media]) {
				from = c.r.frames
			}
		}
	}
	return from
}

// FramesOf are those of k.
func (st Step) FramesOf(k *Keyframes) []Frame {
	return st.framesOf(k.name, func() *keyframes { return &k.keyframes })
}

func (st Step) framesOf(name string, find func() *keyframes) []Frame {
	s := st.s
	for i := range st.rec.frames {
		if f := &st.rec.frames[i]; f.pseudo == st.Pseudo && f.name == name && f.base == st.New && f.sheets == s.sheets {
			return f.frames
		}
	}
	from := find()
	var out []Frame
	if from != nil {
		for _, k := range from.frames {
			f := Frame{At: k.at, Style: s.frameStyle(st, k.decls), Ease: k.ease, Eased: k.eased, Adds: k.adds, Rest: k.rest, said: map[string]string{}}
			f.Style.animated = k.rest
			for i := range animatables {
				if slices.ContainsFunc(k.decls, func(d Decl) bool { return covers(d.Prop, animatables[i].name) }) {
					f.Props = append(f.Props, animatables[i].name)
				}
			}
			out = append(out, f)
		}
	}
	st.rec.frames = slices.DeleteFunc(st.rec.frames, func(f stepFrames) bool { return f.pseudo == st.Pseudo && (f.name == name || f.base != st.New) })
	st.rec.frames = append(st.rec.frames, stepFrames{st.Pseudo, name, st.New, s.sheets, out})
	return out
}

// frameStyle is the style of an element with the declarations of a keyframe,
// which beat all but the important ones.
func (s *Styler) frameStyle(st Step, decls []Decl) *Style {
	n := st.Node
	parent := st.parent
	if parent == nil {
		parent = s.rs.initial(s.on)
	}
	s.hits = s.hits[:0]
	idx, part := &s.rs.main, 0
	switch st.Pseudo {
	case "::before":
		idx, part = &s.rs.before, 1
	case "::after":
		idx, part = &s.rs.after, 2
	case "::backdrop":
		idx, part = &s.rs.backdrop, -1
	}
	s.match(idx, n, nil)
	if part >= 0 {
		s.reach(n, st.rec, part)
	}
	rules := make([]*Rule, 0, len(s.hits)+1)
	for _, c := range s.hits {
		rules = append(rules, c.r)
	}
	rules = append(rules, &Rule{ruleText: &ruleText{Decls: decls, Spec: [3]int{0xffff, 0xffff, 0xffff}}, Origin: OriginOuter, place: unlayered})
	root := s.rootFont
	if n.Parent != nil && n.Parent.Type == dom.TypeDocument {
		root = s.on.medium()
	}
	return computeStyle(n, parent, rules, strings.TrimPrefix(st.Pseudo, "::"), s.on, root, s.remCache, s.units)
}

// Tick makes the next Update ask Animate again for the style of n.
func (s *Styler) Tick(n *dom.Node) {
	if rec, _ := n.StyleRec.(*record); rec != nil && rec.style != nil {
		rec.tick = true
		n.MarkStyle(0)
	}
}

// Base is what the rules give n, whatever it shows.
func (s *Styler) Base(n *dom.Node) *Style {
	if rec, _ := n.StyleRec.(*record); rec != nil {
		return rec.base
	}
	return nil
}

// turnedFrom reports whether st only differs in its transform from old, as far
// as layout goes, and both have one.
func (st *Style) turnedFrom(old *Style) bool {
	if old == nil || st.Transform == old.Transform && st.TransformOrigin == old.TransformOrigin || !st.hasTransform() || !old.hasTransform() || !st.bakedEqual(old) {
		return false
	}
	c := *old
	c.Transform, c.TransformOrigin = st.Transform, st.TransformOrigin
	return st.LayoutEqual(&c)
}

// recolors reports whether only the text right in n has the color of its style
// st in a layout. Its lines, markers and anonymous boxes, and the insides of
// controls and pictures, have it too.
func recolors(n *dom.Node, st *Style) bool {
	switch n.Tag {
	case "input", "textarea", "select", "img", "ruby", "meter", "progress", "video", "audio":
		return false
	}
	return n.NS == "" && st.Display != "list-item" && !strings.Contains(st.Display, "table") && (st.Decoration.Lines == 0 || st.Decoration.HasColor)
}

// Pseudos are the pseudo-elements that move by themselves.
var Pseudos = [...]string{"::before", "::after", "::backdrop"}

// Part is the style of a pseudo-element of what has st, or st itself for "".
func (st *Style) Part(pseudo string) *Style {
	switch {
	case st == nil:
		return nil
	case pseudo == "::before":
		return st.Before
	case pseudo == "::after":
		return st.After
	case pseudo == "::backdrop":
		return st.Behind
	}
	return st
}

// Moves reports whether an element or a pseudo-element of it has transitions
// or animations.
func (st *Style) Moves() bool {
	return st.Motion != nil || st.Before != nil && st.Before.Motion != nil || st.After != nil && st.After.Motion != nil || st.Behind != nil && st.Behind.Motion != nil
}

// animateParts asks Animate for the pseudo-elements of an element that shows
// shown, and returns what it shows with them.
func (s *Styler) animateParts(st Step, shown *Style) *Style {
	base := st.New
	for _, pseudo := range Pseudos {
		now := base.Part(pseudo)
		if now == nil {
			continue
		}
		old, was := st.Old.Part(pseudo), st.Shown.Part(pseudo)
		for _, from := range st.starts {
			if from.pseudo == pseudo {
				old, was = from.style, from.style
			}
		}
		part := s.Animate(Step{Node: st.Node, Pseudo: pseudo, Old: old, Shown: was, New: now, Hidden: st.Hidden, s: s, rec: st.rec, parent: shown})
		if part == now {
			continue
		}
		if shown == base {
			c := *base
			shown = &c
		}
		switch pseudo {
		case "::before":
			shown.Before = part
		case "::after":
			shown.After = part
		case "::backdrop":
			shown.Behind = part
		}
	}
	return shown
}

// turned reports whether the layout of n can stay, or be patched as
// s.res.Turned says, when it goes from old to st.
func (s *Styler) turned(n *dom.Node, old, st *Style) bool {
	if old == nil || (old.Before == nil) != (st.Before == nil) || (old.After == nil) != (st.After == nil) || (old.Behind == nil) != (st.Behind == nil) {
		return false
	}
	inPicture := n.NS == "svg" && !strings.EqualFold(n.Tag, "svg") // which has no boxes
	if inPicture {
		s.res.Drawn = append(s.res.Drawn, n)
		return true
	}
	var moves, colors []Move
	drawn := false
	fits := func(pseudo string, old, st, a, b *Style) bool {
		if !a.SVG.equal(b.SVG) || n.NS == "svg" && a.Color != b.Color { // only pictures have these
			drawn = n.NS == "svg"
			c := *a
			if c.SVG = b.SVG; drawn {
				c.Color = b.Color
			}
			a = &c
		}
		if a.Color != b.Color {
			if !recolors(n, b) {
				return false
			}
			colors = append(colors, Move{n, pseudo, old, st})
			c := *a
			c.Color = b.Color
			a = &c
		}
		if b.LayoutEqual(a) && b.bakedEqual(a) {
			if !b.SameLayer(a) {
				moves = append(moves, Move{n, pseudo, old, st})
			}
			return true
		}
		if b.turnedFrom(a) {
			moves = append(moves, Move{n, pseudo, old, st})
			return true
		}
		return false
	}
	a, b := old, st
	if st.Before != old.Before || st.After != old.After || st.Behind != old.Behind {
		x, y := *old, *st
		x.Before, x.After, x.Behind, y.Before, y.After, y.Behind = nil, nil, nil, nil, nil, nil
		a, b = &x, &y
	}
	if !fits("", old, st, a, b) {
		return false
	}
	for _, pseudo := range Pseudos {
		if a, b := old.Part(pseudo), st.Part(pseudo); a != b && !fits(pseudo, a, b, a, b) {
			return false
		}
	}
	if drawn {
		s.res.Drawn = append(s.res.Drawn, n)
	}
	s.res.Turned, s.res.Recolored = append(s.res.Turned, moves...), append(s.res.Recolored, colors...)
	return true
}

// SameLayer reports whether an element with style a is painted at the same
// place among others as with b.
func (a *Style) SameLayer(b *Style) bool {
	return (a.Opacity < 1) == (b.Opacity < 1) && a.HasZIndex == b.HasZIndex && a.ZIndex == b.ZIndex && a.Isolated == b.Isolated
}

func (st *Style) hasTransform() bool { return st.Transform != "" && st.Transform != "none" }
