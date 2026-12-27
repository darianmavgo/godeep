package devtools

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// TestRelayoutBoundary asks for the part of the page that is laid out alone when
// something in it changes.
func TestRelayoutBoundary(t *testing.T) {
	const in = `<p id=in%><b>t</b></p>`
	var html strings.Builder
	html.WriteString(`<!doctype html><title>B</title><link rel=icon href=data:,><style>div{border:1px solid}</style>`)
	steps := []string{"DOM.getDocument {}"}
	for i, s := range []string{
		"", "width:90px;height:40px", "width:90px;height:40px;overflow:hidden", "width:90px;height:40px;overflow:hidden;position:relative",
		"width:90px;height:40px;overflow:auto;position:relative", "width:90px;height:40px;overflow:clip;position:relative", "width:90px;height:40px;overflow:clip;position:relative;display:flow-root",
		"width:90px;height:40px;position:absolute;overflow:hidden", "width:90px;height:40px;position:absolute;overflow:hidden;left:300px;top:0",
		"width:9em;height:40px;position:relative;overflow:hidden", "width:50%;height:40px;position:relative;overflow:hidden", "contain:strict", "contain:strict;height:40px;width:20px;position:relative",
		"contain:layout size", "contain:layout", "contain:paint;width:90px;height:40px", "width:90px;height:40px;overflow:hidden;opacity:.5", "width:90px;height:40px;overflow:hidden;transform:scale(1)",
		"width:90px;height:40px;overflow:hidden;z-index:1", "width:90px;height:40px;overflow-x:clip;position:relative;display:flow-root", "display:inline-block;width:90px;height:40px;overflow:hidden;position:relative",
		"float:left;width:90px;height:40px;overflow:hidden;position:relative", "display:flex;width:90px;height:40px;overflow:hidden;position:relative", "isolation:isolate;width:90px;height:40px;overflow:hidden",
	} {
		id := string(rune('a' + i))
		html.WriteString(`<div id=` + id + ` style="` + s + `">` + strings.ReplaceAll(in, "%", id) + "</div>")
		steps = append(steps, "DOM.getRelayoutBoundary NODE #in"+id+" b")
	}
	const box = "width:90px;height:40px;overflow:hidden;position:relative"
	html.WriteString(`<section style="display:flex"><div style="` + box + `"><i id=f1>t</i></div></section><section style="display:grid"><div style="` + box + `"><i id=f2>t</i></div></section>
<section style="columns:2"><div style="` + box + `"><i id=f3>t</i></div></section><section style="width:90px;height:40px;overflow:hidden;opacity:.9"><u id=f4 style="position:fixed;left:0">t</u></section>
<svg width=20 height=20><g><rect id=f5 width=5 height=5 /></g></svg><textarea id=f6 style="` + box + `"></textarea><input id=f7 style="width:90px;height:20px;position:relative"><input id=f8>
<table style="` + box + `"><td id=f9 style="` + box + `">t</table><s id=f10 hidden>t</s><p id=f11>t`)
	for _, id := range []string{"f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11"} {
		steps = append(steps, "DOM.getRelayoutBoundary NODE #"+id)
	}
	steps = append(steps, `DOM.getRelayoutBoundary {"nodeId": 1}`, `DOM.getRelayoutBoundary {"nodeId": 9999}`, `DOM.getFileInfo {"objectId": "x"}`)
	like(t, "boundary", map[string]string{"/": html.String()}, steps...)
}

// TestFileInfo: the path of a file that the person has chosen, which the page can't see.
func TestFileInfo(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": `<!doctype html><input id=f type=file>`})+"/")
	object := func(expression string) string {
		q, _ := json.Marshal(map[string]string{"expression": expression})
		_, rest, _ := strings.Cut(strings.Join(o.do("Runtime.evaluate", string(q)), ""), `"objectId":"`)
		id, _, _ := strings.Cut(rest, `"`)
		return `{"objectId":"` + id + `"}`
	}
	at, err := filepath.Abs("testdata/smaller.txt")
	if err != nil {
		t.Fatal(err)
	}
	q, _ := json.Marshal(at)
	o.do("DOM.enable", "")
	of := object("f")
	o.do("DOM.setFileInputFiles", `{"files":[`+string(q)+`],`+of[1:])
	for _, c := range [][2]string{{"f.files[0]", `{"path":` + string(q) + `}`}, {"new File([1], 'x')", `{"path":""}`}, {"new Blob([1])", "Object id doesn't reference a File"}} {
		if got := strings.Join(o.do("DOM.getFileInfo", object(c[0])), ""); !strings.Contains(got, c[1]) {
			t.Errorf("%s: %s, want %s", c[0], got, c[1])
		}
	}
}

