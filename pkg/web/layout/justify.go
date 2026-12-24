package layout

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"godeep/pkg/web/css"
)

// justify makes the white space of a line wider, so that it is full, and the
// room between Chinese and Japanese characters, which have no white space.
func (ln *built) justify(block *css.Style, maxW float64) {
	room := maxW - ln.width
	if room <= 0 || strings.HasPrefix(block.WhiteSpace, "pre") || block.WhiteSpace == "break-spaces" {
		return
	}
	var runs []Run
	var gaps []int // the runs that get wider
	for _, r := range ln.runs {
		if r.Text == "" || !strings.ContainsFunc(r.Text, func(c rune) bool { return isGap(c) }) {
			runs = append(runs, r)
			continue
		}
		from := 0
		part := func(to int, wide bool) {
			if to == from {
				return
			}
			p := r
			p.Text = r.Text[from:to]
			if from > 0 || to < len(r.Text) {
				p.W = r.Face.Measure(p.Text)
			}
			if wide {
				gaps = append(gaps, len(runs))
			}
			runs = append(runs, p)
			from = to
		}
		for i, c := range r.Text {
			if !isGap(c) {
				continue
			}
			if unicode.IsSpace(c) {
				part(i, false)
			}
			part(i+utf8.RuneLen(c), true)
		}
		part(len(r.Text), false)
	}
	// Nothing goes behind the last character.
	if n := len(gaps); n > 0 && gaps[n-1] == len(runs)-1 {
		gaps = gaps[:n-1]
	}
	if len(gaps) == 0 {
		return
	}
	each := room / float64(len(gaps))
	for _, i := range gaps {
		runs[i].W += each
	}
	ln.runs, ln.width = runs, maxW
}

// isGap reports whether a line can get wider behind c.
func isGap(c rune) bool {
	return c == ' ' || c == '\u00a0' || c >= 0x3000 && c <= 0x30ff || c >= 0x3400 && c <= 0x9fff || c >= 0xf900 && c <= 0xfaff || c >= 0xff00 && c <= 0xff60 || c >= 0x20000 && c <= 0x3ffff
}
