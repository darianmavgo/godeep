package layout

import (
	"slices"
	"strings"

	"godeep/pkg/web/css"
)

// aligned is the alignment how for something that free is left over around.
// A safe one keeps to the start if that is less than nothing.
func aligned(how string, free float64) string {
	if s, ok := strings.CutPrefix(how, "safe "); ok {
		if free < 0 {
			return "flex-start"
		}
		return s
	}
	return how
}

// opposite is an alignment counted from the other end.
func opposite(how string) string {
	switch s := strings.TrimPrefix(how, "safe "); s {
	case "", "normal", "stretch", "flex-start":
		return strings.TrimSuffix(how, s) + "flex-end"
	case "flex-end":
		return strings.TrimSuffix(how, s) + "flex-start"
	}
	return how
}

// tracks are the rows of a grid, or the lines of a flex box that wraps. They
// are kept to move what is in them if the box gets higher.
type tracks struct {
	size  []float64
	share []float64 // of the room that is left over, for each of those that take some
	gap   float64
	how   string // align-content
	items []trackItem
}

type trackItem struct {
	box         *Box
	start, span int
}

// spread shares free, which may be less than nothing, among the tracks. It
// makes them higher if align-content is normal, and returns how far each one
// moves.
func (t *tracks) spread(free float64) []float64 {
	at := make([]float64, len(t.size))
	n := float64(len(at))
	first, step := 0.0, 0.0
	switch how := aligned(t.how, free); {
	case how == "center":
		first = free / 2
	case how == "flex-end":
		first = free
	case free <= 0:
	case how == "space-between" && n > 1:
		step = free / (n - 1)
	case how == "space-around":
		first, step = free/n/2, free/n
	case how == "space-evenly":
		first, step = free/(n+1), free/(n+1)
	case how == "" || how == "normal":
		sum := 0.0
		for _, s := range t.share {
			sum += s
		}
		for i, s := range t.share {
			if at[i] = first; s > 0 {
				t.size[i] += free * s / sum
				first += free * s / sum
			}
		}
		return at
	}
	for i := range at {
		at[i] = first + step*float64(i)
	}
	return at
}

// rowShares is what each row of a grid takes of the room that is left over:
// those with a flexible size, or else the auto ones.
func rowShares(rows []gridTrack) []float64 {
	out := make([]float64, len(rows))
	flexible := false
	for i, t := range rows {
		if t.maxKind == sizeFlex && t.fr > 0 {
			out[i], flexible = t.fr, true
		}
	}
	for i, t := range rows {
		if !flexible && t.maxKind == sizeAuto && t.fit == 0 {
			out[i] = 1
		}
	}
	return out
}

// stretchTracks shares by among the rows of b, which got higher by that.
func (e *engine) stretchTracks(b *Box, by float64) {
	t := *b.tracks
	was := t.size
	t.size = append([]float64(nil), was...)
	at := t.spread(by)
	b.tracks = &t
	if b.cells != nil {
		moved := *b.cells
		moved.rowAt = slices.Clone(moved.rowAt)
		for i := range moved.rowAt {
			moved.rowAt[i] += at[i]
		}
		b.cells = &moved
	}
	for _, it := range t.items {
		last := it.start + it.span - 1
		room := 0.0
		for i := it.start; i <= last; i++ {
			room += t.size[i]
		}
		room += t.gap * float64(it.span-1)
		grown := at[last] + t.size[last] - was[last] - at[it.start]
		shiftBox(it.box, 0, at[it.start])
		if grown -= e.stretchPart(it.box, room); grown > 0 {
			e.moreRoom(it.box, b.Style, grown, room)
		}
	}
}

// turn makes rows of p's columns.
func (p *gridPlaced) turn() {
	p.rowStart, p.colStart = p.colStart, p.rowStart
	p.rowSpan, p.colSpan = p.colSpan, p.rowSpan
}

// own is the style that b was given itself, or nil: a box around bare text
// has the style of its parent, whose margins and place aren't those of the text.
func own(b *Box) *css.Style {
	if b.Anon {
		return nil
	}
	return b.Style
}
