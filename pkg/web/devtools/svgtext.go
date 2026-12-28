package devtools

import (
	"slices"

	"github.com/darianmavgo/gomium/web/dom"
)

// wordQuads are the boxes of n in the tab's window if it is a text of a drawing, or a part
// of one, which has one for each piece of it. x and y are where they end and w and h how
// large they are together, in the units of the text.
func (t *Nodes) wordQuads(n *dom.Node) (l []quad, x, y, w, h float64) {
	if n.NS != "svg" || n.Tag != "text" && n.Tag != "tspan" {
		return
	}
	p := t.Page(n)
	if p == nil || p.BoxName(n) == "" {
		return
	}
	v, err := t.do(n, "words")
	if err != nil {
		return
	}
	pieces, _ := v.([]any)
	if len(pieces) == 0 && n.Tag == "text" {
		pieces = []any{[]any{0.0, 0.0, 0.0, 0.0}}
	}
	var all [4]float64
	for i, one := range pieces {
		var r [4]float64
		at, _ := one.([]any)
		for j := range min(len(at), 4) {
			switch f := at[j].(type) {
			case float64:
				r[j] = f
			case int64:
				r[j] = float64(f)
			case int:
				r[j] = float64(f)
			}
		}
		q, ok := p.PartQuad(n, r[0], r[1], r[2], r[3])
		if !ok {
			return nil, 0, 0, 0, 0
		}
		t.out(p, &q)
		l = append(l, q)
		if r[2], r[3] = r[0]+r[2], r[1]+r[3]; i == 0 {
			all = r
		}
		all = [4]float64{min(all[0], r[0]), min(all[1], r[1]), max(all[2], r[2]), max(all[3], r[3])}
	}
	return l, all[2], all[3], all[2] - all[0], all[3] - all[1]
}

// extent is how wide and high the rectangle around l is.
func extent(l []quad) (w, h float64) {
	var xs, ys []float64
	for _, q := range l {
		xs, ys = append(xs, q[0], q[2], q[4], q[6]), append(ys, q[1], q[3], q[5], q[7])
	}
	return slices.Max(xs) - slices.Min(xs), slices.Max(ys) - slices.Min(ys)
}
