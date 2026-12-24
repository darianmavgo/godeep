package layout

import (
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/raster"
)

func styled(t *testing.T, html string) (*dom.Node, map[*dom.Node]*css.Style) {
	t.Helper()
	return styledOn(t, css.Screen{}, html)
}

func styledOn(t *testing.T, on css.Screen, html string) (*dom.Node, map[*dom.Node]*css.Style) {
	t.Helper()
	doc, err := dom.ParseString(html)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := css.Parse(css.UserAgent, css.OriginUA, &order)
	if st := doc.First("style"); st != nil {
		rules = append(rules, css.Parse(st.TextContent(), css.OriginAuthor, &order)...)
	}
	return doc, css.ApplyOn(doc, rules, on)
}

func TestBlockStackAndBoxModel(t *testing.T) {
	doc, styles := styled(t, `<body style="margin:0">
		<div id="a" style="height:30px"></div>
		<div id="b" style="height:10px;margin-top:5px"></div>
	</body>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 200)
	a := root.ByID("a")
	b := root.ByID("b")
	if a == nil || b == nil {
		t.Fatal("missing boxes")
	}
	if a.X != 0 || a.Y != 0 || a.H != 30 || a.W != 200 {
		t.Fatalf("a = %+v", *a)
	}
	if b.Y != 35 || b.H != 10 || b.X != 0 || b.W != 200 {
		t.Fatalf("b = x=%v y=%v w=%v h=%v", b.X, b.Y, b.W, b.H)
	}

	doc, styles = styled(t, `<body style="margin:0">
		<div id="o" style="width:100px;padding:10px;border:2px solid black;margin:0">
			<div id="i" style="height:20px"></div>
		</div>
	</body>`)
	root = Layout(doc, styles, nil, skia.NewFonts(), 300)
	o := root.ByID("o")
	in := root.ByID("i")
	if o.W != 124 || o.H != 44 || o.X != 0 || o.Y != 0 {
		t.Fatalf("outer x=%v y=%v w=%v h=%v", o.X, o.Y, o.W, o.H)
	}
	if in.X != 12 || in.Y != 12 || in.H != 20 || in.W != 100 {
		t.Fatalf("inner x=%v y=%v w=%v h=%v", in.X, in.Y, in.W, in.H)
	}
}

func TestInlineWrapAndCenter(t *testing.T) {
	doc, styles := styled(t, `<body style="margin:0">
		<p id="t" style="width:30px;margin:0">aa aa aa aa aa aa</p>
	</body>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 200)
	p := root.ByID("t")
	if p == nil {
		t.Fatal("p")
	}
	if len(p.Lines) < 4 {
		t.Fatalf("lines = %d, want several wrapped lines", len(p.Lines))
	}
	doc, styles = styled(t, `<body style="margin:0"><p id="c" style="width:200px;margin:0;text-align:center">Hi</p></body>`)
	root = Layout(doc, styles, nil, skia.NewFonts(), 400)
	c := root.ByID("c")
	if len(c.Lines) != 1 || len(c.Lines[0].Runs) == 0 {
		t.Fatalf("center lines %+v", c.Lines)
	}
	run := c.Lines[0].Runs[0]
	if run.X <= c.X+c.BorderW[3]+c.Pad[3] {
		t.Fatalf("centered run x=%v box x=%v", run.X, c.X)
	}
}

