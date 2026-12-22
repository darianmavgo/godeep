package css

import (
	"image/color"
	"math"
	"testing"

	"godeep/pkg/web/dom"
)

func TestBlinkUADefaults(t *testing.T) {
	doc, err := dom.ParseString(`<html><body>
		<center id="ctr"><table id="tbl"><thead id="thg"><tr id="tr"><th id="th">H</th></tr></thead><tbody id="tbg"><tr><td id="td">D</td></tr></tbody></table></center>
		<p>x<sup id="sup">1</sup><sub id="sub">2</sub></p>
		<ul id="u1"><li>a<ul id="u2"><li>b</li></ul></li></ul>
		<h2 id="h2">H2</h2><h5 id="h5">H5</h5><h6 id="h6">H6</h6>
		<button id="btn">OK</button>
		<input id="hid" type="hidden">
	</body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	rules, _ := ParseUserAgent()
	styles := Apply(doc, rules)

	if st := styles[doc.ByID("ctr")]; st.Display != "block" || st.TextAlign != "center" {
		t.Errorf("center: display=%q text-align=%q, want block/center", st.Display, st.TextAlign)
	}
	if st := styles[doc.ByID("tbl")]; st.Display != "table" || st.BoxSizing != "border-box" || st.TextAlign != "left" {
		t.Errorf("table: display=%q box-sizing=%q text-align=%q", st.Display, st.BoxSizing, st.TextAlign)
	}
	if st := styles[doc.ByID("thg")]; st.Display != "table-header-group" || st.VerticalAlign != "middle" {
		t.Errorf("thead: display=%q vertical-align=%q", st.Display, st.VerticalAlign)
	}
	if st := styles[doc.ByID("tbg")]; st.Display != "table-row-group" || st.VerticalAlign != "middle" {
		t.Errorf("tbody: display=%q vertical-align=%q", st.Display, st.VerticalAlign)
	}
	if st := styles[doc.ByID("td")]; st.Display != "table-cell" || st.VerticalAlign != "middle" || st.Padding[0].Value != 1 || st.Padding[1].Value != 1 {
		t.Errorf("td: display=%q va=%q pad=%+v", st.Display, st.VerticalAlign, st.Padding)
	}
	if st := styles[doc.ByID("th")]; st.TextAlign != "center" || st.FontWeight != 700 {
		t.Errorf("th: text-align=%q weight=%d", st.TextAlign, st.FontWeight)
	}
	if st := styles[doc.ByID("sup")]; st.VerticalAlign != "super" || st.FontSize >= 16 {
		t.Errorf("sup: va=%q fontSize=%v, want super and <16", st.VerticalAlign, st.FontSize)
	}
	if st := styles[doc.ByID("sub")]; st.VerticalAlign != "sub" || st.FontSize >= 16 {
		t.Errorf("sub: va=%q fontSize=%v, want sub and <16", st.VerticalAlign, st.FontSize)
	}
	if st := styles[doc.ByID("u2")]; st.Margin[0].Value != 0 || st.Margin[2].Value != 0 {
		t.Errorf("nested ul: margins=%+v, want 0 top/bottom", st.Margin)
	}
	if st := styles[doc.ByID("h5")]; math.Abs(st.FontSize-16*0.83) > 0.1 {
		t.Errorf("h5 fontSize=%v, want ~%v", st.FontSize, 16*0.83)
	}
	if st := styles[doc.ByID("h6")]; math.Abs(st.FontSize-16*0.67) > 0.1 {
		t.Errorf("h6 fontSize=%v, want ~%v", st.FontSize, 16*0.67)
	}
	if st := styles[doc.ByID("btn")]; st.BoxSizing != "border-box" || st.Padding[0].Value != 1 || st.Padding[1].Value != 6 {
		t.Errorf("button: box-sizing=%q pad=%+v", st.BoxSizing, st.Padding)
	}
	if st := styles[doc.ByID("hid")]; st.Display != "none" {
		t.Errorf("input[type=hidden]: display=%q, want none", st.Display)
	}
}

func TestLogicalPropertiesAndBorderColorShorthand(t *testing.T) {
	doc, err := dom.ParseString(`<html><head><style>
		:root { --bw: 0.0625rem; }
		.btn {
			border: var(--bw, 1px) solid;
			border-color: #d1d9e0;
			padding-inline: 12px;
			padding-block: 4px 6px;
			margin-inline-start: 8px;
			inline-size: 120px;
			block-size: 32px;
		}
		.btn.inv {
			border-color: transparent;
		}
	</style></head><body>
		<a id="b1" class="btn">A</a>
		<a id="b2" class="btn inv">B</a>
	</body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	rules, order := ParseUserAgent()
	rules = append(rules, Parse(doc.First("style").TextContent(), OriginAuthor, &order)...)
	styles := Apply(doc, rules)

	b1 := styles[doc.ByID("b1")]
	if math.Abs(b1.BorderWidth[0]-1) > 0.01 {
		t.Errorf("b1 border-width = %v, want 1px from var(--bw)", b1.BorderWidth[0])
	}
	wantCol := color.NRGBA{R: 0xd1, G: 0xd9, B: 0xe0, A: 255}
	if b1.BorderColors[0] != wantCol || b1.BorderColor != wantCol {
		t.Errorf("b1 border-color = %+v / %+v, want %+v", b1.BorderColor, b1.BorderColors[0], wantCol)
	}
	if b1.Padding[3].Value != 12 || b1.Padding[1].Value != 12 || b1.Padding[0].Value != 4 || b1.Padding[2].Value != 6 {
		t.Errorf("b1 logical padding = %+v, want [4 12 6 12]", b1.Padding)
	}
	if b1.Margin[3].Value != 8 || b1.Width.Value != 120 || b1.Height.Value != 32 {
		t.Errorf("b1 logical size/margin: ml=%+v w=%+v h=%+v", b1.Margin[3], b1.Width, b1.Height)
	}

	b2 := styles[doc.ByID("b2")]
	if b2.BorderColors[0].A != 0 || b2.BorderColors[1].A != 0 || b2.BorderColor.A != 0 {
		t.Errorf("b2 border-color: transparent should override border shorthand; got %+v", b2.BorderColors)
	}
}

func TestFontSizeZeroAndValign(t *testing.T) {
	doc, err := dom.ParseString(`<html><head><style>
		tr.zero { font-size: 0 !important; line-height: 0 !important; }
	</style></head><body>
		<table>
			<tr class="zero"><th id="zth">Hidden</th></tr>
			<tr><td id="top" valign="top">Top</td><td id="bot" valign="bottom">Bot</td></tr>
		</table>
	</body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	rules, order := ParseUserAgent()
	rules = append(rules, Parse(doc.First("style").TextContent(), OriginAuthor, &order)...)
	styles := Apply(doc, rules)

	if st := styles[doc.ByID("zth")]; st.FontSize != 0 {
		t.Errorf("zth font-size = %v, want 0", st.FontSize)
	}
	if st := styles[doc.ByID("top")]; st.VerticalAlign != "top" {
		t.Errorf("top valign = %q, want top", st.VerticalAlign)
	}
	if st := styles[doc.ByID("bot")]; st.VerticalAlign != "bottom" {
		t.Errorf("bot valign = %q, want bottom", st.VerticalAlign)
	}
}
