package v8

import (
	"cmp"
	"slices"

	"godeep/pkg/web/v8/ignition"
)

// How often the blocks of a function have run, as the ranges that the developer tools
// show: the second half of V8's debug-coverage.cc. Each range holds until the next one
// inside it says otherwise.

type block = ignition.BlockCount

// blocksOf takes the counts of ba, which has some, for the function f. Its first is of
// the function itself. Offsets are in bytes.
func blocksOf(ba *ignition.BytecodeArray, f *FunctionCoverage, counts bool) []block {
	l := slices.Clone(ba.Blocks)
	clear := func(ba *ignition.BytecodeArray) {
		for i := range ba.Blocks {
			ba.Blocks[i].Count = 0
		}
	}
	clear(ba)
	for _, s := range ba.SubFuncs {
		if s.Part && s.Compiled != nil && len(s.Blocks) > 0 {
			l = append(l, s.Blocks[1:]...)
			clear(s)
		}
	}
	if !counts {
		for i := range l {
			l[i].Count = min(l[i].Count, 1)
		}
	}
	f.Count = l[0].Count
	t := &blockTree{fn: block{From: f.Start, To: f.End, Count: f.Count}, l: l[1:]}
	t.sort()
	t.each(func() { // one that begins with another only splits what is around both
		if t.at > 0 && t.here().To == -1 && t.here().From == t.l[t.at-1].From {
			t.drop = true
		}
	})
	t.each(func() {
		switch b := t.here(); {
		case b.From >= f.End:
			t.drop = true
		case b.To != -1:
		case t.inside():
			b.To = t.l[t.at+1].From
		case len(t.around) == 1:
			b.To = f.End - 1 // the closing brace is never shown as unused
		default:
			b.To = t.parent().To
		}
	})
	joined := func() {
		if b := t.here(); t.inside() {
			if next := &t.l[t.at+1]; next.From == b.To && next.Count == b.Count {
				next.From, t.drop = b.From, true
			}
		}
	}
	t.each(joined)
	t.sort()
	t.each(func() {
		if b := t.here(); t.at+1 < len(t.l) {
			if next := &t.l[t.at+1]; next.From == b.From && next.To == b.To {
				next.Count, t.drop = max(next.Count, b.Count), true
			}
		}
	})
	t.each(func() { t.drop = t.parent().Count == t.here().Count })
	t.each(joined)
	t.each(func() { t.drop = t.here().Count == 0 && t.parent().Count == 0 })
	t.each(func() { t.drop = t.here().From == t.here().To })
	return t.l
}

// blockTree goes over the ranges of a function, each after the one it is in (V8's
// CoverageBlockIterator).
type blockTree struct {
	fn     block
	l      []block
	at     int
	around []block
	drop   bool // the one it is at goes away
}

func (t *blockTree) sort() {
	slices.SortStableFunc(t.l, func(a, b block) int { return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(b.To, a.To)) })
}

func (t *blockTree) each(f func()) {
	kept := 0
	t.around = append(t.around[:0], t.fn)
	for t.at = range t.l {
		for len(t.around) > 1 && t.around[len(t.around)-1].To <= t.here().From {
			t.around = t.around[:len(t.around)-1]
		}
		t.drop = false
		if f(); !t.drop {
			b := *t.here()
			t.around = append(t.around, b)
			t.l[kept] = b
			kept++
		}
	}
	t.l = t.l[:kept]
}

func (t *blockTree) here() *block  { return &t.l[t.at] }
func (t *blockTree) parent() block { return t.around[len(t.around)-1] }

// inside reports whether the next range begins in the one around this one.
func (t *blockTree) inside() bool {
	return t.at+1 < len(t.l) && t.l[t.at+1].From < t.parent().To
}