func TestBodyMargin(t *testing.T) {
	doc, styles := styled(t, `<div id="a" style="height:10px"></div>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 200)
	a := root.ByID("a")
	if a.X != 8 || a.Y != 8 || a.W != 184 {
		t.Fatalf("default body margin: x=%v y=%v w=%v", a.X, a.Y, a.W)
	}
}

func TestFlexBorderBoxVarsAndPosition(t *testing.T) {
	doc, styles := styled(t, `<style>
		:root { --col-w: 100px; --gap: 20px; }
		body { margin: 0; }
		#row { display: flex; gap: var(--gap); width: 320px; }
		#a { width: var(--col-w); padding: 10px; box-sizing: border-box; height: 40px; }
		#b { flex-grow: 1; height: 40px; }
		#rel { position: relative; left: 15px; top: 5px; width: 50px; height: 20px; }
	</style><body>
		<div id="row"><div id="a"></div><div id="b"></div></div>
		<div id="rel"></div>
	</body>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 400)
	a := root.ByID("a")
	b := root.ByID("b")
	rel := root.ByID("rel")
	if a == nil || b == nil || rel == nil {
		t.Fatal("missing flex/rel boxes")
	}
	if a.W != 100 || a.ContentW != 80 {
		t.Fatalf("border-box a: W=%v ContentW=%v, want 100 / 80", a.W, a.ContentW)
	}
	if b.X != 120 || b.W != 200 {
		t.Fatalf("flex item b: X=%v W=%v, want X=120 W=200", b.X, b.W)
	}
	if rel.X != 15 || rel.Y != 45 {
		t.Fatalf("relative rel: X=%v Y=%v, want X=15 Y=45", rel.X, rel.Y)
	}
}

