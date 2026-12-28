package layout

import (
	"image"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

const (
	atomWord   = iota
	atomSpace  // white space, where a line can break
	atomBreak  // the line ends here
	atomChance // the line can end here (<wbr>)
	atomGap    // the padding and margin of an inline element
	atomImage
	atomBox
	atomFloat // goes to a side of the line it is met on, or of the next
)

// atom is a piece of a line that doesn't break inside.
type atom struct {
	kind    int
	text    string
	st      *css.Style
	img     image.Image
	box     *Box
	w, h    float64
	face    *skia.Face
	advance float64
	node    *dom.Node

	wrap bool // lines may break around it: white-space isn't nowrap or pre
	upright
	margin [4]float64 // of a picture

	apart  bool    // a line can break before it, between two elements
	keep   bool    // a space that white-space keeps
	tab    float64 // of a tab: how far apart the places are that it goes to
	brk    bool    // a line can break before it, inside a word
	shy    bool    // and it ends with a hyphen then
	shuts  bool    // of a gap: it's where an element ends
	opens  bool    // of a box: a nowrap element in text that wraps starts with it
	closes bool    // and ends with it
	clone  int8    // of a gap: 1 if it comes again after every break until one with -1
	tail   float64 // and how wide that one is
	level  uint8   // odd: it runs to the left (UAX #9)
}

func (a *atom) width() float64 {
	if a.kind == atomImage || a.kind == atomBox {
		return a.w
	}
	return a.advance
}

// wraps reports whether lines may break around n, as its parent says.
func (e *engine) wraps(n *dom.Node) bool {
	st := e.style(parent(n))
	return st == nil || st.WhiteSpace != "nowrap" && st.WhiteSpace != "pre"
}

// startsBefore reports whether there is an element's start right before atoms[i].
func startsBefore(atoms []atom, i int) bool {
	for i--; i >= 0 && (atoms[i].kind == atomGap || atoms[i].kind == atomFloat); i-- {
		if atoms[i].kind == atomGap && !atoms[i].shuts {
			return true
		}
	}
	return false
}

// firstThing is what atoms begin with, if that is a box.
func firstThing(atoms []atom) *atom {
	for i := range atoms {
		if k := atoms[i].kind; k != atomGap && k != atomFloat {
			return boxed(&atoms[i])
		}
	}
	return nil
}

// lastThing is what atoms end with, if that is a box.
func lastThing(atoms []atom) *atom {
	for i := range slices.Backward(atoms) {
		if k := atoms[i].kind; k != atomGap && k != atomFloat {
			return boxed(&atoms[i])
		}
	}
	return nil
}

func boxed(a *atom) *atom {
	if a.kind == atomImage || a.kind == atomBox {
		return a
	}
	return nil
}

// canBreak reports whether a line can end before atoms[i].
func canBreak(atoms []atom, i int) bool {
	if i == 0 {
		return false
	}
	a := &atoms[i]
	if a.kind == atomFloat {
		return false
	}
	next := i
	i--
	for i > 0 && atoms[i].kind == atomFloat {
		i--
	}
	p := &atoms[i]
	// An element that starts here goes to the next line with what is in it.
	if a.kind == atomGap && !a.shuts && p.kind != atomSpace && p.kind != atomChance && p.kind != atomBreak {
		if startsBefore(atoms, next) {
			return false
		}
		for next++; next < len(atoms) && (atoms[next].kind == atomGap || atoms[next].kind == atomFloat); next++ {
		}
		if next == len(atoms) {
			return false
		}
		if n := &atoms[next]; (n.brk && !n.shy) || n.apart || n.kind == atomImage || n.kind == atomBox {
			a = n
		}
	} else if a.kind != atomGap && !a.shy && startsBefore(atoms, next) {
		return false
	}
	if a.opens && p.kind != atomBreak && p.kind != atomSpace {
		return true
	}
	if a.kind == atomWord || a.kind == atomImage || a.kind == atomBox {
		q := i
		for q > 0 && atoms[q].kind == atomGap && atoms[q].shuts {
			q--
		}
		if atoms[q].closes {
			return !strings.ContainsAny(a.text[:min(1, len(a.text))], ",.;:!?)]}/\"'")
		}
	}
	switch {
	case p.kind == atomBreak || a.apart:
		return true
	case a.kind == atomSpace || a.kind == atomBreak || a.kind == atomChance:
		return false // spaces stay on the line, and may stick out
	case p.kind == atomSpace || p.kind == atomChance:
		return p.wrap
	case a.brk || a.kind == atomImage || a.kind == atomBox:
		return a.wrap
	case p.kind == atomImage || p.kind == atomBox:
		return p.wrap
	}
	return false
}

// clusterWidth is the width of atoms[i] and what can't be parted from it.
func clusterWidth(atoms []atom, i int) float64 {
	w, spaces := atoms[i].width(), 0.0 // the spaces at the end stick out
	space := false                     // it ends with one that takes in the next
	for j := i + 1; j < len(atoms); j++ {
		if atoms[j].kind == atomFloat {
			continue
		}
		if a := &atoms[j]; a.kind == atomBreak || a.kind == atomChance || a.kind == atomSpace && a.wrap || canBreak(atoms, j) {
			if a.shy && a.brk {
				_, long := hyphen(a.face)
				return w - spaces + long
			}
			break
		}
		switch a := &atoms[j]; {
		case a.kind == atomSpace && !a.keep:
			if space {
				continue
			}
			spaces += a.width()
			space = true
		case a.kind != atomGap:
			spaces, space = 0, false
		}
		w += atoms[j].width()
	}
	return w - spaces
}

// closing is how much of tail, the ends of the elements that are open, is in
// the cluster at i.
func closing(atoms []atom, i int, tail float64) (w float64) {
	if tail == 0 {
		return 0
	}
	depth := 0
	for j := i + 1; j < len(atoms) && !canBreak(atoms, j); j++ {
		if depth += int(atoms[j].clone); atoms[j].clone < 0 && depth < 0 {
			w += atoms[j].advance
			depth = 0
		}
	}
	return min(w, tail)
}

// hyphen is what a line that ends at a soft hyphen shows, and how long that is.
func hyphen(face *skia.Face) (string, float64) { return "-", face.Measure("-") }

// intrinsicInlineWidth is how wide nodes are if lines only end where they must.
func (e *engine) intrinsicInlineWidth(nodes []*dom.Node, cbW float64) float64 {
	maxLine, cur, trailing, floats := 0.0, 0.0, 0.0, 0.0
	empty, space := true, false
	flush := func() {
		maxLine = max(maxLine, cur-trailing)
		cur, trailing, empty, space = 0, 0, true, false
	}
	atoms := e.collect(nodes, cbW, -1, true)
	defer e.release(atoms)
	for i := range atoms {
		a := &atoms[i]
		switch a.kind {
		case atomBreak:
			flush()
		case atomSpace:
			if !a.keep && (empty || space) {
				continue
			}
			a.at(cur)
			cur += a.advance
			trailing += a.advance
			empty, space = false, !a.keep
		case atomChance:
		case atomFloat:
			floats += a.w
		case atomGap:
			cur += a.advance
		default:
			cur += a.width()
			trailing, empty, space = 0, false, false
		}
	}
	flush()
	// Add tiny ceil slack so wrapped text never breaks unnecessarily on float rounding.
	return ceil(maxLine + max(floats, 0))
}

// wrapLines puts nodes on lines. What is out of the flow becomes a child of b.
// indent is the text-indent of the first line that nodes give block, 0 if there
// is something in it before them.
func (e *engine) indent(nodes []*dom.Node, block *css.Style, w float64) float64 {
	if !block.HasIndent() || len(nodes) == 0 || nodes[0].Parent == nil {
		return 0
	}
	start := nodes[0]
	switch start.Tag {
	case beginTag:
		start = start.Parent
	case endTag:
		return 0 // there is a block before it
	}
	for _, n := range start.Parent.Children {
		if n == start {
			break
		}
		if n.Type == dom.TypeText && strings.TrimSpace(n.Text) != "" {
			return 0
		}
		if n.Type == dom.TypeElement {
			if st := e.style(n); st != nil && st.Display != "none" && st.Float != "left" && st.Float != "right" && st.Position != "absolute" && st.Position != "fixed" {
				return 0
			}
		}
	}
	in, _ := css.Resolve(block.TextIndent, block.FontSize, max(w, 0))
	return in
}

// balanced is the width at which atoms take as many lines as they do in limit,
// each about as long as the others (text-wrap: balance).
func balanced(atoms []atom, limit float64) float64 {
	const most = 6 // lines, as in Chrome
	widest := 0.0
	for i := range atoms {
		switch a := &atoms[i]; a.kind {
		case atomFloat, atomBreak:
			return math.Inf(1)
		case atomSpace, atomGap, atomChance:
		default:
			widest = max(widest, clusterWidth(atoms, i))
		}
	}
	lines := func(w float64) int {
		n, at, empty, space := 1, 0.0, true, false
		for i := range atoms {
			a := &atoms[i]
			if !empty && canBreak(atoms, i) && at+clusterWidth(atoms, i) > w+slack {
				n, at, empty, space = n+1, 0, true, false
			}
			if a.kind == atomSpace && !a.keep {
				if empty || space {
					continue
				}
				space = true
			} else if a.kind != atomGap && a.kind != atomChance {
				empty, space = false, false
			}
			at += a.width()
		}
		return n
	}
	n := lines(limit)
	if n < 2 || n > most || widest >= limit {
		return math.Inf(1)
	}
	lo, hi := widest, limit
	for hi-lo > 0.5 {
		if mid := (lo + hi) / 2; lines(mid) > n {
			lo = mid
		} else {
			hi = mid
		}
	}
	return hi
}

func (e *engine) wrapLines(b *Box, nodes []*dom.Node, block *css.Style, x, y, maxW, cbH float64) []Line {
	mark := len(e.held)
	clamp := e.clamp
	e.clamp = nil // boxes on the lines have lines of their own
	atoms := e.collect(nodes, maxW, cbH, false)
	defer e.release(atoms)
	e.clamp = clamp
	var held []heldAt
	for _, c := range e.held[mark:] {
		b.Children = append(b.Children, c.box)
		held = append(held, heldAt{child: c})
	}
	e.held = e.held[:mark]
	atoms, turned := e.levels(atoms, held, block)
	if len(atoms) == 0 || clamp != nil && *clamp <= 0 {
		e.placeHeld(held, nil, x, y, maxW, block.LineAlign())
		return nil
	}
	strutH, strutA, strutD := e.strut(block)

	type placedLine struct {
		built
		x, y, maxW float64
		cleared    float64
	}
	var lines []placedLine
	newLine := func() built {
		if e.quirks {
			// W3C Quirks Mode §3.4: in quirks mode, the block's strut does not
			// inflate a line box that contains only replaced or smaller inline elements.
			return built{runs: e.runRoom()}
		}
		return built{runs: e.runRoom(), ascent: strutA, descent: strutD}
	}
	cur := newLine()
	empty := true  // nothing on the line but gaps
	space := false // it ends with a space that takes in the next
	penY := y

	// Beside floats a line needs some room. The first one is known to need no
	// more than its first word.
	least := 24.0
	wraps := block.WhiteSpace != "nowrap" && block.WhiteSpace != "pre"
	if !wraps { // what is too wide stays beside them (InlineLayoutAlgorithm::Layout, ShouldWrapLine)
		least = 0
	}
	for i := range atoms {
		if k := atoms[i].kind; k != atomSpace && k != atomFloat && k != atomGap {
			if k == atomBreak {
				least = 0
			} else if k != atomChance {
				least = min(least, clusterWidth(atoms, i)-0.5)
			}
			break
		}
	}
	indent := 0.0 // of the line
	betweenFloats := func(atY float64) (lx, lw, nextY float64) {
		if len(e.floats) == 0 {
			return x, maxW, atY
		}
		cy := atY
		for iter := 0; iter < 4096; iter++ {
			availL, availR := e.lineBoundsAt(cy, strutH, x, x+maxW)
			if availR-availL >= least || (availL == x && availR == x+maxW) {
				return availL, availR - availL, cy
			}
			ny, ok := e.stepY(cy, strutH, true)
			if !ok || ny <= cy {
				return availL, availR - availL, cy
			}
			cy = ny
		}
		availL, availR := e.lineBoundsAt(cy, strutH, x, x+maxW)
		return availL, availR - availL, cy
	}

	lineBoxBounds := func(atY float64) (lx, lw, nextY float64) {
		lx, lw, nextY = betweenFloats(atY)
		if !block.RTL {
			lx += indent
		}
		return lx, lw - indent, nextY
	}
	first, hang := 0.0, 0.0 // the indents of a first line, and of others
	if block.HasIndent() {
		first, _ = css.Resolve(block.TextIndent, block.FontSize, max(maxW, 0))
		indent = e.indent(nodes, block, maxW)
		if block.IndentHangs {
			first, hang, indent = 0, first, first-indent
		}
	}

	marks := annotated{}
	annotates := annotates(atoms)
	if annotates {
		marks.above(b, y)
	}
	lineX, limit, ny := lineBoxBounds(penY)
	_, beside := e.nextFloatStepY(ny, strutH)
	room := limit + indent
	wrapAt := math.Inf(1)
	if block.TextWrap == "balance" && clamp == nil && !beside {
		wrapAt = balanced(atoms, limit)
	}
	var starts []int // atoms that begin a line although there is room before it
	if block.TextWrap == "pretty" && !beside {
		most := 0
		if clamp != nil {
			most = *clamp
		}
		starts = prettyStarts(atoms, limit, room, block.FontSize, most)
	}
	least = 24
	penY = ny

	// An element with a box or a picture in it makes its line as high as its own text would.
	var within *dom.Node
	reach := func(n *dom.Node) {
		if e.quirks || n == nil || parent(n) == within {
			return
		}
		within = parent(n)
		for p := within; p != nil && p != b.Node && p.Type == dom.TypeElement; p = parent(p) {
			if e.style(p).Display == "contents" {
				continue
			}
			if !e.isInline(p) {
				break
			}
			cur.reach(&Run{upright: e.standing(p)})
		}
	}
	var waiting []*atom // floats that go below the line
	float := func(a *atom) {
		fy := penY
		if a.st.Clear == "left" || a.st.Clear == "right" || a.st.Clear == "both" {
			fy = e.nextFloatClearY(fy, a.st.Clear)
		}
		e.addFloat(b, a.box, a.st.Float, x, fy, maxW)
	}
	flush := func(force bool) {
		defer func() {
			for _, a := range waiting {
				float(a)
			}
			if len(waiting) > 0 {
				waiting = nil
				lineX, limit, penY = lineBoxBounds(penY)
			}
		}()
		cur.trimSpace()
		marked := len(cur.runs) > 0 && len(lines) == 0 && len(b.Children) == 0 && !b.Anon && b.Node != nil && e.markedOutside(b.Node, block)
		if !marked && (len(cur.runs) == 0 && len(cur.over) == 0 || !force && cur.blank()) {
			if len(cur.runs) > 0 {
				at := lineX
				switch block.LineAlign() {
				case "center":
					at += max(0, limit) / 2
				case "right":
					at += max(0, limit)
				}
				e.standEmpty(b, cur.runs, at, penY)
			}
			e.releaseRuns(cur.runs)
			if !force {
				cur = newLine()
				empty, space = true, false
				return
			}
			// Explicit <br> on an empty line emits an empty line box of strut height.
			cur = built{ascent: strutA, descent: strutD}
		}
		if indent = hang; force && block.IndentEach {
			indent = first
		}
		cur.settle()
		cur.ends = force
		if cur.height == 0 {
			cur.ascent, cur.descent, cur.height = strutA, strutD, strutH
		}
		below := 0.0
		if annotates {
			var shift float64
			shift, below = marks.line(&cur)
			penY += shift
		}
		lines = append(lines, placedLine{built: cur, x: lineX, y: penY, maxW: limit})
		penY += cur.height + below
		cur, within = newLine(), nil
		empty, space = true, false
		lineX, limit, penY = lineBoxBounds(penY)
	}
	// Elements that have all of their border on each line close and open around
	// a break.
	var open []*atom
	tail, kept := 0.0, 0 // what it takes to close the first ones, which began on a line before: Blink keeps no room for others
	flushLine := flush
	flush = func(force bool) {
		edge := func(a *atom, w float64) {
			cur.add(Run{W: w, Face: a.face, Color: a.st.Ink(), Node: a.node, upright: a.upright, level: a.level})
		}
		if len(open) > 0 {
			cur.trimSpace()
		}
		for i := len(open) - 1; i >= 0; i-- {
			edge(open[i], open[i].tail)
		}
		flushLine(force)
		tail, kept = 0, len(open)
		for _, a := range open {
			edge(a, a.advance)
			tail += a.tail
		}
	}
	next := 0
	note := func(i int) { // the elements held before atom i stand here
		for ; next < len(held) && held[next].child.at <= i; next++ {
			held[next].line = len(lines)
			if !empty {
				held[next].x = cur.width
			}
		}
	}
	shut := 0 // the first atom after the ends of elements that are on the line already
	for i := range atoms {
		note(i)
		a := &atoms[i]
		if clamp != nil && len(lines) > *clamp {
			break // there is a line more than are shown
		}
		a.at(cur.width)
		breakAll := a.kind == atomWord && a.wrap && (a.st.WordBreak == "break-all" || a.st.LineBreak == "anywhere")
		if !empty && !breakAll && canBreak(atoms, i) && (cur.width+clusterWidth(atoms, i)+tail-closing(atoms, i, tail) > min(limit, wrapAt)+slack || slices.Contains(starts, i)) {
			if a.shy && a.brk {
				s, long := hyphen(a.face)
				cur.add(Run{Text: s, W: long, Face: a.face, Color: a.st.Ink(), Shadows: a.st.TextShadows, Node: a.node, upright: a.upright, level: a.level})
			}
			flush(false)
		}
		if empty && !breakAll && limit < maxW && wraps && (a.kind == atomWord || a.kind == atomImage || a.kind == atomBox) {
			// What doesn't fit beside the floats goes below them.
			for w := cur.width + clusterWidth(atoms, i); w > limit+slack && limit < maxW; {
				y, ok := e.stepY(penY, strutH, true)
				if !ok || y <= penY {
					break
				}
				lineX, limit, penY = lineBoxBounds(y)
			}
		}

		run := Run{Text: a.text, W: a.advance, Face: a.face, Color: a.st.Ink(), Shadows: a.st.TextShadows, Node: a.node, upright: a.upright, level: a.level}
		if a.kind == atomWord {
			run.Emphasis = emphasized(a.st)
		}
		if a.st.TextStroke.Width > 0 {
			if run.Stroke = &a.st.TextStroke; !run.Stroke.HasColor {
				run.Stroke = &css.TextStroke{Width: run.Stroke.Width, Color: a.st.Color}
			}
		}
		if a.kind == atomWord && normalLine(a.st) {
			run.grow()
		}
		if i < shut {
			continue
		}
		switch a.kind {
		case atomBreak:
			cur.trimSpace()
			cur.add(Run{Face: a.face, Color: a.st.Ink(), Node: a.node, upright: a.upright})
			for shut = i + 1; shut < len(atoms) && atoms[shut].kind == atomGap && atoms[shut].shuts && atoms[shut].clone == 0; shut++ { // what ends here ends on this line
				g := &atoms[shut]
				cur.add(Run{W: g.advance, Face: g.face, Color: g.st.Ink(), Node: g.node, upright: g.upright, level: g.level})
			}
			flush(true)
			if side := a.st.Clear; side == "left" || side == "right" || side == "both" {
				if y := e.nextFloatClearY(penY, side); y > penY {
					lines[len(lines)-1].cleared = y - penY
					lineX, limit, penY = lineBoxBounds(y)
				}
			}
		case atomChance:
		case atomFloat:
			if a.box == nil {
				continue
			}
			used := cur.width
			if space && len(cur.runs) > 0 {
				used -= cur.runs[len(cur.runs)-1].W
			}
			if !empty && (len(waiting) > 0 || used+a.w > limit+slack) {
				waiting = append(waiting, a)
				continue
			}
			if float(a); empty {
				lineX, limit, penY = lineBoxBounds(penY)
			} else {
				l, r := e.lineBoundsAt(penY, strutH, x, x+maxW)
				lineX, limit = l, r-l
			}
		case atomGap:
			cur.add(run)
			if a.clone > 0 {
				open = append(open, a)
			} else if a.clone < 0 && len(open) > 0 {
				last := len(open) - 1
				if last < kept {
					tail, kept = tail-open[last].tail, last
				}
				open = open[:last]
			}
		case atomSpace:
			if !a.keep && (empty || space) {
				continue
			}
			run.hangs = a.keep && a.wrap
			cur.add(run)
			empty, space = false, !a.keep
		case atomWord:
			parted, _ := a.st.Parts()
			for a.wrap && parted && cur.width+run.W > limit-tail {
				n := fitting(a.face, run.Text, limit-tail-cur.width)
				if n == 0 && empty {
					_, n = utf8.DecodeRuneInString(run.Text)
				}
				if n == len(run.Text) {
					break
				}
				if n > 0 {
					part := run
					part.Text, part.W = run.Text[:n], a.face.Measure(run.Text[:n])
					cur.add(part)
					run.Text = run.Text[n:]
					run.W = a.face.Measure(run.Text)
				}
				flush(false)
			}
			if last := len(cur.runs) - 1; a.brk && last >= 0 && cur.runs[last].Node == a.node && cur.runs[last].Face == a.face && cur.runs[last].level == a.level && cur.runs[last].Text != "" && !space {
				cur.runs[last].Text += run.Text
				cur.runs[last].W += run.W
				cur.width += run.W
				cur.reach(&run)
			} else {
				cur.add(run)
			}
			empty, space = false, false
		case atomImage:
			run = pictureRun(a.img, a.w-a.margin[3]-a.margin[1], a.h, a.margin, a.node, a.st)
			run.upright, run.level = a.upright, a.level
			cur.add(run)
			reach(a.node)
			empty, space = false, false
		case atomBox:
			cur.add(Run{Box: a.box, W: a.w, Node: a.node, Style: a.st, upright: a.upright, level: a.level})
			reach(a.node)
			empty, space = false, false
		}
	}
	note(len(atoms))
	flush(false)
	e.releaseRuns(cur.runs)

	if n := len(lines); annotates && n > 0 && marks.room < 0 {
		lines[n-1].cleared = max(lines[n-1].cleared, -marks.room-b.Pad[2])
	}
	if clamp != nil {
		if len(lines) > *clamp {
			b.clamped = lines[*clamp].height
			lines = lines[:*clamp]
			last := &lines[len(lines)-1]
			last.ellipsis(e, block, last.maxW)
		}
		*clamp -= len(lines)
	}
	out := make([]Line, 0, len(lines))
	for i := range lines {
		ln := &lines[i]
		full := 0.0
		if block.TextOverflow == "ellipsis" && block.Overflow == "hidden" && ln.width > ln.maxW+0.5 {
			full = ln.width
			ln.ellipsis(e, block, ln.maxW)
		}
		shift := 0.0
		at, wide := block.LineAlign(), block.TextAlign == "justify"
		if block.AlignLast != "" && (ln.ends || i == len(lines)-1) {
			at, wide = block.LastAlign()
		} else if ln.ends || i == len(lines)-1 {
			wide = false
		}
		if wide {
			ln.justify(block, ln.maxW)
		}
		switch at {
		case "center":
			if ln.maxW > ln.width {
				shift = (ln.maxW - ln.width) / 2
			}
		case "right":
			if ln.maxW > ln.width || block.RTL {
				shift = ln.maxW - ln.width
			}
		}
		line := Line{
			Y:        ln.y,
			H:        ln.height,
			Baseline: ln.y + ln.ascent,
			Full:     full,
			Cleared:  ln.cleared,
		}
		px := ln.x + shift
		if len(ln.over) > 0 {
			ln.runs = append(ln.runs, ln.over...)
		}
		if turned {
			turnLine(ln.runs, block.RTL)
		}
		line.Runs = make([]Run, 0, len(ln.runs))
		for _, r := range ln.runs {
			r.X = px + r.lead
			px += r.W
			switch r.edge {
			case "top":
				r.rise = ln.ascent - r.up
			case "bottom":
				r.rise = r.down - ln.descent
			}
			r.X, r.rise = r.X+r.moved[0], r.rise-r.moved[1]
			r.Rise = r.rise
			top := line.Baseline - r.rise - r.up // of the margin
			if r.Box != nil {
				shiftBox(r.Box, r.X+r.Box.Margin[3]+r.Box.moved[0]-r.Box.X, top+r.Box.Margin[0]+r.Box.moved[1]-r.Box.Y)
			} else if r.picture() {
				r.Y, r.W = top+r.drop, r.ImgW
			}
			line.Runs = append(line.Runs, r)
		}
		out = append(out, line)
		e.releaseRuns(ln.runs)
	}
	e.inlines(out)
	e.partEdges(b, out, nodes)
	e.placeHeld(held, out, x, y, maxW, block.LineAlign())
	return out
}

// built is a line as it is put together.
type built struct {
	runs            []Run
	width           float64
	ascent, descent float64
	height          float64
	edges           float64 // the highest of what goes to the line's top or bottom
	bottom          bool    // that goes to the bottom
	over            []Run   // the spaces that hang past its end
	ends            bool    // a <br> ends it
}

func (b *built) add(r Run) {
	b.runs = append(b.runs, r)
	b.width += r.W
	b.reach(&r)
}

// reach makes the line high enough for r.
func (b *built) reach(r *Run) {
	if r.edge != "" {
		if h := r.up + r.down; h > b.edges {
			b.edges, b.bottom = h, r.edge == "bottom"
		}
		return
	}
	b.ascent = max(b.ascent, r.rise+r.up)
	b.descent = max(b.descent, r.down-r.rise)
}

// grow makes room for the characters that come from other fonts.
func (r *Run) grow() {
	for i := range len(r.Text) {
		if r.Text[i] >= 0x80 {
			if p := parent(r.Node); p != nil && (p.Tag == "ruby" || p.Tag == "rb") {
				return // what it says stays near
			}
			r.Face.OtherLines(r.Text[i:], func(ascent, descent, gap float64) {
				lead := halfLeading(r.Face, gap)
				r.up, r.down = max(r.up, ascent+lead), max(r.down, descent+gap-lead)
			})
			return
		}
	}
}

// blank reports whether there is nothing on the line but empty elements.
func (b *built) blank() bool {
	for i := range b.runs {
		if r := &b.runs[i]; r.W != 0 || r.Text != "" || r.Box != nil || r.picture() {
			return false
		}
	}
	return len(b.over) == 0
}

// settle sets the height of the line.
func (b *built) settle() {
	if more := b.edges - b.ascent - b.descent; more > 0 {
		if b.bottom {
			b.ascent += more
		} else {
			b.descent += more
		}
	}
	b.height = b.ascent + b.descent
}

// trimSpace takes the spaces off the end of the line.
func (b *built) trimSpace() {
	for i := len(b.runs) - 1; i >= 0; i-- {
		r := b.runs[i]
		if r.Text == "" && r.Box == nil && !r.picture() {
			continue // only the edge of an inline element
		}
		if strings.Trim(r.Text, " ") != "" || r.Text == "" {
			return
		}
		b.width -= r.W
		b.runs = slices.Delete(b.runs, i, i+1)
		if r.hangs && i == len(b.runs) {
			b.over = append([]Run{r}, b.over...)
		}
	}
}

// ellipsis ends the line with "…", in place of what doesn't fit before it. The
// dots have the font and the color of the block, whatever they come after.
func (b *built) ellipsis(e *engine, block *css.Style, maxW float64) {
	const dots = "…"
	face := e.styleFace(block)
	r := Run{Text: dots, Face: face, Color: block.Ink()}
	for i := len(b.runs) - 1; i >= 0; i-- {
		if t := &b.runs[i]; t.Face != nil && t.Text != "" {
			r.Node = t.Node
			break
		}
	}
	r.W = r.Face.Measure(dots)
	b.trimSpace() // what ends the line, not what comes before the dots once it is cut
	for len(b.runs) > 0 {
		last := &b.runs[len(b.runs)-1]
		if b.width+r.W <= maxW {
			break
		}
		start := b.width - last.W
		if last.Text != "" && last.Face != nil {
			if n := fitting(last.Face, last.Text, maxW-r.W-start); n > 0 {
				last.Text = last.Text[:n]
				last.W = last.Face.Measure(last.Text)
				b.width = start + last.W
				break
			}
		}
		if len(b.runs) == 1 && last.Text != "" { // the first character always shows
			_, n := utf8.DecodeRuneInString(last.Text)
			last.Text = last.Text[:n]
			last.W = last.Face.Measure(last.Text)
			b.width = last.W
			break
		}
		b.width = start
		b.runs = b.runs[:len(b.runs)-1]
	}
	b.over = nil
	b.runs = append(b.runs, r)
	b.width += r.W
}

// fitting is how much of s, in bytes, face draws within w.
func fitting(face *skia.Face, s string, w float64) int {
	n := 0
	for i := range s {
		if i > 0 {
			if face.Measure(s[:i]) > w {
				return n
			}
			n = i
		}
	}
	if face.Measure(s) <= w {
		return len(s)
	}
	return n
}

func (e *engine) appendText(n *dom.Node, text string, st *css.Style, out *[]atom) {
	if text == "" {
		return
	}
	face := e.styleFace(st)
	if icon, ok := face.Ligature(strings.TrimSpace(text)); ok {
		text = icon
	} else if lowFam := strings.ToLower(st.FontFamily); strings.Contains(lowFam, "material icon") || strings.Contains(lowFam, "material symbol") {
		if glyph, ok := materialIconGlyph(strings.TrimSpace(text)); ok {
			text = glyph
		}
	}
	switch st.TextTransform {
	case "uppercase":
		text = strings.ToUpper(text)
	case "lowercase":
		text = strings.ToLower(text)
	case "capitalize":
		text = capitalize(text)
	}
	if st.WhiteSpace == "pre" {
		start := 0
		for i := 0; i <= len(text); i++ {
			if i == len(text) || text[i] == '\n' {
				if start > 0 {
					*out = append(*out, atom{kind: atomBreak, st: st})
				}
				if i > start {
					line := text[start:i]
					for {
						word, rest, tab := strings.Cut(line, "\t")
						if word != "" {
							e.capitals(word, st, face, func(word string, face *skia.Face) {
								*out = append(*out, atom{kind: atomWord, text: word, st: st, face: face, advance: face.Measure(word)})
							})
						}
						if !tab {
							break
						}
						*out = append(*out, tabAtom(st, face))
						line = rest
					}
				}
				start = i + 1
			}
		}
		return
	}
	wrap := st.WhiteSpace != "nowrap"
	keep := st.WhiteSpace == "pre-wrap"
	breaks := keep || st.WhiteSpace == "pre-line"
	sp := -1.0
	space := func(n, i, j int) { // text[i:j]
		if sp < 0 {
			sp = face.Measure(" ")
		}
		s := " "
		if n > 1 {
			s = strings.Repeat(" ", n)
		}
		*out = append(*out, atom{kind: atomSpace, text: s, st: st, face: face, advance: (sp+st.WordSpacing)*float64(n) + face.SpaceKern(text[:i], text[j:]), wrap: wrap, keep: keep})
	}
	if cap(*out) == 0 {
		n := 1
		for i := 1; i < len(text); i++ {
			if isSpace(text[i]) != isSpace(text[i-1]) {
				n++
			}
		}
		*out = make([]atom, 0, n)
	}
	for i := 0; i < len(text); {
		j := i
		if isSpace(text[i]) {
			spaces := 0
			for ; j < len(text) && isSpace(text[j]); j++ {
				switch {
				case breaks && text[j] == '\n':
					if keep && spaces > 0 {
						space(spaces, i, j)
					}
					spaces = 0
					*out = append(*out, atom{kind: atomBreak, st: st})
				case keep && text[j] == '\t':
					if spaces > 0 {
						space(spaces, i, j)
					}
					spaces = 0
					t := tabAtom(st, face)
					t.wrap = true
					*out = append(*out, t)
				case keep:
					spaces++
				default:
					spaces = 1
				}
			}
			if spaces > 0 {
				space(spaces, i, j)
			}
			i = j
			continue
		}
		for j < len(text) && !isSpace(text[j]) {
			j++
		}
		by := lineRules{keepAll: st.WordBreak == "keep-all", how: st.LineBreak}
		if !by.keepAll && strings.ContainsAny(text[i:j], "“”"+looseStartsCJ+loosePrefixesCJ) {
			by.lang = eastAsian(n)
		}
		splitWord(text[i:j], by, func(w string, brk, shy bool) {
			e.capitals(w, st, face, func(w string, face *skia.Face) {
				*out = append(*out, atom{kind: atomWord, text: w, st: st, face: face, advance: face.Measure(w), wrap: wrap, brk: brk, shy: shy})
				brk = false
			})
		})
		i = j
	}
}

// tabAtom is a tab, which goes on to the next of the places it stops at.
func tabAtom(st *css.Style, face *skia.Face) atom {
	size := 8 * face.Measure(" ")
	switch st.TabSize.Unit {
	case css.UnitNumber:
		size = st.TabSize.Value * face.Measure(" ")
	case css.UnitPx:
		size = st.TabSize.Value
	}
	return atom{kind: atomSpace, text: " ", st: st, face: face, advance: size, tab: size, keep: true}
}

// at gives a tab the width it has when it begins x from the start of a line.
func (a *atom) at(x float64) {
	if a.tab > 0 {
		a.advance = a.tab - math.Mod(x, a.tab)
		if a.advance < a.face.Measure(" ")/2 {
			a.advance += a.tab
		}
	}
}

// capitals calls add for each part of a word that is drawn with one font.
// With small capitals, small letters are capitals of a smaller font.
func (e *engine) capitals(word string, st *css.Style, face *skia.Face, add func(string, *skia.Face)) {
	if st.SmallCaps == "" {
		add(word, face)
		return
	}
	if own := face.SmallCaps(st.SmallCaps == "all-small-caps"); own != nil {
		add(word, own)
		return
	}
	cp := *st
	cp.FontSize *= 0.7
	less := e.styleFace(&cp)
	small := func(r rune) bool {
		return unicode.IsLower(r) || st.SmallCaps == "all-small-caps" && unicode.IsUpper(r)
	}
	for word != "" {
		first, _ := utf8.DecodeRuneInString(word)
		is := small(first)
		end := strings.IndexFunc(word, func(r rune) bool { return small(r) != is })
		if end < 0 {
			end = len(word)
		}
		if is {
			add(strings.ToUpper(word[:end]), less)
		} else {
			add(word[:end], face)
		}
		word = word[end:]
	}
}

// capitalize makes the first letter of every word a capital.
func capitalize(s string) string {
	inWord := false
	return strings.Map(func(r rune) rune {
		was := inWord
		inWord = unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || was && (r == '\'' || r == '’')
		if inWord && !was {
			return unicode.ToTitle(r)
		}
		return r
	}, s)
}

// isSpace reports whether c is white space that CSS collapses. A no-break
// space isn't.
func isSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\t' || c == '\r' || c == '\f'
}

