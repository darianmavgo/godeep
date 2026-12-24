package css

import (
	"testing"

	"godeep/pkg/web/dom"
)

// sheetStyle is the style of the element #x of html with the rules of sheet.
func sheetStyle(t *testing.T, sheet, html string) *Style {
	t.Helper()
	doc, err := dom.ParseString(html)
	if err != nil {
		t.Fatal(err)
	}
	rules, order := ParseUserAgent()
	for n, st := range Apply(doc, append(rules, Parse(sheet, OriginAuthor, &order)...)) {
		if n.Get("id") == "x" {
			return st
		}
	}
	t.Fatal("no #x")
	return nil
}

func TestLayerOrder(t *testing.T) {
	const x = `<p id=x class=a>text`
	for _, c := range []struct {
		name, sheet string
		width       float64
	}{
		{"what is in no layer wins", `p{width:1px} @layer l{#x{width:2px}}`, 1},
		{"a later layer wins", `@layer a{#x{width:1px}} @layer b{p{width:2px}}`, 2},
		{"the order said first counts", `@layer b,a; @layer a{p{width:1px}} @layer b{#x{width:2px}}`, 1},
		{"a layer that goes on", `@layer a{#x{width:1px}} @layer b{p{width:2px}} @layer a{#x{width:3px}}`, 2},
		{"important ones the other way round", `@layer a{p{width:1px!important}} @layer b{#x{width:2px!important}} #x{width:3px!important}`, 1},
		{"what is right in a layer beats those in it", `@layer a{p{width:1px} @layer in{#x{width:2px}}}`, 1},
	} {
		if st := sheetStyle(t, c.sheet, x); st.Width.Value != c.width {
			t.Errorf("%s: width %v, want %v", c.name, st.Width.Value, c.width)
		}
	}
}

func TestShorthandsWithVariables(t *testing.T) {
	st := sheetStyle(t, `:root{--gap:3px 5px;--line:2px solid red;--grow:2 1 10px;--deco:underline dotted}
		#x{margin-block:var(--gap);border-left:var(--line);flex:var(--grow);text-decoration:var(--deco)}`, `<p id=x>`)
	if st.Margin[0].Value != 3 || st.Margin[2].Value != 5 {
		t.Errorf("margins %v and %v", st.Margin[0].Value, st.Margin[2].Value)
	}
	if st.BorderWidth[3] != 2 || st.BorderColors[3].R != 255 {
		t.Errorf("border %v %v", st.BorderWidth[3], st.BorderColors[3])
	}
	if st.FlexGrow != 2 || st.FlexBasis.Value != 10 {
		t.Errorf("flex %v %v", st.FlexGrow, st.FlexBasis)
	}
	if st.Decoration.Lines != Underline || st.Decoration.Style != "dotted" {
		t.Errorf("decoration %+v", st.Decoration)
	}
}

func TestMathFunctions(t *testing.T) {
	for in, want := range map[string]float64{
		"mod(21px, 14px)": 7, "mod(-5px, 3px)": 1, "rem(-5px, 3px)": -2, "calc(mod(21px,14px)/2)": 3.5,
		"round(7px, 5px)": 5, "round(up, 7px, 5px)": 10, "round(down, 9px, 5px)": 5, "abs(-4px)": 4, "hypot(3px, 4px)": 5,
	} {
		l, ok := ParseLength(in)
		if got, _ := Resolve(l, 16, 0); !ok || got != want {
			t.Errorf("%s = %v, want %v", in, got, want)
		}
	}
}

func TestMonospaceSize(t *testing.T) {
	for sheet, want := range map[string]float64{
		`#x{font-family:monospace}`: 13, `#x{font-family:monospace,monospace}`: 16, `body{font-size:20px}#x{font-family:monospace}`: 20,
		`#x{font-family:monospace;font-size:2em}`: 26, `#x{font-family:monospace;font-size:15px}`: 15, `#x{font:medium monospace}`: 13,
	} {
		if st := sheetStyle(t, sheet, `<body><p id=x>`); st.FontSize != want {
			t.Errorf("%s: %v, want %v", sheet, st.FontSize, want)
		}
	}
	if st := sheetStyle(t, `#x{font-family:Arial}`, `<pre><p id=x>`); st.FontSize != 16 {
		t.Errorf("in monospace text: %v", st.FontSize)
	}
}