func TestGridFlexShrinkAspectRatioAbsoluteAndInput(t *testing.T) {
	doc, styles := styled(t, `<style>
		* { box-sizing: border-box; }
		body { margin: 0; }
		#hero { display: flex; flex-direction: column; align-items: center; width: 800px; }
		#cta { display: inline-block; padding: 10px 20px; }
		#nav { display: flex; justify-content: space-between; align-items: center; width: 800px; }
		#links { display: flex; gap: 20px; }
		#toolbar { display: flex; justify-content: space-between; align-items: center; width: 800px; gap: 16px; }
		#search { flex: 1; max-width: 360px; padding: 10px 14px; }
		#grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(260px, 1fr)); gap: 28px 22px; width: 1132px; }
		.card { display: flex; flex-direction: column; padding: 0; border: none; }
		.thumb { display: block; position: relative; aspect-ratio: 16/9; overflow: hidden; }
		.badge { position: absolute; bottom: 6px; right: 6px; padding: 2px 6px; }
	</style><body>
		<div id="nav"><a id="brand">Brand</a><div id="links"><a id="l1">Videos</a><a id="l2">Blog</a></div></div>
		<div id="hero"><a id="cta">Subscribe on YouTube</a></div>
		<div id="toolbar"><input id="search" placeholder="Search videos..."><span id="count">72 videos</span></div>
		<div id="grid">
			<div id="c1" class="card"><span id="t1" class="thumb"><span id="b1" class="badge">3:04</span></span></div>
			<div id="c2" class="card"><span id="t2" class="thumb"></span></div>
			<div id="c3" class="card"><span id="t3" class="thumb"></span></div>
			<div id="c4" class="card"><span id="t4" class="thumb"></span></div>
			<div id="c5" class="card"><span id="t5" class="thumb"></span></div>
		</div>
	</body>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 1200)

	// 1. Shrink-to-fit column flex button should not stretch full 800px and should be centered.
	cta := root.ByID("cta")
	if cta == nil || cta.W >= 400 || cta.X < 200 {
		t.Fatalf("cta should shrink-to-fit and center: X=%v W=%v", cta.X, cta.W)
	}

	// 2. Nav justify-content: space-between should push #links to right edge of 800px nav.
	links := root.ByID("links")
	if links == nil || links.X+links.W < 790 || links.W > 300 {
		t.Fatalf("nav links should hug right edge: X=%v W=%v", links.X, links.W)
	}

	// 3. Toolbar #search should clamp to max-width 360px and render placeholder text; #count hugs right edge.
	search := root.ByID("search")
	count := root.ByID("count")
	if search == nil || search.W != 360 || len(search.TextLines()) != 1 || search.TextLines()[0].Runs[0].Text != "Search videos..." {
		t.Fatalf("search input: W=%v lines=%+v", search.W, search.TextLines())
	}
	if count == nil || count.X+count.W < 790 {
		t.Fatalf("count should sit at right edge: X=%v W=%v", count.X, count.W)
	}

	// 4. Grid at 1132px with minmax(260px, 1fr) and colGap=22px -> 4 columns of 266.5px; c5 wraps to row 2.
	c1, c2, c4, c5 := root.ByID("c1"), root.ByID("c2"), root.ByID("c4"), root.ByID("c5")
	if c1.W < 265 || c1.W > 268 {
		t.Fatalf("c1 grid col width: %v, want ~266.5", c1.W)
	}
	if c2.Y != c1.Y || c4.Y != c1.Y {
		t.Fatalf("c1..c4 should share row 1: y=%v,%v,%v", c1.Y, c2.Y, c4.Y)
	}
	if c5.X != c1.X || c5.Y <= c1.Y+c1.H {
		t.Fatalf("c5 should start row 2 below c1: c1=(%v,%v+%v) c5=(%v,%v)", c1.X, c1.Y, c1.H, c5.X, c5.Y)
	}

	// 5. Thumb aspect-ratio 16/9 (~149.9px tall) and badge anchored at bottom:6px right:6px.
	t1, b1 := root.ByID("t1"), root.ByID("b1")
	if t1.H < 148 || t1.H > 152 {
		t.Fatalf("t1 16:9 height: %v, want ~149.9", t1.H)
	}
	if b1.W > 100 || (b1.X+b1.W) < (t1.X+t1.W-8) || (b1.Y+b1.H) < (t1.Y+t1.H-8) {
		t.Fatalf("badge should anchor bottom-right of thumb: t1=(%v,%v,%v,%v) b1=(%v,%v,%v,%v)",
			t1.X, t1.Y, t1.W, t1.H, b1.X, b1.Y, b1.W, b1.H)
	}
}

func TestFlexShrinkZeroCarouselSlides(t *testing.T) {
	html := `<!doctype html><html><head><style>
		* { box-sizing: border-box; margin: 0; padding: 0; }
		#vp { width: 520px; overflow: hidden; }
		#track { display: flex; flex-direction: row; width: 520px; }
		.slide { flex: 0 0 100%; height: 100px; }
	</style></head><body>
		<div id="vp"><div id="track"><div id="s1" class="slide">1</div><div id="s2" class="slide">2</div></div></div>
	</body></html>`
	doc, err := dom.ParseString(html)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := css.Parse(css.UserAgent, css.OriginUA, &order)
	rules = append(rules, css.Parse(doc.First("style").TextContent(), css.OriginAuthor, &order)...)
	styles := css.Apply(doc, rules)
	root := Layout(doc, styles, nil, skia.NewFonts(), 800)
	s1, s2 := root.ByID("s1"), root.ByID("s2")
	if s1 == nil || s2 == nil {
		t.Fatalf("missing slides")
	}
	if s1.W != 520 || s2.W != 520 || s2.X != s1.X+520 {
		t.Fatalf("flex-shrink:0 slides should keep full 520px width: s1=(%v,%v) s2=(%v,%v)", s1.X, s1.W, s2.X, s2.W)
	}
}

func TestFlexAlignItemsStretchCrossAxisHeight(t *testing.T) {
	html := `<!doctype html><html><head><style>
		* { box-sizing: border-box; margin: 0; padding: 0; }
		#outline { display: flex; flex-direction: row; align-items: stretch; width: 370px; height: 56px; }
		#capL { width: 8px; border: 1px solid #ccc; }
		#mid { border-bottom: 1px solid #ccc; }
		#capR { flex-grow: 1; border: 1px solid #ccc; }
	</style></head><body>
		<div id="outline"><div id="capL"></div><div id="mid">Email</div><div id="capR"></div></div>
	</body></html>`
	doc, err := dom.ParseString(html)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := css.Parse(css.UserAgent, css.OriginUA, &order)
	rules = append(rules, css.Parse(doc.First("style").TextContent(), css.OriginAuthor, &order)...)
	styles := css.Apply(doc, rules)
	root := Layout(doc, styles, nil, skia.NewFonts(), 800)
	for _, id := range []string{"capL", "mid", "capR"} {
		b := root.ByID(id)
		if b == nil || b.H != 56 {
			t.Fatalf("#%s height = %v, want 56 (align-items: stretch)", id, b)
		}
	}
}
