package layout

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"

	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

// boxCase is a piece of a page, and where Chrome puts what is in it: the size
// of the element, then of each element in it the tag, x, y, width and maybe
// height.
type boxCase struct{ html, want string }

func checkBoxes(t *testing.T, style string, cases []boxCase, tags string) {
	t.Helper()
	for _, c := range cases {
		doc, styles := styled(t, "<!doctype html>"+style+"<body>"+c.html)
		idx := NewIndex(Layout(doc, styles, nil, skia.NewFonts(), 900))
		var got [][]float64
		var walk func(n *dom.Node)
		var gx, gy float64
		walk = func(n *dom.Node) {
			if n.Type == dom.TypeElement && strings.Contains(tags, " "+n.Tag+" ") {
				x, y, w, h, _ := idx.NodeRect(n)
				got = append(got, []float64{x - gx, y - gy, w, h})
			}
			for _, k := range n.Children {
				walk(k)
			}
		}
		node := doc.First("body").Children[0]
		x, y, w, h, _ := idx.NodeRect(node)
		gx, gy = x, y
		for _, k := range node.Children {
			walk(k)
		}
		size, rest, _ := strings.Cut(c.want, ": ")
		parts := strings.Split(rest, " | ")
		bad := len(parts) != len(got)
		near := func(want string, have ...float64) {
			for i, f := range strings.Split(want, ",") {
				if v, err := strconv.ParseFloat(f, 64); err != nil || math.Abs(v-have[i]) > 0.6 {
					bad = true
				}
			}
		}
		near(size, w, h)
		for i := 0; i < len(parts) && i < len(got); i++ {
			_, nums, _ := strings.Cut(parts[i], " ")
			near(nums, got[i]...)
		}
		if bad {
			t.Errorf("%s\n got %s: %.1f\nwant %s", c.html, fmt.Sprintf("%.1f,%.1f", w, h), got, c.want)
		}
	}
}

