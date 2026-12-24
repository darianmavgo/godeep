package layout

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/css"
)

// gridNames are the lines of a grid in one direction by their names. The first
// line is 1.
type gridNames map[string][]int

func (g gridNames) add(name string, line int) {
	if l := g[name]; !slices.Contains(l, line) {
		g[name] = append(l, line)
	}
}

// splitNamed splits a template into its tracks and its lists of names, which
// start with "[".
func splitNamed(s string) (out []string) {
	depth, from := 0, -1
	end := func(i int) {
		if from >= 0 {
			out = append(out, s[from:i])
		}
		from = -1
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '(':
			depth++
		case c == ')':
			depth--
		case depth > 0:
		case c == '[':
			end(i)
			to := strings.IndexByte(s[i:], ']')
			if to < 0 {
				return out
			}
			out = append(out, s[i:i+to])
			i += to
			continue
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			end(i)
			continue
		}
		if from < 0 {
			from = i
		}
	}
	end(len(s))
	return out
}

// gridNamesOf finds the names that a template with n tracks gives its lines.
func gridNamesOf(tmpl string, n int) gridNames {
	g := gridNames{}
	if !strings.Contains(tmpl, "[") {
		return g
	}
	type part struct {
		list  []string
		times int // -1: as often as fits
	}
	tracks := func(list []string) (n int) {
		for _, t := range list {
			if t[0] != '[' {
				n++
			}
		}
		return n
	}
	var parts []part
	rest := n
	for _, tok := range splitNamed(tmpl) {
		p := part{[]string{tok}, 1}
		if low := strings.ToLower(tok); strings.HasPrefix(low, "repeat(") && strings.HasSuffix(low, ")") {
			count, list, ok := splitMinMaxArgs(tok[len("repeat(") : len(tok)-1])
			if !ok {
				continue
			}
			p = part{splitNamed(list), -1}
			if c := strings.ToLower(count); c != "auto-fill" && c != "auto-fit" {
				v, _ := css.EvalCalcNumber(c)
				p.times = min(max(int(math.Round(v)), 0), 1000)
			}
		}
		if parts = append(parts, p); p.times > 0 {
			rest -= p.times * tracks(p.list)
		}
	}
	line := 1
	for _, p := range parts {
		if p.times < 0 {
			p.times = max(rest, 0) / max(tracks(p.list), 1)
		}
		for range p.times {
			for _, t := range p.list {
				if t[0] != '[' {
					line++
					continue
				}
				for _, name := range strings.Fields(t[1:]) {
					g.add(name, line)
				}
			}
		}
	}
	return g
}

// gridEdge is grid-row-start or one of the other three.
type gridEdge struct {
	name string
	num  int // 0 if it has none
	span bool
}

func parseGridEdge(s string) (e gridEdge) {
	if v, ok := css.EvalCalcNumber(s); ok {
		return gridEdge{num: int(math.Round(v))}
	}
	for _, f := range strings.Fields(s) {
		if n, err := strconv.Atoi(f); err == nil {
			e.num = n
		} else if v, ok := css.EvalCalcNumber(f); ok {
			e.num = int(math.Round(v))
		} else if strings.EqualFold(f, "span") {
			e.span = true
		} else if !strings.EqualFold(f, "auto") {
			e.name = f
		}
	}
	return e
}

func (e gridEdge) auto() bool  { return e == gridEdge{} }
func (e gridEdge) ident() bool { return e.name != "" && e.num == 0 && !e.span }

// gridEdges are where st puts an item: the start and the end of its rows, and
// of its columns.
func gridEdges(st *css.Style) (rows, cols [2]gridEdge) {
	set := func(to *[2]gridEdge, both, start, end string) {
		if both != "" {
			a, b, two := strings.Cut(both, "/")
			to[0], to[1] = parseGridEdge(a), parseGridEdge(b)
			if !two && to[0].ident() {
				to[1] = to[0]
			}
		}
		if start != "" {
			to[0] = parseGridEdge(start)
		}
		if end != "" {
			to[1] = parseGridEdge(end)
		}
	}
	if st.GridArea != "" {
		var at [4]gridEdge
		parts := strings.Split(st.GridArea, "/")
		for i := range at {
			if i < len(parts) {
				at[i] = parseGridEdge(parts[i])
			} else if like := at[max(i-2, 0)]; like.ident() {
				at[i] = like
			}
		}
		rows, cols = [2]gridEdge{at[0], at[2]}, [2]gridEdge{at[1], at[3]}
	}
	set(&rows, st.GridRow, st.GridRowStart, st.GridRowEnd)
	set(&cols, st.GridColumn, st.GridColumnStart, st.GridColumnEnd)
	return rows, cols
}

// place finds the first track and the number of tracks between two edges, among
// n tracks that the template has. fixed is false if only the number is given.
func (g gridNames) place(at [2]gridEdge, n int) (start, span int, fixed bool) {
	line := func(e gridEdge, suffix string) (l int, ok bool) {
		if e.span || e.auto() {
			return 0, false
		}
		if e.name == "" {
			if e.num < 0 {
				return max(n+2+e.num, 1), true
			}
			return e.num, true
		}
		list := g[e.name]
		switch {
		case e.num == 0:
			if l := g[e.name+suffix]; len(l) > 0 {
				return l[0], true
			}
			if len(list) > 0 {
				return list[0], true
			}
			return n + 2, true // the lines after the last have all names
		case e.num > len(list):
			return n + 1 + e.num - len(list), true
		case e.num > 0:
			return list[e.num-1], true
		}
		if len(list)+e.num < 0 {
			return 1, true
		}
		return list[len(list)+e.num], true
	}
	from, ok1 := line(at[0], "-start")
	to, ok2 := line(at[1], "-end")
	count := func(e gridEdge) int {
		if !e.span || e.name != "" {
			return 1
		}
		return max(e.num, 1)
	}
	switch {
	case ok1 && ok2:
		if from > to {
			from, to = to, from
		}
		return from - 1, max(to-from, 1), true
	case ok1:
		if e := at[1]; e.span && e.name != "" {
			left := max(e.num, 1)
			for _, l := range g[e.name] {
				if l > from {
					if left--; left == 0 {
						return from - 1, l - from, true
					}
				}
			}
			return from - 1, max(n+1, from) + left - from, true
		}
		return from - 1, count(at[1]), true
	case ok2:
		if e := at[0]; e.span && e.name != "" {
			left := max(e.num, 1)
			for _, l := range slices.Backward(g[e.name]) {
				if l < to {
					if left--; left == 0 {
						return l - 1, to - l, true
					}
				}
			}
			return 0, max(to-1, 1), true
		}
		span = count(at[0])
		return max(to-1-span, 0), span, true
	}
	if at[0].span {
		return 0, count(at[0]), false
	}
	return 0, count(at[1]), false
}
