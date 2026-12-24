package layout

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/css"
)

// gridLines are the lines between the columns or the rows of a grid. The
// first has the index 0.
type gridLines struct {
	tracks int              // there are in the template; lines go on after them
	at     map[string][]int // the lines with a name, in order
}

func (g *gridLines) name(name string, at int) {
	if g.at == nil {
		g.at = map[string][]int{}
	}
	i, there := slices.BinarySearch(g.at[name], at)
	if !there {
		g.at[name] = slices.Insert(g.at[name], i, at)
	}
}

// gridLinesOf are the lines of a template with these areas in it.
func gridLinesOf(tracks int, names []lineName, areas *gridAreas, rows bool) *gridLines {
	g := &gridLines{tracks: tracks}
	for _, n := range names {
		g.name(n.name, n.at)
	}
	if areas == nil {
		return g
	}
	if g.tracks = max(tracks, areas.cols); rows {
		g.tracks = max(tracks, areas.rows)
	}
	for name, a := range areas.at {
		from, to := a.c0, a.c1+1
		if rows {
			from, to = a.r0, a.r1+1
		}
		g.name(name+"-start", from)
		g.name(name+"-end", to)
	}
	return g
}

// lineName is a name in a template and the line it is of.
type lineName struct {
	name string
	at   int
}

// gridLine is a value of grid-row-start and the like. The zero value is auto.
type gridLine struct {
	n    int // which line, from the end if less than 0; how many for a span
	name string
	span bool
}

func parseGridLine(s string) (l gridLine) {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "auto") {
		return l
	}
	if v, ok := css.EvalCalcNumber(s); ok {
		l.n = int(math.Round(min(max(v, -1000), 9999)))
		return l
	}
	if rest, ok := strings.CutPrefix(strings.ToLower(s), "span"); ok && (rest == "" || strings.ContainsAny(rest[:1], " \t\n(")) {
		l.span, s = true, s[len("span"):]
	}
	for _, w := range splitGridTracks(s) {
		if strings.EqualFold(w, "span") {
			l.span = true
		} else if v, ok := css.EvalCalcNumber(w); ok {
			l.n = int(math.Round(min(max(v, -1000), 9999)))
		} else {
			l.name = w
		}
	}
	if l.span {
		l.n = max(l.n, 1)
	}
	return l
}

// find is the index of a line that isn't auto or a span. It may be less than
// 0, before the grid.
func (g *gridLines) find(l gridLine, side string) int {
	if l.name == "" {
		if l.n < 0 {
			return g.tracks + 1 + l.n
		}
		return l.n - 1
	}
	if l.n == 0 {
		if at := g.at[l.name+side]; len(at) > 0 {
			return at[0]
		}
		l.n = 1
	}
	// Every line outside the template has every name.
	at := g.at[l.name]
	switch {
	case l.n > len(at):
		return g.tracks + l.n - len(at)
	case l.n > 0:
		return at[l.n-1]
	case -l.n > len(at):
		return l.n + len(at)
	}
	return at[len(at)+l.n]
}

// place is where an item goes with these two lines. If fixed is false it only
// has a span.
func (g *gridLines) place(from, to string) (start, span int, fixed bool) {
	a, b := parseGridLine(from), parseGridLine(to)
	line := func(l gridLine) bool { return !l.span && l != gridLine{} }
	switch {
	case line(a) && line(b):
		s, e := g.find(a, "-start"), g.find(b, "-end")
		if s > e {
			s, e = e, s
		}
		s = max(s, 0)
		return s, max(e-s, 1), true
	case line(a):
		s := max(g.find(a, "-start"), 0)
		if !b.span {
			return s, 1, true
		}
		if b.name == "" {
			return s, b.n, true
		}
		e := g.tracks
		for _, at := range g.at[b.name] {
			if at > s && b.n > 0 {
				b.n--
				e = at
			}
		}
		if b.n > 0 {
			e = max(g.tracks, s) + b.n
		}
		return s, max(e-s, 1), true
	case line(b):
		e := g.find(b, "-end")
		s := e - 1
		if a.span && a.name == "" {
			s = e - a.n
		} else if a.span {
			for _, at := range slices.Backward(g.at[a.name]) {
				if at < e && a.n > 0 {
					a.n--
					s = at
				}
			}
			if a.n > 0 {
				s = 0
			}
		}
		s = max(s, 0)
		return s, max(e-s, 1), true
	case a.span && a.name == "":
		return 0, a.n, false
	case !a.span && b.span && b.name == "":
		return 0, b.n, false
	}
	return 0, 1, false
}

// splitGridTracks splits a template into sizes, functions and the names of
// lines, [a b].
func splitGridTracks(s string) []string {
	var out []string
	depth, start := 0, -1
	end := func(i int) {
		if start >= 0 {
			out = append(out, s[start:i])
			start = -1
		}
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '(':
			depth++
		case c == ')':
			depth = max(depth-1, 0)
		case depth > 0:
		case c == '[':
			end(i)
			n := strings.IndexByte(s[i:], ']')
			if n < 0 {
				return out
			}
			out = append(out, s[i:i+n+1])
			i += n
			continue
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			end(i)
			continue
		}
		if start < 0 {
			start = i
		}
	}
	end(len(s))
	return out
}

// namesIn are the names in a token of splitGridTracks, if it has some.
func namesIn(tok string, at int) (names []lineName, ok bool) {
	if !strings.HasPrefix(tok, "[") {
		return nil, false
	}
	for _, name := range strings.Fields(strings.Trim(tok, "[]")) {
		names = append(names, lineName{name, at})
	}
	return names, true
}

// repeatCount is the first argument of repeat().
func repeatCount(s string) int {
	n, err := strconv.Atoi(s)
	if v, ok := css.EvalCalcNumber(s); err != nil && ok {
		n = int(math.Round(v))
	}
	return min(n, 1000)
}
