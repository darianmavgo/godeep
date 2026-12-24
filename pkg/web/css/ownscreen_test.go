package css

import (
	"math"
	"sync"
	"testing"

	"godeep/pkg/web/dom"
)

func TestViewUnitsToPx(t *testing.T) {
	on := &Screen{W: 1000, H: 500}
	for v, want := range map[string]string{
		"50vw":                          "500px",
		"-5VW":                          "-50px",
		"+.5vh":                         "2.5px",
		"calc(100vw - 20px)":            "calc(1000px - 20px)",
		"min(10vmin,10vmax) 100dvh":     "min(50px,100px) 500px",
		"1fr minmax(0,20svw)":           "1fr minmax(0,200px)",
		`"5vw" url(a 5vw.png) 1lvh`:     `"5vw" url(a 5vw.png) 5px`,
		"gap-5vw a5vw #5vw 5vwx 5px 5v": "gap-5vw a5vw #5vw 5vwx 5px 5v",
		"translate(1e1vw)":              "translate(100px)",
	} {
		if got := on.toPx(v); got != want {
			t.Errorf("%s: %s, want %s", v, got, want)
		}
	}
}

// Pages on different screens are styled beside each other, and each by its own.
func TestStylersBesideEachOther(t *testing.T) {
	const sheet = `div { width: 50vw; height: calc(10vh + 1px); border: 1.75px solid; background-image: image-set("a.png" 1x, "b.png" 2x) }
		p { padding-left: var(--w); --w: 10vmin; font-size: medium } @media (max-width: 40em) { p { margin-left: 7px } }`
	var all sync.WaitGroup
	for i := range 8 {
		all.Go(func() {
			on := Screen{W: 400 + 100*float64(i), H: 300 + 10*float64(i), Ratio: float64(1 + i%2), Text: 16 + i, Fixed: 13}
			order := 0
			rules := Parse(sheet, OriginAuthor, &order)
			doc, err := dom.ParseString(`<div><p>text</p></div>`)
			if err != nil {
				t.Error(err)
				return
			}
			s := NewStyler(NewRuleSet(rules))
			for range 50 {
				s.SetScreen(on)
				s.Update(doc)
				div, p := s.Styles[doc.First("div")], s.Styles[doc.First("p")]
				w, _ := Resolve(div.Width, 16, 0)
				h, _ := Resolve(div.Height, 16, 0)
				pad, _ := Resolve(p.Padding[3], 16, 0)
				left, _ := Resolve(p.Margin[3], 16, 0)
				border, picture := 1.0, "a.png"
				if on.Ratio == 2 {
					border, picture = 1.5, "b.png"
				}
				small := on.W <= 40*float64(on.Text)
				if w != on.W/2 || math.Abs(h-on.H/10-1) > 1e-9 || div.BorderWidth[0] != border || div.BG[0].URL != picture ||
					math.Abs(pad-on.H/10) > 1e-9 || p.FontSize != float64(on.Text) || (left == 7) != small {
					t.Errorf("on %+v: %v x %v, border %v, %v, padding %v, text %v, margin %v", on, w, h, div.BorderWidth[0], div.BG[0].URL, pad, p.FontSize, left)
					return
				}
				on.W++
			}
		})
	}
	all.Wait()
}