// Tables: widths of columns, heights of rows, spans, captions, merged borders
// and boxes that make a table without one.
func TestTables(t *testing.T) {
	checkBoxes(t, `<style>body{margin:0;font:16px/20px Arial;width:900px}i{display:inline-block;height:10px;font-style:normal;vertical-align:top}.r{border-collapse:collapse}.r td{border:1px solid}</style>`, []boxCase{
		{`<table style="width:600px"><tr><td><i style="width:50px"></i><td><i style="width:100px"></i></table>`, "600,26: TR 2,2,596,22 | TD 2,2,200.6,22 | I 3,3,50,10 | TD 204.6,2,393.4,22 | I 205.6,3,100,10"},
		{`<table style="width:600px"><tr><td style="width:100px">a<td><i style="width:100px"></i><td><i style="width:50px"></i></table>`, "600,26: TR 2,2,596,22 | TD 2,2,102,22 | TD 106,2,324.5,22 | I 107,3,100,10 | TD 432.5,2,165.5,22 | I 433.5,3,50,10"},
		{`<table style="width:600px"><tr><td style="width:30%">a<td><i style="width:100px"></i><td><i style="width:50px"></i></table>`, "600,26: TR 2,2,596,22 | TD 2,2,177.6,22 | TD 181.6,2,274.5,22 | I 182.6,3,100,10 | TD 458.1,2,139.9,22 | I 459.1,3,50,10"},
		{`<table style="width:100%"><tr><td style="width:100%">a<td><i style="width:100px"></i></table>`, "900,26: TR 2,2,896,22 | TD 2,2,792,22 | TD 796,2,102,22 | I 797,3,100,10"},
		{`<table><tr><td style="width:50%"><i style="width:80px"></i><td><i style="width:100px"></i></table>`, "210,26: TR 2,2,206,22 | TD 2,2,102,22 | I 3,3,80,10 | TD 106,2,102,22 | I 107,3,100,10"},
		{`<table style="width:200px"><tr><td><i style="width:150px"></i> <i style="width:50px"></i><td><i style="width:100px"></i></table>`, "260,46: TR 2,2,256,42 | TD 2,2,152,42 | I 3,3,150,10 | I 3,23,50,10 | TD 156,2,102,42 | I 157,13,100,10"},
		{`<table style="width:300px"><tr><td><i style="width:150px"></i> <i style="width:150px"></i><td><i style="width:50px"></i> <i style="width:50px"></i></table>`, "300,46: TR 2,2,296,42 | TD 2,2,218.5,42 | I 3,3,150,10 | I 3,23,150,10 | TD 222.5,2,75.5,42 | I 223.5,3,50,10 | I 223.5,23,50,10"},
		{`<table style="width:50px"><tr><td><i style="width:150px"></i></table>`, "156,26: TR 2,2,152,22 | TD 2,2,152,22 | I 3,3,150,10"},
		{`<table><tr><td colspan=2><i style="width:200px"></i><tr><td><i style="width:50px"></i><td><i style="width:20px"></i></table>`, "206,50: TR 2,2,202,22 | TD 2,2,202,22 | I 3,3,200,10 | TR 2,26,202,22 | TD 2,26,140.5,22 | I 3,27,50,10 | TD 144.5,26,59.5,22 | I 145.5,27,20,10"},
		{`<table><tr><td rowspan=2><i style="height:100px;width:9px"></i><td><i style="width:50px"></i><tr><td><i style="width:20px"></i></table>`, "69,106: TR 2,2,65,50 | TD 2,2,11,102 | I 3,3,9,100 | TD 15,2,52,50 | I 16,17,50,10 | TR 2,54,65,50 | TD 15,54,52,50 | I 16,69,20,10"},
		{`<table style="height:120px"><tr><td>a<tr><td><i style="height:40px;width:9px"></i></table>`, "15,120: TR 2,2,11,39.2 | TD 2,2,11,39.2 | TR 2,43.2,11,74.8 | TD 2,43.2,11,74.8 | I 3,60.6,9,40"},
		{`<table><tr><td style="vertical-align:baseline;font-size:30px;line-height:40px"><i style="width:9px"></i><td style="vertical-align:baseline"><i style="width:9px"></i><td style="vertical-align:top"><i style="width:9px"></i><td style="vertical-align:bottom"><i style="width:9px"></i><td><i style="width:9px"></i></table>`, "67,46: TR 2,2,63,42 | TD 2,2,11,42 | I 3,3,9,10 | TD 15,2,11,42 | I 16,18,9,10 | TD 28,2,11,42 | I 29,3,9,10 | TD 41,2,11,42 | I 42,23,9,10 | TD 54,2,11,42 | I 55,13,9,10"},
		{`<table class=r style="border:4px solid"><tr><td><i style="width:50px"></i><td><i style="width:50px"></i><tr><td colspan=2><i style="width:50px"></i></table>`, "113,53: TR 2,2,109,24.5 | TD 2,2,54.5,24.5 | I 5,5,50,10 | TD 56.5,2,54.5,24.5 | I 58,5,50,10 | TR 2,26.5,109,24.5 | TD 2,26.5,109,24.5 | I 5,28,50,10"},
		{`<table style="table-layout:fixed;width:400px"><tr><td style="width:50px">a<td>a<td>a<tr><td><i style="width:200px"></i></table>`, "400,50: TR 2,2,396,22 | TD 2,2,52,22 | TD 56,2,170,22 | TD 228,2,170,22 | TR 2,26,396,22 | TD 2,26,52,22 | I 3,27,200,10"},
		{`<table style="border-spacing:0;margin:0 auto;border:3px solid;padding:5px"><tr><td>x</table>`, "26,38: TR 8,8,10,22 | TD 8,8,10,22"},
		{`<table><col style="width:80px"><col span=2 style="width:40px"><tr><td>a<td>a<td>a</table>`, "168,26: TR 2,2,164,22 | TD 2,2,80,22 | TD 84,2,40,22 | TD 126,2,40,22"},
		{`<table border=1 cellpadding=4 cellspacing=3><tr><td><i style="width:9px"></i></table>`, "27,38: TR 4,4,19,30 | TD 4,4,19,30 | I 9,9,9,10"},
		{`<table><caption style="caption-side:bottom"><i style="width:90px"></i></caption><tr><td><i style="width:9px"></i></table>`, "90,46: CAPTION 0,26,90,20 | I 0,26,90,10 | TR 2,2,86,22 | TD 2,2,86,22 | I 3,3,9,10"},
		{`<div style="display:table;width:300px"><div style="display:table-cell"><i style="width:50px"></i></div><div style="display:table-cell;width:100%"><i style="width:20px"></i></div></div>`, "300,20: DIV 0,0,50,20 | I 0,0,50,10 | DIV 50,0,250,20 | I 50,0,20,10"},
		{`<div><div style="display:table-cell"><i style="width:50px"></i></div><div style="display:table-cell"><i style="width:20px"></i></div></div>`, "900,20: DIV 0,0,50,20 | I 0,0,50,10 | DIV 50,0,20,20 | I 50,0,20,10"},
		{`<div style="display:table"><i style="width:77px"></i></div>`, "77,20: I 0,0,77,10"},
		{`<table><tfoot><tr><td><i style="width:9px;height:9px"></i></tfoot><tbody><tr><td><i style="width:9px;height:30px"></i></tbody></table>`, "15,60: TR 2,36,11,22 | TD 2,36,11,22 | I 3,37,9,9 | TR 2,2,11,32 | TD 2,2,11,32 | I 3,3,9,30"},
		{`<table style="float:left"><tr><td><i style="width:50px"></i></table><p style="clear:both;margin:0"></p>`, "56,26: TR 2,2,52,22 | TD 2,2,52,22 | I 3,3,50,10"},
		{`<table style="max-width:100px"><tr><td><i style="width:50px"></i> <i style="width:50px"></i> <i style="width:50px"></i></table>`, "100,66: TR 2,2,96,62 | TD 2,2,96,62 | I 3,3,50,10 | I 3,23,50,10 | I 3,43,50,10"},
		{`<table><tr style="height:50px"><td><i style="width:50px"></i><td style="height:70px"></table>`, "60,76: TR 2,2,56,72 | TD 2,2,52,72 | I 3,28,50,10 | TD 56,2,2,72"},
		{`<table style="width:600px"><tr><td colspan=2>a<td><i style="width:100px"></i><tr><td><i style="width:100px"></i><td><i style="width:50px"></i><td></table>`, "600,50: TR 2,2,596,22 | TD 2,2,358.1,22 | TD 362.1,2,235.9,22 | I 363.1,3,100,10 | TR 2,26,596,22 | TD 2,26,235.9,22 | I 3,27,100,10 | TD 239.9,26,120.3,22 | I 240.9,27,50,10 | TD 362.1,26,235.9,22"},
	}, " tr td caption div i ")
}

