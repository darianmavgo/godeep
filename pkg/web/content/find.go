package content

import (
	"slices"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// Finding text in a page, for the window's find bar and the developer tools.

// FoundPiece is a piece of a match on one line, in CSS pixels of the document.
type FoundPiece struct{ X, Y, W, H float64 }

// Found is one place where the text is.
type Found struct {
	FoundPiece              // the first piece
	More       []FoundPiece // on the lines after it, or in other elements
	Node       *dom.Node
}

// Pieces are all of m.
func (m *Found) Pieces() []FoundPiece { return append([]FoundPiece{m.FoundPiece}, m.More...) }

// FoldRune is r as it is compared: without its case and its accents, as
// Chromium's search does it (text_searcher_icu.cc). 0 is an accent of its own.
func FoldRune(r rune) rune {
	if r < 0x80 {
		if 'A' <= r && r <= 'Z' {
			r += 'a' - 'A'
		}
		return r
	}
	if unicode.Is(unicode.Mn, r) {
		return 0
	}
	if unicode.IsSpace(r) {
		return ' '
	}
	switch r {
	case '‘', '’':
		return '\''
	case '“', '”':
		return '"'
	}
	d, _ := utf8.DecodeRuneInString(norm.NFD.String(string(r)))
	return unicode.ToLower(d)
}

// Fold is s as it is compared.
func Fold(s string) (out []rune) {
	for _, r := range s {
		if r = FoldRune(r); r != 0 {
			out = append(out, r)
		}
	}
	return out
}

// FindText finds query in the text of root's blocks, also where it goes
// over from one element or line into the next.
func FindText(root *layout.Box, query string) []Found {
	q := Fold(query)
	if root == nil || len(q) == 0 {
		return nil
	}
	var out []Found
	seen := map[*layout.Box]bool{}
	type place struct {
		line, run int // run -1: a space between two lines
		from, to  int // in the run's text
	}
	var walk func(b *layout.Box)
	walk = func(b *layout.Box) {
		if b == nil || seen[b] {
			return
		}
		seen[b] = true
		if b.Style != nil && (b.Style.Visibility == "hidden" || b.Style.Visibility == "collapse" || b.Style.Opacity <= 0) {
			return
		}
		var text []rune
		var at []place
		look := func() {
			for i := 0; i+len(q) <= len(text); {
				hit := true
				for k, r := range q {
					if text[i+k] != r {
						hit = false
						break
					}
				}
				if !hit {
					i++
					continue
				}
				var m Found
				var all []FoundPiece
				for k := i; k < i+len(q); {
					p := at[k]
					e := k + 1
					for e < i+len(q) && at[e].line == p.line && at[e].run == p.run {
						e++
					}
					if p.run >= 0 {
						line := b.Lines[p.line]
						run := line.Runs[p.run]
						if m.Node == nil {
							m.Node = run.Node
						}
						all = append(all, findPiece(line, run, p.from, at[e-1].to))
					}
					k = e
				}
				if len(all) > 0 {
					m.FoundPiece, m.More = all[0], all[1:]
					out = append(out, m)
				}
				i += len(q)
			}
			text, at = text[:0], at[:0]
		}
		for li, line := range b.Lines {
			if n := len(text); n > 0 && text[n-1] != ' ' {
				text, at = append(text, ' '), append(at, place{line: li, run: -1})
			}
			for ri, run := range line.Runs {
				if run.Box != nil || run.Img != nil { // the text ends here
					look()
					walk(run.Box)
					continue
				}
				for i, r := range run.Text {
					end := i + utf8.RuneLen(r)
					if r == utf8.RuneError {
						_, n := utf8.DecodeRuneInString(run.Text[i:])
						end = i + n
					}
					if r = FoldRune(r); r == 0 {
						if n := len(at); n > 0 && at[n-1].line == li && at[n-1].run == ri {
							at[n-1].to = end
						}
						continue
					}
					if r == ' ' && len(text) > 0 && at[len(at)-1].run < 0 {
						continue
					}
					text, at = append(text, r), append(at, place{li, ri, i, end})
				}
			}
		}
		look()
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(root)
	return out
}

// findPiece is where the text from..to of run is.
func findPiece(line layout.Line, run layout.Run, from, to int) FoundPiece {
	r := FoundPiece{X: run.X, Y: line.Y, W: run.W, H: line.H}
	if f := run.Face; f != nil {
		r.X += f.Measure(run.Text[:from])
		r.W = f.Measure(run.Text[from:to])
		r.Y, r.H = line.Baseline-run.Rise-f.Ascent, f.Ascent+f.Descent
	} else {
		r.X += run.W * float64(from) / float64(len(run.Text))
		r.W = run.W * float64(to-from) / float64(len(run.Text))
	}
	if r.H <= 0 {
		r.H = 16
	}
	r.W = max(r.W, 2)
	return r
}

// finding is what a client of the developer tools looks for in the page.
type finding struct {
	query string
	box   *layout.Box // that l is of
	l     []Found
	at    int // -1: at none
}

// Find goes to the next place where query is (by 1), or to the one before (-1), from the
// one it was at, which may be of another text, or from what is in view. With "" it ends.
func (p *Page) Find(query string, by int) error {
	was := p.finding
	p.finding = nil
	if p.update != nil {
		defer p.update()
	}
	if query == "" {
		return nil
	}
	f := &finding{query: query, box: p.LayoutBox(p.viewportW, p.lastFocused), at: -1}
	f.l = FindText(f.box, query)
	p.finding = f
	if len(f.l) == 0 {
		return nil
	}
	after := func(m Found) bool { return m.Y >= p.scrollY }
	if was != nil && was.at >= 0 && was.at < len(was.l) {
		o := was.l[was.at]
		if by < 0 {
			after = func(m Found) bool { return m.Y > o.Y-0.5 || m.Y > o.Y-0.5 && m.X > o.X-0.5 }
		} else {
			after = func(m Found) bool { return m.Y > o.Y+0.5 || m.Y > o.Y-0.5 && m.X > o.X+0.5 }
		}
	}
	next := slices.IndexFunc(f.l, after)
	if next < 0 {
		next = len(f.l)
	}
	if by < 0 {
		next += len(f.l) - 1
	}
	f.at = next % len(f.l)
	return p.showFound(f.l[f.at])
}

// showFound brings m into the middle of the window if it isn't in view.
func (p *Page) showFound(m Found) error {
	if m.Node != nil {
		p.showInside(m.Node)
	}
	w, h, x, y := p.Viewport()
	toX, toY := x, y
	if m.Y < y || m.Y+m.H > y+h {
		toY = max(0, m.Y+m.H/2-h/2)
	}
	if m.X < x || m.X+m.W > x+w {
		toX = max(0, m.X+m.W/2-w/2)
	}
	if toX == x && toY == y {
		return nil
	}
	if err := p.EnsureJS(); err != nil || p.Runtime == nil {
		return err
	}
	_, err := p.Runtime.Call("__scrollWindow", toX, toY)
	return err
}

// FoundNow is what a client of the developer tools has found, and which it is at, for the
// window to mark.
func (p *Page) FoundNow() (l []Found, at int) {
	f := p.finding
	if f == nil {
		return nil, -1
	}
	if box := p.lastBox; box != f.box && box != nil {
		f.box, f.l = box, FindText(box, f.query)
		f.at = min(f.at, len(f.l)-1)
	}
	return f.l, f.at
}
