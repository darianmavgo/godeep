package layout

import (
	"image"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

func TestSiblingMarginCollapsing(t *testing.T) {
	doc, styles := styled(t, `<body style="margin:0">
		<div id="a" style="height:20px;margin-bottom:16px"></div>
		<div id="b" style="height:20px;margin-top:12px"></div>
	</body>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 400)
	a := root.ByID("a")
	b := root.ByID("b")
	if a == nil || b == nil {
		t.Fatal("missing boxes")
	}
	// Adjacent positive margins 16px and 12px collapse to max(16, 12) = 16px.
	if b.Y != 36 {
		t.Fatalf("b.Y = %v, want 36 (20 + max(16,12))", b.Y)
	}
}

func TestGridIntrinsicWidthInFlexButton(t *testing.T) {
	doc, styles := styled(t, `<head><style>
		.row { display: flex; gap: 8px; }
		.btn { display: flex; align-items: center; padding: 0 12px; height: 32px; }
		.content {
			display: grid;
			grid-template-columns: min-content minmax(0, auto) min-content;
			grid-template-areas: "leading text trailing";
			align-items: center;
		}
		.lead { grid-area: leading; width: 16px; height: 16px; margin-right: 8px; }
		.txt { grid-area: text; }
		.trail { grid-area: trailing; width: 16px; height: 16px; }
	</style></head><body style="margin:0">
		<div class="row">
			<button id="btn" class="btn">
				<span class="content">
					<span class="lead"></span>
					<span id="lbl" class="txt">master</span>
					<span class="trail"></span>
				</span>
			</button>
		</div>
	</body>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 800)
	btn := root.ByID("btn")
	lbl := root.ByID("lbl")
	if btn == nil || lbl == nil {
		t.Fatalf("missing btn=%v lbl=%v", btn, lbl)
	}
	// Button must fit padding (24) + lead (16+8) + "master" (~40+) + trail (16) > 85px.
	if btn.W < 85 {
		t.Errorf("btn.W = %v, want >= 85 so label is not crushed", btn.W)
	}
	if lbl.W < 25 {
		t.Errorf("lbl.W = %v, want >= 25 for text 'master'", lbl.W)
	}
}

func TestTableWidth100PercentWithAutoIconColumn(t *testing.T) {
	doc, styles := styled(t, `<head><style>
		table { width: 600px; }
		.icon-cell { padding: 2px 0 2px 14px; }
		.text-cell { width: 100%; padding: 4px 14px; }
	</style></head><body style="margin:0">
		<table><tbody><tr>
			<td id="ic" class="icon-cell"><img id="im" width="50" height="39"></td>
			<td id="tx" class="text-cell">This article relies excessively on references to primary sources.</td>
		</tr></tbody></table>
	</body>`)
	repl := map[*dom.Node]image.Image{
		doc.ByID("im"): image.NewNRGBA(image.Rect(0, 0, 50, 39)),
	}
	root := Layout(doc, styles, repl, skia.NewFonts(), 800)
	ic := root.ByID("ic")
	tx := root.ByID("tx")
	if ic == nil || tx == nil {
		t.Fatal("missing table cells")
	}
	// Icon column should shrink-wrap near ~66px (50px img + 14px pad + 2px slack), not bloat to 200px+.
	if ic.W > 100 {
		t.Errorf("icon cell W = %v, want <= 100", ic.W)
	}
	if tx.W < 480 {
		t.Errorf("text cell W = %v, want >= 480", tx.W)
	}
}

func TestTableZeroHeightZeroFontHeaderRow(t *testing.T) {
	doc, styles := styled(t, `<head><style>
		thead { height: 0 !important; line-height: 0 !important; }
		thead tr { height: 0 !important; font-size: 0 !important; }
		th { padding: 0; }
	</style></head><body style="margin:0">
		<table style="width:400px;border-spacing:0">
			<thead><tr><th id="h1">Name</th><th id="h2">Date</th></tr></thead>
			<tbody><tr><td id="d1">.github</td><td id="d2">2 weeks ago</td></tr></tbody>
		</table>
	</body>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 400)
	d1 := root.ByID("d1")
	if d1 == nil {
		t.Fatal("missing d1")
	}
	if d1.Y > 2 {
		t.Errorf("d1.Y = %v, want <= 2 when thead tr has height:0 and font-size:0", d1.Y)
	}
}

func TestTableCellVerticalAlign(t *testing.T) {
	doc, styles := styled(t, `<body style="margin:0">
		<table cellpadding="0" cellspacing="0" style="width:300px"><tbody>
			<tr style="height:60px">
				<td id="mid"><div id="midc" style="height:30px"></div></td>
				<td id="top" valign="top"><div id="topc" style="height:30px"></div></td>
				<td id="bot" valign="bottom"><div id="botc" style="height:30px"></div></td>
			</tr>
		</tbody></table>
	</body>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 300)
	midc := root.ByID("midc")
	topc := root.ByID("topc")
	botc := root.ByID("botc")
	if midc == nil || topc == nil || botc == nil {
		t.Fatal("missing cell children")
	}
	if topc.Y != 0 {
		t.Errorf("topc.Y = %v, want 0", topc.Y)
	}
	if midc.Y != 15 {
		t.Errorf("midc.Y = %v, want 15 (middle of 60px row)", midc.Y)
	}
	if botc.Y != 30 {
		t.Errorf("botc.Y = %v, want 30 (bottom of 60px row)", botc.Y)
	}
}

func TestRootInitialContainingBlockHeight(t *testing.T) {
	doc, styles := styledOn(t, css.Screen{W: 1280, H: 720}, `<html style="height:100%"><body style="margin:0;height:100%"><div id="inner" style="height:50%"></div></body></html>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 1280)
	if root.H != 720 {
		t.Errorf("html root.H = %v, want 720 (ICB viewport height)", root.H)
	}
	inner := root.ByID("inner")
	if inner == nil {
		t.Fatal("missing inner")
	}
	if inner.H != 360 {
		t.Errorf("inner.H = %v, want 360 (50%% of 720)", inner.H)
	}
}

func TestNestedColumnFlexGrowAndHeightPercent(t *testing.T) {
	doc, styles := styledOn(t, css.Screen{W: 1280, H: 720}, `<html style="height:100%"><body style="margin:0;height:100%;display:flex;flex-direction:column">
		<div id="wrap" style="display:flex;flex-direction:column;min-height:100%">
			<main id="main" style="flex:1 1 auto;height:100px"></main>
			<footer id="foot" style="height:60px"></footer>
		</div>
	</body></html>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 1280)
	wrap := root.ByID("wrap")
	foot := root.ByID("foot")
	if wrap == nil || foot == nil {
		t.Fatal("missing wrap or foot")
	}
	if wrap.H != 720 {
		t.Errorf("wrap.H = %v, want 720 (min-height:100%% inside column flex body)", wrap.H)
	}
	if foot.Y != 660 {
		t.Errorf("foot.Y = %v, want 660 (bottom of 720px column flex)", foot.Y)
	}
}