// splitWord calls add for each part of a word, with whether a line can break
// before it: between ASCII characters as Blink has it, and by lineBreaks around
// others. shy says that there is a soft hyphen, which shows if the line does.
func splitWord(s string, by lineRules, add func(part string, brk, shy bool)) {
	plain := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 || i > 0 && strings.IndexByte("([{<", s[i]) >= 0 || i < len(s)-1 && (s[i] == '?' || s[i] == '-') {
			plain = false
			break
		}
	}
	if plain {
		add(s, false, false)
		return
	}
	const zeroWidthSpace, softHyphen = '\u200b', '\u00ad'
	start, brk, shy := 0, false, false
	var prev rune
	var ends map[int]bool
	cut := func(at int, next bool) {
		if at > start {
			add(s[start:at], brk, shy)
			brk, shy = next, false
		}
	}
	for i, r := range s {
		if r == zeroWidthSpace || r == softHyphen {
			cut(i, true)
			brk, shy = true, r == softHyphen && (start < i || shy)
			start, prev = i+utf8.RuneLen(r), r
			continue
		}
		if i > start {
			ok := false
			switch {
			case prev < 0x80 && r < 0x80 && (prev != '-' || !unicode.IsDigit(r)):
				ok = parts(prev, r)
			case prev == '-' && r < 0x80: // between digits too (330-331), but not after a minus sign
				ok = i > 1 && (s[i-2] >= '0' && s[i-2] <= '9' || s[i-2]|0x20 >= 'a' && s[i-2]|0x20 <= 'z')
			default:
				if ends == nil {
					ends = lineBreaks(s, by)
				}
				ok = ends[i] && !(by.keepAll && keptTogether(prev, r))
			}
			if ok {
				cut(i, true)
				start = i
			}
		}
		prev = r
	}
	if start == len(s) && strings.Trim(s, "\u200b\u00ad") == "" { // it's no text to see, but makes a line
		add("\u200b", false, false)
		return
	}
	cut(len(s), false)
}

