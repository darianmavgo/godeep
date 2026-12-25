package css

import (
	"image/color"
	"math"
	"testing"

	"godeep/pkg/web/dom"
)

func TestSpecificityAndCascade(t *testing.T) {
	doc, err := dom.ParseString(`
		<style>
			p { color: blue; }
			p { color: green; }
			p.note { color: #010101; }
			#a { color: #020202; }
			div.card > p.note { color: #030303; }
			p.imp { color: blue !important; }
			@media print { p { color: white; } }
			@media screen { .screen { color: #040404; } }
		</style>
		<body>
			<p id="a" class="note">x</p>
			<div class="card"><p class="note">y</p><div><p class="note" id="nested">z</p></div></div>
			<p id="b" class="imp" style="color: white">w</p>
			<p id="s" class="screen">s</p>
		</body>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := Parse(UserAgent, OriginUA, &order)
	rules = append(rules, Parse(doc.First("style").TextContent(), OriginAuthor, &order)...)
	styles := Apply(doc, rules)

	a := styles[doc.ByID("a")]
	if a.Color != (color.NRGBA{R: 2, G: 2, B: 2, A: 255}) {
		t.Fatalf("id should beat class, got %+v", a.Color)
	}
	y := doc.First("div").First("p")
	if styles[y].Color != (color.NRGBA{R: 3, G: 3, B: 3, A: 255}) {
		t.Fatalf("child combinator, got %+v", styles[y].Color)
	}
	nested := styles[doc.ByID("nested")]
	if nested.Color != (color.NRGBA{R: 1, G: 1, B: 1, A: 255}) {
		t.Fatalf("grandchild should miss child combinator, got %+v", nested.Color)
	}
	b := styles[doc.ByID("b")]
	if b.Color != (color.NRGBA{R: 0, G: 0, B: 255, A: 255}) {
		t.Fatalf("important beats inline, got %+v", b.Color)
	}
	s := styles[doc.ByID("s")]
	if s.Color != (color.NRGBA{R: 4, G: 4, B: 4, A: 255}) {
		t.Fatalf("screen media, got %+v", s.Color)
	}

	sel, err := parseSelector("div.card > p.note")
	if err != nil {
		t.Fatal(err)
	}
	spec := sel.Spec()
	if spec != [3]int{0, 2, 2} {
		t.Fatalf("spec %v", spec)
	}
}

func TestShorthandAndNamedColor(t *testing.T) {
	doc, err := dom.ParseString(`<div id="o" style="margin: 1px 2px 3px 4px; padding: 5px; border: 2px solid steelblue; font-size: 1.5em; width: 50%"></div>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := Parse(UserAgent, OriginUA, &order)
	styles := Apply(doc, rules)
	o := styles[doc.ByID("o")]
	if o.Margin[0].Value != 1 || o.Margin[1].Value != 2 || o.Margin[2].Value != 3 || o.Margin[3].Value != 4 {
		t.Fatalf("margin %+v", o.Margin)
	}
	if o.Padding[0].Value != 5 || o.Padding[1].Value != 5 {
		t.Fatalf("padding %+v", o.Padding)
	}
	if o.BorderWidth[0] != 2 || o.BorderColor != (color.NRGBA{R: 0x46, G: 0x82, B: 0xb4, A: 255}) {
		t.Fatalf("border %v %+v", o.BorderWidth, o.BorderColor)
	}
	if o.FontSize != 24 { // 1.5em of 16
		t.Fatalf("font %v", o.FontSize)
	}
	if o.Width.Unit != UnitPercent || o.Width.Value != 50 {
		t.Fatalf("width %+v", o.Width)
	}
	if o.Display != "block" {
		t.Fatalf("display %s", o.Display)
	}
}

func TestLaterDeclarationWins(t *testing.T) {
	order := 0
	rules := Parse(`p { color: red } p { color: blue }`, OriginAuthor, &order)
	doc, err := dom.ParseString(`<p id="p">t</p>`)
	if err != nil {
		t.Fatal(err)
	}
	st := Compute(doc.ByID("p"), Initial(), rules)
	if st.Color.B != 255 || st.Color.R != 0 {
		t.Fatalf("%+v", st.Color)
	}
}

func TestParseColor(t *testing.T) {
	c, cur, ok := ParseColor("#abc")
	if !ok || cur || c != (color.NRGBA{R: 0xaa, G: 0xbb, B: 0xcc, A: 255}) {
		t.Fatalf("%+v %v %v", c, cur, ok)
	}
	c, _, ok = ParseColor("rgb(15, 23, 42)")
	if !ok || c != (color.NRGBA{R: 15, G: 23, B: 42, A: 255}) {
		t.Fatalf("rgb %+v", c)
	}
	c, _, ok = ParseColor("rebeccapurple")
	if !ok || c != (color.NRGBA{R: 0x66, G: 0x33, B: 0x99, A: 255}) {
		t.Fatalf("named %+v", c)
	}
}

func TestModernCSSFeatures(t *testing.T) {
	doc, err := dom.ParseString(`
		<style>
			:root { --border: #24262b; --accent-soft: #e8622c24; --radius: 14px; }
			body { font-size: 16px; color: #f2f1ed; }
			h1 { font-size: clamp(1.8rem, 4vw, 2.6rem); }
			.nav { border-bottom: 1px solid var(--border); }
			.hero { background: radial-gradient(120% 140% at 50% -20%, var(--accent-soft), transparent 60%); }
			.grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(260px, 1fr)); gap: 28px 22px; }
			.card { background: 0 0; border: none; border-radius: var(--radius); }
			.thumb { aspect-ratio: 16/9; overflow: hidden; border: 1px solid var(--border); border-radius: var(--radius); }
			.thumb img { object-fit: cover; width: 100%; height: 100%; }
			.badge { position: absolute; inset: 0; }
		</style>
		<body>
			<nav id="nav" class="nav"></nav>
			<section id="hero" class="hero"><h1 id="h1">Title</h1></section>
			<div id="grid" class="grid">
				<button id="card" class="card">
					<span id="thumb" class="thumb"><img id="img" src="x.jpg"><span id="badge" class="badge"></span></span>
				</button>
			</div>
		</body>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := Parse(UserAgent, OriginUA, &order)
	rules = append(rules, Parse(doc.First("style").TextContent(), OriginAuthor, &order)...)
	styles := Apply(doc, rules)

	h1 := styles[doc.ByID("h1")]
	// 4vw at DefaultViewportW=1280 is 51.2px, clamped to 2.6rem = 41.6px.
	if h1.FontSize < 41.5 || h1.FontSize > 41.7 {
		t.Fatalf("h1 clamp font-size: got %v, want ~41.6", h1.FontSize)
	}
	nav := styles[doc.ByID("nav")]
	wantBorder := color.NRGBA{R: 0x24, G: 0x26, B: 0x2b, A: 255}
	if nav.BorderWidth[2] != 1 || nav.BorderWidth[0] != 0 || nav.BorderColors[2] != wantBorder {
		t.Fatalf("nav border-bottom: width=%v colors=%+v", nav.BorderWidth, nav.BorderColors)
	}
	hero := styles[doc.ByID("hero")]
	if len(hero.BG) == 0 || hero.BG[0].Grad == nil {
		t.Fatal("hero has no gradient")
	}
	if g := hero.BG[0].Grad; g.Kind != RadialGradient || g.Stops[0].Color.R != 0xe8 || g.Stops[0].Color.A != 0x24 || g.Stops[1].Pos != (Length{Unit: UnitPercent, Value: 60}) {
		t.Fatalf("hero radial-gradient: %+v", g)
	}
	grid := styles[doc.ByID("grid")]
	if grid.Display != "grid" || grid.RowGap.Px != 28 || grid.ColGap.Px != 22 || grid.GridTemplateCols != "repeat(auto-fill, minmax(260px, 1fr))" {
		t.Fatalf("grid style: display=%s rowGap=%v colGap=%v cols=%q", grid.Display, grid.RowGap, grid.ColGap, grid.GridTemplateCols)
	}
	card := styles[doc.ByID("card")]
	if card.HasBG || card.BorderWidth[0] != 0 || card.BorderRadius.Value != 14 {
		t.Fatalf("card reset: hasBG=%v bw=%v radius=%+v", card.HasBG, card.BorderWidth, card.BorderRadius)
	}
	thumb := styles[doc.ByID("thumb")]
	if thumb.AspectRatio < 1.77 || thumb.AspectRatio > 1.78 || thumb.Overflow != "hidden" || thumb.BorderColors[0] != wantBorder {
		t.Fatalf("thumb: ar=%v overflow=%s border=%+v", thumb.AspectRatio, thumb.Overflow, thumb.BorderColors)
	}
	img := styles[doc.ByID("img")]
	if img.ObjectFit != "cover" {
		t.Fatalf("img object-fit: %q", img.ObjectFit)
	}
	badge := styles[doc.ByID("badge")]
	if badge.Top.Unit != UnitPx || badge.Right.Unit != UnitPx || badge.Bottom.Unit != UnitPx || badge.Left.Unit != UnitPx {
		t.Fatalf("badge inset: top=%+v right=%+v bottom=%+v left=%+v", badge.Top, badge.Right, badge.Bottom, badge.Left)
	}
}

func TestStyleSharingAndPositionalSafety(t *testing.T) {
	// Identical siblings without positional rules should share the exact *Style pointer.
	doc, err := dom.ParseString(`
		<style>.row { color: #112233; } .row .tag { font-weight: 700; }</style>
		<body>
			<div class="row"><span class="tag">a</span></div>
			<div class="row"><span class="tag">b</span></div>
		</body>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := Parse(UserAgent, OriginUA, &order)
	rules = append(rules, Parse(doc.First("style").TextContent(), OriginAuthor, &order)...)
	styles := Apply(doc, rules)
	body := doc.First("body")
	var rows []*dom.Node
	for _, c := range body.Children {
		if c.Type == dom.TypeElement && c.Tag == "div" {
			rows = append(rows, c)
		}
	}
	if len(rows) != 2 || styles[rows[0]] != styles[rows[1]] {
		t.Fatalf("expected identical siblings to share Style pointer")
	}
	if styles[rows[0].First("span")] != styles[rows[1].First("span")] {
		t.Fatalf("expected identical child spans under shared parents to share Style pointer")
	}

	// Positional selector (:first-child) must disable sharing and distinguish siblings.
	doc2, err := dom.ParseString(`
		<style>.row { color: #111111; } .row:first-child { color: #ff0000; }</style>
		<body><div class="row">1</div><div class="row">2</div></body>`)
	if err != nil {
		t.Fatal(err)
	}
	order2 := 0
	rules2 := Parse(UserAgent, OriginUA, &order2)
	rules2 = append(rules2, Parse(doc2.First("style").TextContent(), OriginAuthor, &order2)...)
	styles2 := Apply(doc2, rules2)
	body2 := doc2.First("body")
	var rows2 []*dom.Node
	for _, c := range body2.Children {
		if c.Type == dom.TypeElement && c.Tag == "div" {
			rows2 = append(rows2, c)
		}
	}
	if styles2[rows2[0]].Color.R != 255 || styles2[rows2[1]].Color.R != 0x11 {
		t.Fatalf("positional selector broke under sharing: row0=%+v row1=%+v", styles2[rows2[0]].Color, styles2[rows2[1]].Color)
	}
}

func TestScopeSelectorAndMediaFiltering(t *testing.T) {
	doc, err := dom.ParseString(`
		<style>
			body { background-color: #ffffff; color: #111111; }
			@media (prefers-color-scheme: dark) { body { background-color: #0e0e0e; color: #e3e3e3; } }
			@media (max-width: 600px) { #card { width: 100%; } }
			@media (min-width: 960px) { #card { width: 520px; } }
			#slide { flex: 0 0 100%; overflow-x: hidden; }
		</style>
		<body>
			<div id="card">
				<div id="host"><div class="list"><span class="item" id="hit">ok</span></div></div>
				<div class="list"><span class="item" id="miss">no</span></div>
				<div id="slide"></div>
			</div>
		</body>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := Parse(UserAgent, OriginUA, &order)
	rules = append(rules, Parse(doc.First("style").TextContent(), OriginAuthor, &order)...)
	styles := Apply(doc, rules)

	body := styles[doc.First("body")]
	if body.Background.R != 255 || body.Color.R != 0x11 {
		t.Fatalf("dark mode media query should not apply in default light mode: bg=%+v col=%+v", body.Background, body.Color)
	}
	card := styles[doc.ByID("card")]
	if card.Width.Unit != UnitPx || card.Width.Value != 520 {
		t.Fatalf("desktop min-width:960px should win over max-width:600px: width=%+v", card.Width)
	}
	slide := styles[doc.ByID("slide")]
	if slide.FlexGrow != 0 || slide.FlexShrink != 0 || slide.FlexBasis.Unit != UnitPercent || slide.FlexBasis.Value != 100 || slide.Overflow != "hidden" {
		t.Fatalf("flex: 0 0 100%% + overflow-x: hidden mismatch: grow=%v shrink=%v basis=%+v ov=%q",
			slide.FlexGrow, slide.FlexShrink, slide.FlexBasis, slide.Overflow)
	}

	sels, err := ParseSelectors(":scope .list .item")
	if err != nil {
		t.Fatalf("ParseSelectors(:scope) failed: %v", err)
	}
	host := doc.ByID("host")
	if !MatchAnyScope(sels, doc.ByID("hit"), host) {
		t.Fatalf("expected :scope .list .item to match #hit under #host")
	}
	if MatchAnyScope(sels, doc.ByID("miss"), host) {
		t.Fatalf("expected :scope .list .item NOT to match #miss outside #host")
	}
}

func TestPhysicalLengthUnits(t *testing.T) {
	cases := []struct {
		in   string
		unit Unit
		want float64
	}{
		{"7pt", UnitPx, 7 * 96.0 / 72.0},
		{"10pt", UnitPx, 10 * 96.0 / 72.0},
		{"1pc", UnitPx, 16.0},
		{"1in", UnitPx, 96.0},
		{"2.54cm", UnitPx, 96.0},
		{"25.4mm", UnitPx, 96.0},
		{"10vmin", UnitVmin, 10.0},
	}
	for _, tc := range cases {
		got, ok := ParseLength(tc.in)
		if !ok {
			t.Fatalf("ParseLength(%q) failed", tc.in)
		}
		if got.Unit != tc.unit || math.Abs(got.Value-tc.want) > 0.01 {
			t.Errorf("ParseLength(%q) = {Unit:%v Value:%v}, want {Unit:%v Value:%.3f}",
				tc.in, got.Unit, got.Value, tc.unit, tc.want)
		}
	}
}

func TestTablePresentationalAttrsAndBackgroundURL(t *testing.T) {
	doc, err := dom.ParseString(`
		<style>
			.sub { font-size: 7pt; }
			.arrow { background: url("triangle.svg"), linear-gradient(transparent, transparent) no-repeat; }
		</style>
		<body>
			<table cellpadding="0">
				<tr id="sp" height="5"></tr>
				<tr><td id="r" align="right" class="sub">1.</td><td id="v"><div id="a" class="arrow"></div></td></tr>
			</table>
		</body>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := Parse(UserAgent, OriginUA, &order)
	rules = append(rules, Parse(doc.First("style").TextContent(), OriginAuthor, &order)...)
	styles := Apply(doc, rules)

	r := styles[doc.ByID("r")]
	if math.Abs(r.FontSize-7*96.0/72.0) > 0.05 {
		t.Errorf("#r FontSize = %.2f, want ~9.33", r.FontSize)
	}
	if r.TextAlign != "right" {
		t.Errorf("#r TextAlign = %q, want right", r.TextAlign)
	}
	for i, p := range r.Padding {
		if p.Unit != UnitPx || p.Value != 0 {
			t.Errorf("#r Padding[%d] = %+v, want 0px from cellpadding=0", i, p)
		}
	}
	sp := styles[doc.ByID("sp")]
	if sp.Height.Unit != UnitPx || sp.Height.Value != 5 {
		t.Errorf("#sp Height = %+v, want 5px", sp.Height)
	}
	a := styles[doc.ByID("a")]
	if a.BG[0].URL != "triangle.svg" {
		t.Errorf("#a BackgroundImage = %q, want triangle.svg", a.BG[0].URL)
	}
}
