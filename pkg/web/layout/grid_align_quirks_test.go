package layout

import (
	"image"
	"math"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

func applyDocStyles(doc *dom.Node) map[*dom.Node]*css.Style {
	order := 0
	rules := css.Parse(css.UserAgent+css.QuirkySheet, css.OriginUA, &order)
	if st := doc.First("style"); st != nil {
		rules = append(rules, css.Parse(st.TextContent(), css.OriginAuthor, &order)...)
	}
	return css.NewRuleSet(rules).Apply(doc)
}

func TestGridJustifyItemsCenterAndAutoMarginTop(t *testing.T) {
	doc, err := dom.ParseString(`<!doctype html><html><head><style>
		html, body { margin: 0; padding: 0; }
		.wrap {
			display: grid;
			justify-items: center;
			align-items: center;
			grid-template-rows: minmax(0, 1fr);
			padding: 0 96px;
			height: 160px;
			box-sizing: border-box;
		}
		.logo-box {
			grid-area: 1/1;
			height: 100%;
			max-height: 92px;
			margin-top: auto;
		}
		.overlay {
			grid-area: 1/1;
			height: 40px;
		}
	</style></head><body>
		<div class="wrap">
			<div id="logo-box" class="logo-box"><img id="logo" width="272" height="92"></div>
			<div id="overlay" class="overlay"></div>
		</div>
	</body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	styles := applyDocStyles(doc)
	logoNode := doc.ByID("logo")
	replaced := map[*dom.Node]image.Image{
		logoNode: image.NewNRGBA(image.Rect(0, 0, 272, 92)),
	}
	root := Layout(doc, styles, replaced, nil, 1280)

	logoBox := findBoxByID(root, "logo-box")
	if logoBox == nil {
		t.Fatal("logo-box not found in layout tree")
	}
	// Container is 1280px wide with 96px left/right padding -> 1088px track.
	// Logo is 272px wide -> centered at 96 + (1088 - 272)/2 = 504.
	// Row height is 160px, logo-box height is 92px, margin-top: auto -> y = 160 - 92 = 68.
	if math.Abs(logoBox.X-504) > 0.5 || math.Abs(logoBox.Y-68) > 0.5 ||
		math.Abs(logoBox.W-272) > 0.5 || math.Abs(logoBox.H-92) > 0.5 {
		t.Fatalf("logo-box rect = (%.1f, %.1f, %.1fx%.1f), want (504.0, 68.0, 272.0x92.0)",
			logoBox.X, logoBox.Y, logoBox.W, logoBox.H)
	}

	overlayBox := findBoxByID(root, "overlay")
	if overlayBox == nil {
		t.Fatal("overlay not found in layout tree")
	}
	// Both items share grid-area: 1/1, so overlay must be vertically centered in row 1
	// (y = (160 - 40)/2 = 60), NOT pushed onto row 2 (y >= 160).
	if math.Abs(overlayBox.Y-60) > 0.5 {
		t.Fatalf("overlay Y = %.1f, want 60.0 (overlapping cell 1/1 with align-items: center)", overlayBox.Y)
	}
}

func TestStandaloneBRBetweenBlocksAndDoubleBR(t *testing.T) {
	doc, err := dom.ParseString(`<!doctype html><html><head><style>
		html, body { margin: 0; padding: 0; font-size: 16px; line-height: 24px; }
		.blk { height: 10px; }
	</style></head><body>
		<div id="a" class="blk"></div>
		<br>
		<div id="b" class="blk"></div>
		<div id="c"><span>hello</span><br><br><div id="d" class="blk"></div></div>
	</body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	styles := applyDocStyles(doc)
	root := Layout(doc, styles, nil, nil, 800)

	a := findBoxByID(root, "a")
	b := findBoxByID(root, "b")
	c := findBoxByID(root, "c")
	d := findBoxByID(root, "d")
	if a == nil || b == nil || c == nil || d == nil {
		t.Fatal("missing expected boxes")
	}
	// Standalone <br> between #a (h=10) and #b must advance Y by one line-height (24px).
	if got := b.Y - (a.Y + a.H); math.Abs(got-24) > 0.5 {
		t.Fatalf("gap from standalone <br> between blocks = %.1f, want 24.0", got)
	}
	// Inside #c: "hello" line (24px) + first <br> (ends line) + second <br> (empty 24px line) = 48px before #d.
	if got := d.Y - c.Y; math.Abs(got-48) > 0.5 {
		t.Fatalf("offset before #d after <span>hello</span><br><br> = %.1f, want 48.0", got)
	}
}

func TestQuirksModeLineHeightAndFormMargin(t *testing.T) {
	// Quirks mode document (no <!DOCTYPE html>).
	doc, err := dom.ParseString(`<html><head><style>
		html, body { margin: 0; padding: 0; font-size: 16px; }
	</style></head><body>
		<div id="wrap">
			<img id="spacer" width="1" height="10">
			<div id="after-img" style="height:2px"></div>
			<form id="f"><div style="height:20px"></div></form>
		</div>
	</body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	styles := applyDocStyles(doc)
	imgNode := doc.ByID("spacer")
	replaced := map[*dom.Node]image.Image{
		imgNode: image.NewNRGBA(image.Rect(0, 0, 1, 10)),
	}
	root := Layout(doc, styles, replaced, nil, 800)

	afterImg := findBoxByID(root, "after-img")
	wrap := findBoxByID(root, "wrap")
	if afterImg == nil || wrap == nil {
		t.Fatal("missing expected boxes")
	}
	// In quirks mode, lone inline <img height="10"> must not be inflated to font strut height.
	if math.Abs(afterImg.Y-10) > 0.5 {
		t.Fatalf("after-img Y = %.1f, want 10.0 in quirks mode", afterImg.Y)
	}
	// The 1em that quirks mode puts below a form sticks out of #wrap, as any
	// margin there does.
	if math.Abs(wrap.H-32) > 0.5 || math.Abs(root.H-800) > 0.5 {
		t.Fatalf("wrap H = %.1f, root H = %.1f, want 32 (10 + 2 + 20) and 800, as high as the window", wrap.H, root.H)
	}
}

func findBoxByID(b *Box, id string) *Box {
	if b == nil {
		return nil
	}
	if b.Node != nil && b.Node.Attr["id"] == id {
		return b
	}
	for _, c := range b.Children {
		if r := findBoxByID(c, id); r != nil {
			return r
		}
	}
	return nil
}