func TestDecoration(t *testing.T) {
	st := sheetStyle(t, `#x{text-decoration:underline line-through wavy red 3px}`, `<a href=y id=x>`)
	if d := st.Decoration; d.Lines != Underline|LineThrough || d.Style != "wavy" || !d.HasColor || d.Color.R != 255 || d.Thick.Value != 3 {
		t.Errorf("%+v", d)
	}
	if st := sheetStyle(t, ``, `<a href=y id=x>`); st.Decoration.Lines != Underline {
		t.Error("a link has no line below it")
	}
	if st := sheetStyle(t, `a{text-decoration:none}`, `<a href=y id=x>`); st.Decoration.Lines != 0 {
		t.Error("none doesn't take the line away")
	}
}

func TestClipShapes(t *testing.T) {
	within := func(decl string) [4]float64 {
		st := sheetStyle(t, `#x{position:absolute;`+decl+`}`, `<p id=x>`)
		if st.Clip == nil {
			return [4]float64{-1}
		}
		x0, y0, x1, y1, _, _ := st.Clip.Within(100, 60, 16)
		return [4]float64{x0, y0, x1, y1}
	}
	for decl, want := range map[string][4]float64{
		"clip:rect(0 0 0 0)":                        {0, 0, 0, 0},
		"clip:rect(5px, auto, 30px, 2px)":           {2, 5, 100, 30},
		"clip-path:inset(10% 5px round 4px)":        {5, 6, 95, 54},
		"clip-path:circle(20px)":                    {30, 10, 70, 50},
		"clip-path:circle()":                        {20, 0, 80, 60},
		"clip-path:circle(10px at left 20px)":       {-10, 10, 10, 30},
		"clip-path:polygon(50% 0,100% 100%,0 100%)": {0, 0, 100, 60},
		"clip-path:none":                            {-1},
	} {
		if got := within(decl); got != want {
			t.Errorf("%s: %v, want %v", decl, got, want)
		}
	}
}

func TestOnePositionIsForTheOtherAxisToo(t *testing.T) {
	for _, decl := range []string{"background-image:url(a.png);background-position:0", "background:url(a.png) no-repeat 0"} {
		st := sheetStyle(t, `#x{`+decl+`}`, `<p id=x>`)
		if st.BG[0].X.Value != 0 || st.BG[0].Y != (Length{Unit: UnitPercent, Value: 50}) {
			t.Errorf("%s: %+v", decl, st.BG)
		}
	}
}

func TestPlaceholderStyle(t *testing.T) {
	st := sheetStyle(t, `#x{color:red} #x::-webkit-input-placeholder{font-style:italic}`, `<input id=x>`)
	if p := st.Placeholder; p == nil || p.FontStyle != "italic" || p.Color.R != 0x75 {
		t.Errorf("%+v", p)
	}
}

func TestBorderStyleAndWidth(t *testing.T) {
	for decl, want := range map[string]struct {
		width [4]float64
		style string
	}{
		"border-width:1px":                                       {[4]float64{}, "none"},
		"border-style:solid":                                     {[4]float64{3, 3, 3, 3}, "solid"},
		"border:dashed red":                                      {[4]float64{3, 3, 3, 3}, "dashed"},
		"border:1px solid;border-style:none dotted":              {[4]float64{0, 1, 0, 1}, "none dotted"},
		"border:1px solid;border-top:0":                          {[4]float64{0, 1, 1, 1}, "none solid solid"},
		"border-top-width:2px;border-top-style:var(--no,double)": {[4]float64{2, 0, 0, 0}, "double none none"},
		"border-block-end:4px ridge":                             {[4]float64{0, 0, 4, 0}, "none none ridge"},
	} {
		st := sheetStyle(t, `#x{`+decl+`}`, `<p id=x>`)
		if got := st.Computed("border-style", nil); st.BorderWidth != want.width || got != want.style {
			t.Errorf("%s: %v %s", decl, st.BorderWidth, got)
		}
	}
}

func TestQuotesInURL(t *testing.T) {
	for in, want := range map[string]string{
		`url("data:image/svg+xml,<svg a=\"b\"/>")`: `data:image/svg+xml,<svg a="b"/>`,
		`url('it\'s.png') no-repeat`:               `it's.png`,
		`url("a\20 b.png")`:                        `a b.png`,
	} {
		if got := parseBackgroundURL(in); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
}

// The end of a script's selector closes what is open in it.
func TestSelectorEnd(t *testing.T) {
	for s, ok := range map[string]bool{
		`[class^="go-Main"`: true, `[class^="go-Main`: true, `[id`: true, `a:not(.b`: true, `li:nth-child(2n`: true,
		`[`: false, `a:not(`: false, `a]`: false, `a:nope(b`: false, `[a=`: false,
	} {
		if _, err := ParseSelectors(s); (err == nil) != ok {
			t.Errorf("%s: %v", s, err)
		}
	}
}
