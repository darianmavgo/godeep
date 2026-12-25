package layout

import (
	"math"
	"slices"
)

// prettyLines is as many lines as text-wrap: pretty looks at, the last ones.
const prettyLines = 4

// wrapPoint is where a line may end and the next begin.
type wrapPoint struct {
	atom       int
	end, start float64 // of the text before it without the spaces, and of what follows
	penalty    float64
}

// prettyStarts are the atoms that begin a line with text-wrap: pretty, where
// that isn't where the line before is full. first is the room on the first
// line, limit on the others, and most the number of lines that show, 0 for all.
// It is what Blink's ScoreLineBreaker does: it only takes the trouble if the
// last line would be a single short word.
func prettyStarts(atoms []atom, first, limit, font float64, most int) (starts []int) {
	for i := range atoms {
		if a := &atoms[i]; a.kind == atomFloat || a.kind == atomWord && a.wrap && (a.st.WordBreak == "break-all" || a.st.LineBreak == "anywhere") {
			return nil
		}
	}
	from, seen := 0, 0
	for i := 0; i <= len(atoms); i++ {
		if i < len(atoms) && atoms[i].kind != atomBreak {
			continue
		}
		room := func(line int) float64 {
			if line == 0 && from == 0 {
				return first
			}
			return limit
		}
		at, lines := prettyPart(atoms[from:i], room, font)
		if seen += lines; most > 0 && seen > most {
			break
		}
		for _, a := range at {
			starts = append(starts, from+a)
		}
		from = i + 1
	}
	return starts
}

// prettyPart is prettyStarts for atoms without a forced break. It also returns
// how many lines they take.
func prettyPart(atoms []atom, room func(int) float64, font float64) (starts []int, lines int) {
	points := []wrapPoint{{}}
	at, end := 0.0, 0.0
	empty, space := true, false
	for i := range atoms {
		a := &atoms[i]
		if !empty && canBreak(atoms, i) {
			points = append(points, wrapPoint{atom: i, end: end, start: at})
		}
		if a.kind == atomSpace && !a.keep {
			if empty || space {
				continue
			}
			at += a.width()
			space = true
			continue
		}
		at += a.width()
		if end = at; a.kind != atomGap && a.kind != atomChance {
			empty, space = false, false
		}
	}
	if empty {
		return nil, 1
	}
	last := len(points)
	points = append(points, wrapPoint{atom: len(atoms), end: end})

	full := []int{0} // the points that begin lines which are as full as they get
	for p := 1; p <= last; p++ {
		from := full[len(full)-1]
		if points[p].end-points[from].start <= room(len(full)-1)+slack {
			continue
		}
		if p-1 == from {
			return nil, len(full) // it is too long for a line
		}
		full = append(full, p-1)
		p--
	}
	lines = len(full)
	if lines < 2 {
		return nil, lines
	}
	if from := full[lines-1]; from != last-1 || points[last].end-points[from].start >= room(lines-1)/3 {
		return nil, lines
	}
	skip := max(0, lines-prettyLines)
	points = points[full[skip]:]
	if len(points) < 5 {
		return nil, lines
	}
	points[len(points)-2].penalty = 10000 // a word alone on the last line

	type score struct {
		sum        float64
		prev, line int
	}
	each := 4 * room(1) * font // for a line more
	best := []score{{}}
	for p := 1; p < len(points); p++ {
		s := score{sum: math.Inf(1)}
		for from := range p {
			free := room(skip+best[from].line) + slack - (points[p].end - points[from].start)
			sum := best[from].sum
			switch {
			case free < 0:
				sum += 1e12
			case p == len(points)-1:
				sum += 4 * points[from].penalty
			default:
				sum += free * free
			}
			if sum <= s.sum {
				s = score{sum, from, best[from].line + 1}
			}
		}
		s.sum += points[p].penalty + each
		best = append(best, s)
	}
	for p := best[len(best)-1].prev; p > 0; p = best[p].prev {
		starts = append(starts, points[p].atom)
	}
	if len(starts) != lines-skip-1 {
		return nil, lines
	}
	slices.Reverse(starts)
	return starts, lines
}
