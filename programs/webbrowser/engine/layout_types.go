package engine

// Types and entry points that layout.go already calls. They were not
// defined, so the package did not build. Inline text, tables and list
// markers still have no placement; these entry points keep the cursor
// where it is so a call does not panic.

// line is one line box produced by inline layout.
type line struct {
	x, y, h  float64
	baseline float64
	frags    []*fragment
}

// fragment is one inline box's slice of a line.
type fragment struct {
	x, y     float64
	baseline float64
	children []*fragment
}

// borderEdge is one side of a collapsed cell border.
type borderEdge struct {
	halfIn float64
}

// tableLayout is the geometry of a laid-out table.
type tableLayout struct {
	collapse  bool
	outerHalf [4]float64
}

func (t *tableLayout) move(dx, dy float64) {}

// collapsedSet reports whether this cell uses collapsed border edges.
func (b *box) collapsedSet() bool { return false }

func (l *layouter) layoutFlowTable(b *box, cb cbox, y float64, adj []float64, fc *floatCtx) blockResult {
	return blockResult{next: y, adj: adj}
}

func (l *layouter) placeOutsideMarker(b *box) {}

func (l *layouter) layoutInlineContent(b *box, y float64, adj []float64, fc *floatCtx) blockResult {
	return blockResult{next: y, adj: adj}
}

func (l *layouter) layoutTable(b *box, cb cbox, y float64, shrink bool) {}

func (l *layouter) intrinsic(b *box) (float64, float64) { return 0, 0 }
