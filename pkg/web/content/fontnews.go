package content

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	skia "github.com/darianmavgo/gomium/web/raster"
)

// FontNews is a web font that has come, for the developer tools (CSS.FontFace).
type FontNews struct {
	Family, Style, Weight, Stretch, Display, Range, URL string

	Platform string // the family that its file is of
	Axes     []skia.FontAxis
}

// weightText and slantText are what scripts read of the FontFace f.
func weightText(f *css.FontFace) string {
	switch {
	case f.AnyWeight:
		return "normal"
	case f.MaxWeight != f.MinWeight:
		return fmt.Sprint(f.MinWeight, " ", f.MaxWeight)
	}
	return fmt.Sprint(f.MinWeight)
}

func slantText(f *css.FontFace) string {
	if f.Italic {
		return "italic"
	}
	return "normal"
}

func newsOf(f *css.FontFace, url string, data []byte) *FontNews {
	n := &FontNews{Family: f.Name, Style: slantText(f), Weight: weightText(f), Stretch: cmp.Or(f.Stretch, "normal"), Display: cmp.Or(f.Display, "auto"), Range: "U+0-10FFFF", URL: url}
	if len(f.Ranges) > 0 {
		var l []string
		for _, r := range f.Ranges {
			if r[0] == r[1] {
				l = append(l, fmt.Sprintf("U+%X", r[0]))
			} else {
				l = append(l, fmt.Sprintf("U+%X-%X", r[0], r[1]))
			}
		}
		n.Range = strings.Join(l, ", ")
	}
	n.Platform, n.Axes = skia.AboutFont(data)
	return n
}

// LookWatcher hears of what the look of a page depends on beside its sheets. Both are called
// on the goroutine that has the page, maybe while it finds its styles.
type LookWatcher struct {
	Fonts func(*FontNews) // a font has come, or with nil other fonts are to be had than before
	Media func()          // a media query may have another answer
}

// WatchLooks has w told until stop.
func (p *Page) WatchLooks(w *LookWatcher) (stop func()) {
	p.sheets.looks = append(p.sheets.looks, w)
	return func() {
		p.sheets.looks = slices.DeleteFunc(slices.Clone(p.sheets.looks), func(o *LookWatcher) bool { return o == w })
	}
}

// LoadedFonts are the fonts of p's style sheets that have come.
func (p *Page) LoadedFonts() (l []*FontNews) {
	for _, f := range p.webFonts {
		if f.news != nil && f.script == 0 {
			l = append(l, f.news)
		}
	}
	return l
}

func (p *Page) fontsAreOther(n *FontNews) {
	for _, w := range p.sheets.looks {
		if w.Fonts != nil {
			w.Fonts(n)
		}
	}
}

func (p *Page) mediaIsOther() {
	for _, w := range p.sheets.looks {
		if w.Media != nil {
			w.Media()
		}
	}
}

// sheetLost keeps that the file of the link n can't be had, whose sheet is an empty one for
// the developer tools. Scripts don't see it.
func (p *Page) sheetLost(n *dom.Node) {
	if n.Tag != "link" || !hasWord(n.Get("rel"), "stylesheet") || p.sheets.of[n] != nil || p.sheets.lost[n] != nil {
		return
	}
	if p.sheets.lost == nil {
		p.sheets.lost = map[*dom.Node]*sheet{}
	}
	p.sheets.lost[n] = &sheet{owner: n, failed: true}
	for _, w := range p.sheets.watch {
		(*w)()
	}
}
