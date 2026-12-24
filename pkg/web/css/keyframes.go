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
	ease  Ease
	eased bool // it has a timing function of its own
}

func parseKeyframes(name, body string, order *int) *keyframes {
	k := &keyframes{name: strings.Trim(strings.TrimSpace(name), `"'`)}
	for i := 0; i < len(body); {
		j := strings.IndexByte(body[i:], '{')
		if j < 0 {
			break
		}
		inner, after := readBlock(body, i+j)
		decls := parseDecls(inner, order)
		f := keyframe{}
		for n := range decls {
			decls[n].Important = false
			if decls[n].Prop == "animation-timing-function" {
				f.ease, f.eased = parseEase(decls[n].Value)
			}
		}
		f.decls = slices.DeleteFunc(decls, func(d Decl) bool {
			return strings.HasPrefix(d.Prop, "animation-") || strings.HasPrefix(d.Prop, "transition-")
		})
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
	Ease  Ease     // up to the next one
	Eased bool     // Ease is the keyframe's own, not the animation's
}

// stepFrames are the frames of an animation an element has had.
type stepFrames struct {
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
	Old, Shown, New *Style
	Hidden          bool // it is in something with display: none

	s      *Styler
	rec    *record
	parent *Style
}

// Frames are the keyframes of the animation name, or nil if there are none.
func (st Step) Frames(name string) []Frame {
	s := st.s
	for i := range st.rec.frames {
		if f := &st.rec.frames[i]; f.name == name && f.base == st.New && f.sheets == s.sheets {
			return f.frames
		}
	}
	var from *keyframes
	for _, of := range []*Styler{s, s.outer, st.rec.shadow} { // :host may use what is inside
		if of == nil || from != nil {
			continue
		}
		for _, c := range of.rs.frames { // the last one counts
			if c.r.frames.name == name && (c.media < 0 || of.mediaOn[c.media]) {
				from = c.r.frames
			}
		}
	}
	var out []Frame
	if from != nil {
		for _, k := range from.frames {
			f := Frame{At: k.at, Style: s.frameStyle(st, k.decls), Ease: k.ease, Eased: k.eased}
			for i := range animatables {
				if slices.ContainsFunc(k.decls, func(d Decl) bool { return covers(d.Prop, animatables[i].name) }) {
					f.Props = append(f.Props, animatables[i].name)
				}
			}
			out = append(out, f)
		}
	}
	st.rec.frames = slices.DeleteFunc(st.rec.frames, func(f stepFrames) bool { return f.name == name || f.base != st.New })
	st.rec.frames = append(st.rec.frames, stepFrames{name, st.New, s.sheets, out})
	return out
}

// frameStyle is the style of an element with the declarations of a keyframe,
// which beat all but the important ones.
func (s *Styler) frameStyle(st Step, decls []Decl) *Style {
	n := st.Node
	parent := st.parent
	if parent == nil {
		parent = Initial()
	}
	s.hits = s.hits[:0]
	s.match(&s.rs.main, n, nil)
	s.reach(n, st.rec, 0)
	rules := make([]*Rule, 0, len(s.hits)+1)
	for _, c := range s.hits {
		rules = append(rules, c.r)
	}
	rules = append(rules, &Rule{Decls: decls, Origin: OriginOuter, Spec: [3]int{0xffff, 0xffff, 0xffff}, place: unlayered})
	root := s.rootFont
	if n.Parent != nil && n.Parent.Type == dom.TypeDocument {
		root = RootFontSize
	}
	return computeStyle(n, parent, rules, "", s.dark, root, s.remCache)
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

func (st *Style) hasTransform() bool { return st.Transform != "" && st.Transform != "none" }
