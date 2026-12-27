package content

import "testing"

// Boxes that contain their size and are stretched in a row give their height to what
// is in them, and cells can be narrower than their padding. The sizes are those of
// Chromium 162.
func TestStretchedContainedSize(t *testing.T) {
	const page = `<!doctype html><style>*{min-width:0;min-height:0;box-sizing:border-box;margin:0}.c{display:flex;flex-direction:column}.r{display:flex}.a{flex:auto}
table{table-layout:fixed;border-spacing:0;width:354px}th{padding:0 4px;border-left:1px solid;overflow:hidden}</style><body><script>
const out = [], tall = "<div style='height:300px;flex:none'></div>";
const say = (h, sel = "div") => { const d = document.createElement("p"); d.innerHTML = h; document.body.append(d); out.push([...d.querySelectorAll(sel)].map((e) => e.offsetWidth + "x" + e.offsetHeight).join(" ")); d.remove(); };
for (const k of ["contain:size", "contain:layout size style", "contain:size;flex:none;flex-basis:80px"]) for (const o of ["c", "r"]) {
 say("<div class=" + o + " style='height:100px;width:200px'><div class='c a' style='" + k + "'><div class='c a'>" + tall + "</div></div></div>");
 say("<div class=" + o + " style='height:100px;width:200px'><div class='c a' style='" + k + "'><div class='c a'><div style='flex:none;height:27px'></div><div class='c a' style='overflow:auto'>" + tall + "</div></div></div></div>");
}
say("<table><col style='width:3px'><col><tr style='height:20px'><th>a<th>b</table>", "th");
</script>`
	const want = `200x100 200x100 200x100 200x300
200x100 200x100 200x100 200x27 200x73 200x300
200x100 200x100 200x100 200x300
200x100 200x100 200x100 200x27 200x73 200x300
200x100 200x100 200x100 200x300
200x100 200x100 200x100 200x27 200x73 200x300
200x100 200x100 200x100 200x300
200x100 200x100 200x100 200x27 200x73 200x300
200x100 200x80 200x80 200x300
200x100 200x80 200x80 200x27 200x53 200x300
200x100 80x100 80x100 80x300
200x100 80x100 80x100 80x27 80x73 80x300
3x20 351x20`
	p, err := LoadHTML(t.Context(), "https://a.test/", page, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, err := p.EvalV8(t.Context(), `out.join("\n")`)
	if err != nil || got != want {
		t.Errorf("%v\n%s", err, got)
	}
}

// align-content places what is in a block, also in an item of a flex box that is a span or
// gets its height from its row. The sizes are those of Chromium 162.
func TestAlignContentInItems(t *testing.T) {
	const page = `<!doctype html><style>*{font:12px Arial;margin:0;padding:0}li{display:flex;height:22px;align-items:center}.t{height:inherit;align-content:center}
ol{display:flex;height:40px}ol>*{align-content:center;width:50px}</style><ul><li><span class=t id=a>Text</span><li><div class=t id=b>Text</div></ul><ol><span id=c>x</span><div id=d>x</div><div id=e><p style="height:80%">x</p></div></ol>`
	p, err := LoadHTML(t.Context(), "https://a.test/", page, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, err := p.EvalV8(t.Context(), `[..."abcde"].map((i) => { const e = document.getElementById(i), r = document.createRange(); r.selectNodeContents(e); return r.getBoundingClientRect().y - e.getBoundingClientRect().y; }).join()`)
	if want := "4,4,13,13,4"; err != nil || got != want {
		t.Errorf("%v: %s, want %s", err, got, want)
	}
}