// Boxes that float from within a line of text stand beside it, or below it.
func TestFloatsInLines(t *testing.T) {
	checkBoxes(t, `<style>body{margin:0;font:16px/20px Arial;width:400px}i{display:inline-block;height:10px;vertical-align:top}s{float:right;width:50px;height:32px}s.l{float:left}section{overflow:hidden}.t{display:table}</style>`, []boxCase{
		{`<section><i style="width:100px"></i> <s></s><i style="width:100px"></i></section>`, "400,32: I 0,0,100 | S 350,0,50 | I 104.5,0,100"},
		{`<section><i style="width:100px"></i> <s class=l></s><i style="width:100px"></i></section>`, "400,32: I 50,0,100 | S 0,0,50 | I 154.5,0,100"},
		{`<section><i style="width:380px"></i> <s></s><i style="width:100px"></i></section>`, "400,52: I 0,0,380 | S 350,20,50 | I 0,20,100"},
		{`<section><i style="width:200px"></i> <s></s><i style="width:180px"></i><i style="width:10px"></i></section>`, "400,40: I 0,0,200 | S 350,0,50 | I 0,20,180 | I 180,20,10"},
		{`<section style="text-align:center"><i style="width:100px"></i> <s style="margin-left:-60px"></s></section>`, "400,32: I 150,0,100 | S 350,0,50"},
		{`<section><b><i style="width:100px"></i> <s></s><i style="width:90px"></i></b><i style="width:9px"></i></section>`, "400,32: I 0,0,100 | S 350,0,50 | I 104.5,0,90 | I 194.5,0,9"},
		{`<section><span><s></s></span><i style="width:380px"></i></section>`, "400,52: S 350,0,50 | I 0,32,380"},
		{`<section><s></s><i style="width:100px"></i><div>x</div></section>`, "400,40: S 350,0,50 | I 0,0,100 | DIV 0,20,400"},
		{`<section><i style="width:100px"></i><s></s><s class=l></s><s style="clear:right"></s><br><i style="width:9px"></i></section>`, "400,64: I 50,0,100 | S 350,0,50 | S 0,0,50 | S 350,32,50 | I 50,20,9"},
		{`<section style="text-align:center"><span style="display:inline-block"></span><span style="display:inline-block"><i style="width:40px"></i></span></section>`, "400,20: I 180,0,40"},
	}, " i s div ")
}