// isWide reports whether lines can break around r, as in Chinese, Japanese
// and Korean text.
func isWide(r rune) bool {
	return r >= 0x1100 && (r <= 0x115f || r >= 0x2e80 && r <= 0xa4cf || r >= 0xac00 && r <= 0xd7a3 ||
		r >= 0xf900 && r <= 0xfaff || r >= 0xff00 && r <= 0xff60 || r >= 0x20000 && r <= 0x3fffd)
}

// parts reports whether a line can end between two characters of ASCII, a
// after another one, as in Chrome.
func parts(a, b rune) bool {
	switch a {
	case '-':
		return !strings.ContainsRune("!$),./:;?]}", b)
	case '?':
		return !strings.ContainsRune("!\"'),./:;?]}", b)
	}
	return strings.ContainsRune("([{<", b) && strings.ContainsRune("!\"#%&)*+,.:;=>\\]|}~", a)
}

// acrossElements does for the ends of elements what is done for words inside
// one: text comes closer to what follows it in the same font, and lines can
// break between some characters.
func (e *engine) acrossElements(atoms []atom) {
	for i := 1; i < len(atoms); i++ {
		a, b := &atoms[i-1], &atoms[i]
		if a.node == b.node || a.face == nil || a.text == "" || b.text == "" {
			continue
		}
		last, _ := utf8.DecodeLastRuneInString(a.text)
		first, _ := utf8.DecodeRuneInString(b.text)
		if a.face == b.face {
			a.advance += a.face.PairKern(last, first)
		}
		if a.kind == atomWord && b.kind == atomWord && last < 0x80 && first < 0x80 && parts(last, first) {
			b.apart = e.wrapBetween(a.node, b.node)
		}
	}
}

// wrapBetween reports whether lines can break between the elements a and b,
// as the innermost element around both says.
func (e *engine) wrapBetween(a, b *dom.Node) bool {
	for ; b != nil && b.Type == dom.TypeElement; b = parent(b) {
		for p := a; p != nil; p = parent(p) {
			if p == b {
				ws := e.style(b).WhiteSpace
				return ws != "nowrap" && ws != "pre"
			}
		}
	}
	return false
}
