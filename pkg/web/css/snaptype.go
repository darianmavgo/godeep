package css

import (
	"strings"
	"sync/atomic"

	snaps "godeep/pkg/web/snap"
)

var snapSeen atomic.Bool

// SnapSeen reports whether a scroll-snap-type or a scroll-initial-target has been
// read so far.
// Pages without one can answer some questions without a layout.
func SnapSeen() bool { return snapSeen.Load() }

// SnapType is a scroll-snap-type.
type SnapType struct {
	Axis  string // "" for none, or x, y, block, inline, both or pair
	Loose bool   // proximity
}

func (t SnapType) String() string {
	if t.Axis == "" {
		return "none"
	}
	if t.Loose {
		return t.Axis
	}
	return t.Axis + " mandatory"
}

// Axes are those that a box of this type snaps on, and whether they go together.
func (t SnapType) Axes() (x, y, pair bool) {
	pair = t.Axis == "pair"
	both := pair || t.Axis == "both"
	return both || t.Axis == "x" || t.Axis == "inline", both || t.Axis == "y" || t.Axis == "block", pair
}

// ParseSnapType reads the value of scroll-snap-type.
func ParseSnapType(val string) (t SnapType, ok bool) {
	f := strings.Fields(strings.ToLower(val))
	if len(f) == 1 && f[0] == "none" {
		return t, true
	}
	if len(f) == 0 || len(f) > 2 {
		return t, false
	}
	snapSeen.Store(true)
	switch f[0] {
	case "x", "y", "block", "inline", "both", "pair":
	default:
		return t, false
	}
	return SnapType{Axis: f[0], Loose: len(f) == 1 || f[1] == "proximity"}, len(f) == 1 || f[1] == "proximity" || f[1] == "mandatory"
}

var snapAligns = map[string]snaps.Align{"none": snaps.None, "start": snaps.Start, "center": snaps.Center, "end": snaps.End}

func snapAlign(val string) (a [2]snaps.Align, ok bool) {
	f := strings.Fields(strings.ToLower(val))
	if len(f) == 1 {
		f = append(f, f[0])
	}
	if len(f) != 2 {
		return a, false
	}
	x, okX := snapAligns[f[0]]
	y, okY := snapAligns[f[1]]
	return [2]snaps.Align{x, y}, okX && okY
}

// setSnap gives st what scrolling to it, and in it, goes by.
func (st *Style) setSnap(has func(propID) bool, val func(propID) string) {
	for i := range propID(4) {
		for id, to := range map[propID]*Length{propScrollMarginTop + i: &st.ScrollMargin[i], propScrollPadTop + i: &st.ScrollPad[i]} {
			if has(id) {
				if l, ok := parseLen(strings.TrimSpace(val(id))); ok {
					*to = l
				}
			}
		}
	}
	if has(propSnapType) {
		st.SnapType, _ = ParseSnapType(val(propSnapType))
	}
	if has(propSnapAlign) {
		st.SnapAlign, _ = snapAlign(val(propSnapAlign))
	}
	if has(propScrollFirst) {
		st.ScrollFirst = strings.EqualFold(strings.TrimSpace(val(propScrollFirst)), "nearest")
	}
	if has(propSnapStop) {
		st.SnapStop = strings.EqualFold(strings.TrimSpace(val(propSnapStop)), "always")
	}
}
