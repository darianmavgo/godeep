package layout

import (
	"math"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

func TestCalcInsideNarrowCard(t *testing.T) {
	doc, err := dom.ParseString(`<html><body style="margin:0">
		<div id="card" style="width:360px">
			<div id="inner" style="width:calc(100% - 32px);height:40px">x</div>
		</div>
	</body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	rules := css.Parse(css.UserAgent, css.OriginUA, nil)
	styles := css.Apply(doc, rules)
	root := Layout(doc, styles, nil, nil, 1280)
	inner := root.ByID("inner")
	if inner == nil {
		t.Fatal("missing #inner box")
	}
	if math.Abs(inner.W-328) > 1.0 {
		t.Fatalf("#inner width = %.1f, want 328 (calc(100%% - 32px) of 360px card, not 1248px)", inner.W)
	}
}

func TestColumnFlexGrowAndAbsoluteContainingBlock(t *testing.T) {
	doc, err := dom.ParseString(`<html><body style="margin:0">
		<div id="shell" style="display:flex;flex-direction:column;min-height:600px">
			<div id="hdr" style="height:50px">H</div>
			<div id="main" style="flex-grow:1">M</div>
			<div id="ftr" style="height:50px">F</div>
		</div>
		<div id="rel" style="position:relative;margin-top:20px;width:400px;height:200px">
			<div id="static-wrap" style="padding:30px">
				<div id="abs" style="position:absolute;top:10px;left:10px;width:40px;height:40px">A</div>
			</div>
		</div>
	</body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	rules := css.Parse(css.UserAgent, css.OriginUA, nil)
	styles := css.Apply(doc, rules)
	root := Layout(doc, styles, nil, nil, 1000)

	mainBox := root.ByID("main")
	ftrBox := root.ByID("ftr")
	if mainBox == nil || ftrBox == nil {
		t.Fatal("missing flex boxes")
	}
	if math.Abs(mainBox.H-500) > 1.0 {
		t.Fatalf("#main height = %.1f, want 500 (600 - 50 - 50)", mainBox.H)
	}
	if math.Abs(ftrBox.Y-550) > 1.0 {
		t.Fatalf("#ftr Y = %.1f, want 550", ftrBox.Y)
	}

	relBox := root.ByID("rel")
	absBox := root.ByID("abs")
	if relBox == nil || absBox == nil {
		t.Fatal("missing positioned boxes")
	}
	if math.Abs((absBox.X-relBox.X)-10) > 1.0 || math.Abs((absBox.Y-relBox.Y)-10) > 1.0 {
		t.Fatalf("#abs offset from #rel = (%.1f, %.1f), want (10, 10) bypassing #static-wrap",
			absBox.X-relBox.X, absBox.Y-relBox.Y)
	}
}