// TestTextMarkers marks text as misspelled: which places there are in it, and the refusals.
func TestTextMarkers(t *testing.T) {
	const html = `<!doctype html><title>M</title><link rel=icon href=data:,>
<p id=a>  one <b>two</b>  three </p><div id=b><div>ab</div><div>cd</div></div><div id=c><p>ab</p><p>cd</p></div><div id=d>a<br>b<img width=5 height=5>c</div>
<pre id=e> a
 b</pre><div id=f>a<span hidden>xx</span><span style="visibility:hidden">yy</span>b</div><textarea id=g>word</textarea><input id=h value=word><input id=i type=checkbox><div id=j>&#x1f600;x</div>
<div id=k style="display:none">word</div><ul id=l><li>a<li>b</ul><table id=m><tr><td>a<td>b<tr><td>c</table><div id=n></div><div id=o>x <input value=q> y<button>z</button></div><h1 id=p>a</h1>`
	steps := []string{"DOM.getDocument {}"}
	mark := func(id, kind string, from, to int) {
		q, _ := json.Marshal(map[string]any{"type": kind, "start": from, "end": to})
		steps = append(steps, "DOM.setTextMarker NODE #"+id+" "+string(q))
	}
	mark("a", "spelling", 0, 3)
	for _, id := range strings.Split("abcdefghijklmnop", "") {
		for n := 1; n < 16; n++ {
			mark(id, "spelling", n-1, n)
		}
	}
	mark("a", "spelling", 2, 2)
	mark("a", "spelling", -1, 2)
	mark("a", "style", 0, 2)
	mark("g", "style", 0, 2)
	mark("a", "grammar", 0, 2)
	steps = append(steps, "DOM.clearTextMarkers {}", `DOM.setTextMarker {"nodeId":1,"type":"spelling","start":0,"end":1}`, `DOM.setTextMarker {"type":"spelling","start":0,"end":1}`)
	like(t, "textmarkers", map[string]string{"/": html}, steps...)
}

// TestTextMarkersShown: the marks have a wave under the text until they are cleared, or the
// tools go off.
func TestTextMarkersShown(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": `<!doctype html><style>#c::spelling-error{background:lime;text-decoration:none}</style><p id=a>wrods</p><textarea id=b>wrods</textarea><p id=c>wrods</p>`})+"/")
	colored := func() (red, green int) {
		m := o.picture()
		for i := 0; i < len(m.Pix); i += 4 {
			switch p := m.Pix[i : i+3]; {
			case p[0] == 255 && p[1] < 50 && p[2] < 50:
				red++
			case p[0] == 0 && p[1] == 255 && p[2] == 0:
				green++
			}
		}
		return red, green
	}
	o.do("DOM.enable", "")
	id := func(sel string) string {
		_, rest, _ := strings.Cut(strings.Join(o.do("Runtime.evaluate", `{"expression":"document.querySelector('`+sel+`')"}`), ""), `"objectId":"`)
		id, _, _ := strings.Cut(rest, `"`)
		return id
	}
	for _, off := range []string{"DOM.clearTextMarkers", "DOM.disable"} {
		for i, sel := range []string{"#a", "#b", "#c"} {
			was, _ := colored()
			o.do("DOM.setTextMarker", `{"objectId":"`+id(sel)+`","type":"spelling","start":0,"end":5}`)
			if red, green := colored(); (red > was) != (i < 2) || (green > 0) != (i == 2) {
				t.Errorf("%s: %d red pixels, were %d, and %d green ones", sel, red, was, green)
			}
		}
		o.do(off, "")
		if red, green := colored(); red+green > 0 {
			t.Errorf("after %s: %d red and %d green pixels", off, red, green)
		}
	}
}
