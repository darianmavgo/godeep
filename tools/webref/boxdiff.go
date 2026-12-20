package webref

import (
	"math"
)

const defaultBoxThresholdPx = 2.0

// Rect represents a layout box rectangle in CSS pixels.
type Rect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// DOMBox represents a DOM node's selector path, bounding rectangle, computed
// styles, and child boxes.
type DOMBox struct {
	Path          string            `json:"path"`
	Rect          Rect              `json:"rect"`
	ComputedStyle map[string]string `json:"computed_style,omitempty"`
	Children      []*DOMBox         `json:"children,omitempty"`
}

// BoxDelta reports a root diverging DOM box whose geometry exceeds the
// configured threshold or whose computed style differs. Cascading shifts inside
// its subtree are collapsed into SuppressedDescendants.
type BoxDelta struct {
	Path                  string               `json:"path"`
	RefRect               Rect                 `json:"ref_rect"`
	GotRect               Rect                 `json:"got_rect"`
	StyleDeltas           map[string][2]string `json:"style_deltas,omitempty"`
	SuppressedDescendants int                  `json:"suppressed_descendants"`
}

// DiffBoxes walks matching DOM paths in ref and got, returning only the root
// diverging ancestor boxes. If thresholdPx <= 0, a default threshold of 2.0px
// is used.
func DiffBoxes(ref, got *DOMBox, thresholdPx float64) []BoxDelta {
	if thresholdPx <= 0 {
		thresholdPx = defaultBoxThresholdPx
	}
	var deltas []BoxDelta
	diffBoxPair(ref, got, thresholdPx, &deltas)
	return deltas
}

func diffBoxPair(ref, got *DOMBox, thresholdPx float64, out *[]BoxDelta) {
	if ref == nil && got == nil {
		return
	}
	if ref == nil {
		*out = append(*out, BoxDelta{
			Path:                  got.Path,
			GotRect:               got.Rect,
			StyleDeltas:           map[string][2]string{"presence": {"missing", "present"}},
			SuppressedDescendants: countAllDescendants(got),
		})
		return
	}
	if got == nil {
		*out = append(*out, BoxDelta{
			Path:                  ref.Path,
			RefRect:               ref.Rect,
			StyleDeltas:           map[string][2]string{"presence": {"present", "missing"}},
			SuppressedDescendants: countAllDescendants(ref),
		})
		return
	}
	if ref.Path != got.Path {
		diffBoxPair(ref, nil, thresholdPx, out)
		diffBoxPair(nil, got, thresholdPx, out)
		return
	}

	geomChanged := rectDiverges(ref.Rect, got.Rect, thresholdPx)
	styleDeltas := diffStyles(ref.ComputedStyle, got.ComputedStyle)
	if geomChanged || len(styleDeltas) > 0 {
		*out = append(*out, BoxDelta{
			Path:                  ref.Path,
			RefRect:               ref.Rect,
			GotRect:               got.Rect,
			StyleDeltas:           styleDeltas,
			SuppressedDescendants: countDivergingDescendants(ref, got, thresholdPx),
		})
		return
	}

	for _, pair := range matchChildren(ref.Children, got.Children) {
		diffBoxPair(pair.ref, pair.got, thresholdPx, out)
	}
}

type boxPair struct {
	ref *DOMBox
	got *DOMBox
}

// matchChildren pairs children by Path in FIFO order so duplicate sibling
// paths (such as repeated li elements) line up deterministically, while
// reordered or extra nodes still match by path.
func matchChildren(refChildren, gotChildren []*DOMBox) []boxPair {
	gotByPath := make(map[string][]*DOMBox, len(gotChildren))
	gotTotals := make(map[string]int, len(gotChildren))
	for _, c := range gotChildren {
		if c == nil {
			continue
		}
		gotByPath[c.Path] = append(gotByPath[c.Path], c)
		gotTotals[c.Path]++
	}

	pairs := make([]boxPair, 0, max(len(refChildren), len(gotChildren)))
	for _, rc := range refChildren {
		if rc == nil {
			continue
		}
		queue := gotByPath[rc.Path]
		if len(queue) > 0 {
			gc := queue[0]
			gotByPath[rc.Path] = queue[1:]
			pairs = append(pairs, boxPair{ref: rc, got: gc})
		} else {
			pairs = append(pairs, boxPair{ref: rc})
		}
	}

	consumed := make(map[string]int, len(gotByPath))
	for _, gc := range gotChildren {
		if gc == nil {
			continue
		}
		rem := len(gotByPath[gc.Path])
		if rem == 0 {
			continue
		}
		pos := consumed[gc.Path]
		consumed[gc.Path] = pos + 1
		if pos >= gotTotals[gc.Path]-rem {
			pairs = append(pairs, boxPair{got: gc})
		}
	}
	return pairs
}

func countDivergingDescendants(ref, got *DOMBox, thresholdPx float64) int {
	count := 0
	for _, pair := range matchChildren(ref.Children, got.Children) {
		switch {
		case pair.ref == nil:
			count += 1 + countAllDescendants(pair.got)
		case pair.got == nil:
			count += 1 + countAllDescendants(pair.ref)
		default:
			if rectDiverges(pair.ref.Rect, pair.got.Rect, thresholdPx) || len(diffStyles(pair.ref.ComputedStyle, pair.got.ComputedStyle)) > 0 {
				count++
			}
			count += countDivergingDescendants(pair.ref, pair.got, thresholdPx)
		}
	}
	return count
}

func countAllDescendants(node *DOMBox) int {
	if node == nil {
		return 0
	}
	total := 0
	for _, c := range node.Children {
		if c == nil {
			continue
		}
		total += 1 + countAllDescendants(c)
	}
	return total
}

func rectDiverges(a, b Rect, thresholdPx float64) bool {
	return math.Abs(a.X-b.X) > thresholdPx ||
		math.Abs(a.Y-b.Y) > thresholdPx ||
		math.Abs(a.W-b.W) > thresholdPx ||
		math.Abs(a.H-b.H) > thresholdPx
}

func diffStyles(ref, got map[string]string) map[string][2]string {
	if len(ref) == 0 && len(got) == 0 {
		return nil
	}
	var out map[string][2]string
	for k, rv := range ref {
		gv := got[k]
		if rv != gv {
			if out == nil {
				out = make(map[string][2]string)
			}
			out[k] = [2]string{rv, gv}
		}
	}
	for k, gv := range got {
		if _, ok := ref[k]; ok {
			continue
		}
		if gv != "" {
			if out == nil {
				out = make(map[string][2]string)
			}
			out[k] = [2]string{"", gv}
		}
	}
	return out
}
