package devtools

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// shotLines writes an answer of DOMSnapshot.captureSnapshot with a line for each node.
func shotLines(t *testing.T, site string, answer []string) (out []string) {
	t.Helper()
	var a struct {
		Result struct {
			Documents []documentShot
			Strings   []string
		}
		Error *Error
	}
	if err := json.Unmarshal([]byte(answer[len(answer)-1]), &a); err != nil {
		t.Fatal(err)
	}
	if a.Error != nil {
		return []string{fmt.Sprintf("error %d %s", a.Error.Code, a.Error.Message)}
	}
	str := func(i int) string {
		if i < 0 {
			return "-"
		}
		return fmt.Sprintf("%q", strings.ReplaceAll(a.Result.Strings[i], site, "SITE"))
	}
	box := func(r []float64) string {
		var l []string
		for _, v := range r {
			l = append(l, fmt.Sprint(math.Round(v*100)/100))
		}
		return "[" + strings.Join(l, " ") + "]"
	}
	for _, d := range a.Result.Documents {
		out = append(out, fmt.Sprint("document ", str(d.URL), str(d.Base), str(d.Title), str(d.Language), str(d.Encoding), str(d.Public), str(d.System), " ", box([]float64{d.X, d.Y, d.W, d.H})))
		more := map[int]string{}
		for _, one := range []struct {
			name string
			r    *rare[int]
		}{{"shadow", d.Nodes.Shadow}, {"area", d.Nodes.Text}, {"input", d.Nodes.Input}, {"pseudo", d.Nodes.Pseudo}, {"source", d.Nodes.Source}} {
			name, r := one.name, one.r
			for i, at := range r.Index {
				more[at] += "\n  " + name + " " + str(r.Value[i])
			}
		}
		for i, at := range d.Nodes.Document.Index {
			more[at] += fmt.Sprint("\n  frame ", d.Nodes.Document.Value[i])
		}
		for _, one := range []struct {
			name string
			r    *flags
		}{{"checked", d.Nodes.Checked}, {"selected", d.Nodes.Selected}, {"clickable", d.Nodes.Clickable}} {
			name, r := one.name, one.r
			for _, at := range r.Index {
				more[at] += "\n  " + name
			}
		}
		stacks := map[int]bool{}
		for _, at := range d.Layout.Stacking.Index {
			stacks[at] = true
		}
		for l, at := range d.Layout.Node {
			s := "\n  box " + box(d.Layout.Bounds[l]) + " " + str(d.Layout.Text[l])
			for _, v := range d.Layout.Styles[l] {
				s += " " + str(v)
			}
			if stacks[l] {
				s += " stacks"
			}
			if d.Layout.Order != nil {
				s += fmt.Sprint(" order ", d.Layout.Order[l])
			}
			if d.Layout.Offset != nil {
				s += " offset " + box(d.Layout.Offset[l]) + " client " + box(d.Layout.Client[l]) + " scroll " + box(d.Layout.Scroll[l])
			}
			if d.Layout.Behind != nil {
				s += fmt.Sprintf(" on %s %.2f", str(d.Layout.Behind[l]), d.Layout.Opacity[l])
			}
			for b, of := range d.Boxes.Layout {
				if of == l {
					s += fmt.Sprintf("\n    text %s %d+%d", box(d.Boxes.Bounds[b]), d.Boxes.Start[b], d.Boxes.Length[b])
				}
			}
			more[at] += s
		}
		for i, name := range d.Nodes.Name {
			s := fmt.Sprintf("%d in %d: %d %s %s", i, d.Nodes.Parent[i], d.Nodes.Type[i], str(name), str(d.Nodes.Value[i]))
			for _, v := range d.Nodes.Attrs[i] {
				s += " " + str(v)
			}
			lines := strings.Split(more[i], "\n")
			out = append(out, s)
			out = append(out, lines[1:]...)
		}
	}
	return out
}

// TestSnapshot compares what the panel "CSS overview" is made of.
func TestSnapshot(t *testing.T) {
	at := site(t, map[string]string{"/": `<!DOCTYPE html><html lang=en><title>Shot</title><style>
body{font:16px/20px Arial;margin:8px;width:600px;background:#fff}
#a{color:rgb(1,2,3);background:rgba(0,0,255,.5);opacity:.5;padding:4px}
#b::before{content:"pre";color:red}
#c{position:absolute;top:300px;left:20px;z-index:-1;width:50%;height:10px;border:1px solid lime}
#d{position:relative;z-index:2}
#e{display:none}
#up{text-transform:uppercase}
#s{overflow:hidden;width:100px;height:30px}
</style><body><div id=a>one line</div>
<p id=b>some <b>bold</b> words</p>
<div id=c></div><div id=d title=x>d</div><div id=e>hidden</div><!--note-->
<div id=up>up</div><div id=s>long words that take more than one line</div>
<form><input id=t value=v style="padding:0"><input type=checkbox checked><button style="width:40px">go</button><textarea>area</textarea><select><option>1<option selected>2</select></form>
<ol style="font:20px/22px Arial"><li>item</ol><select><option>3</select><a href=x>link</a> <span onclick="1">hears</span>
<div id=h><i slot=x>slotted</i><u>lost</u></div>
<script>h.attachShadow({mode:"open"}).innerHTML="<slot name=x></slot><em>in</em>"</script>
<iframe srcdoc="<!DOCTYPE html><p>framed</p>" style="width:100px;height:50px;border:0"></iframe></body></html>`})
	const styles = `"computedStyles":["color","font-size","width","top","display"]`
	steps := []string{
		`DOMSnapshot.disable`,
		`DOMSnapshot.enable`,
		`DOMSnapshot.captureSnapshot {"computedStyles":["nothing"]}`,
		`DOMSnapshot.captureSnapshot {` + styles + `}`,
		`DOMSnapshot.captureSnapshot {"computedStyles":[],"includePaintOrder":true,"includeDOMRects":true}`,
		`DOMSnapshot.captureSnapshot {"computedStyles":["background-color"],"includeBlendedBackgroundColors":true,"includeTextColorOpacities":true}`,
		`DOMSnapshot.disable`,
	}
	say := func(c asker) (out []string) {
		c.do("DOM.enable", "")
		for _, step := range steps {
			what, rest, _ := strings.Cut(step, " ")
			out = append(out, "=== "+step)
			got := c.do(what, rest)
			if strings.HasSuffix(what, "captureSnapshot") {
				out = append(out, shotLines(t, at, got)...)
			} else {
				_, text, _ := strings.Cut(got[len(got)-1], `"message":`)
				text, _, _ = strings.Cut(text, "}")
				out = append(out, text)
			}
		}
		return out
	}
	file := filepath.Join("testdata", "snapshot.txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(strings.Join(say(newChromium(t, chromium, at+"/")), "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	o := newOwn(t, at+"/")
	o.b.tick()
	got, want := say(o), strings.Split(strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n")), "\n")
	if f := os.Getenv("SHOT_OUT"); f != "" {
		_ = os.WriteFile(f, []byte(strings.Join(got, "\n")+"\n"), 0o644)
	}
	for i := range max(len(got), len(want)) {
		g, w := "", ""
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w && !near(g, w) { // widths differ by a 64th of a pixel
			t.Errorf("line %d:\n got %s\nwant %s", i+1, g, w)
			if t.Failed() && i > 0 {
				return
			}
		}
	}
}
