package devtools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

const markedPage = `<!doctype html><html lang=en><head><meta charset=utf-8><title>t</title><style>
body { margin: 8px; font: 16px/20px Arial, sans-serif; color: #222; }
#box { width: 200px; height: 50.5px; margin: 10px 20px 30px; padding: 5px; border: 3px solid red; background: rgb(250, 240, 230); }
#turned { width: 100px; height: 40px; transform: rotate(30deg); }
#grid { display: grid; width: 300px; grid-template-columns: [first] 100px [mid] 1fr [last end]; grid-template-rows: 40px auto; gap: 10px 20px;
  grid-template-areas: "a b" "c c"; padding: 4px; }
#grid2 { display: grid; grid: auto-flow 30px / repeat(3, minmax(20px, 1fr)); width: 240px; justify-content: space-between; }
#grid3 { display: grid; grid-template-columns: 50px 50px; width: 300px; height: 100px; align-content: space-around; justify-content: space-evenly; direction: rtl; }
#flex { display: flex; width: 300px; flex-wrap: wrap; gap: 5px 10px; }
#flex > * { flex: 1 1 80px; height: 30px; }
#col { display: flex; flex-direction: column-reverse; height: 120px; align-items: flex-end; }
#in { display: inline-block; vertical-align: bottom; }
.a { grid-area: a } .b { grid-area: b } .c { grid-area: c }
#pseudo::before { content: "x"; display: inline-block; width: 12px; }
#none { display: none }
</style></head><body>
<div id=box class="one two one">Some text</div>
<div id=turned>turned</div>
<p id=words>Words <b id=bold>bold <i>and</i></b> <a id=link href="#x">a link</a></p>
<button id=button aria-label="Press me">x</button><label for=field>The field</label> <input id=field value=v> <input id=check type=checkbox>
<img id=pic src="data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7" alt="A picture" width=30 height=20>
<div id=grid><div class=a>a</div><div class=b>b</div><div class=c>c</div></div>
<div id=grid2><i>1</i><i>2</i><i>3</i><i>4</i></div>
<div id=grid3><i>1</i><i>2</i><i>3</i></div>
<div id=flex><div>1</div><div id=item>2</div><div>3</div><div>4</div></div>
<div id=col><div>one</div><div id=second>two</div></div>
<ul><li id=li>item</li></ul><table id=table><tr id=tr><td id=td>cell</td></tr></table>
<span id=pseudo>p</span><div id=none>none</div><h2 id=head>Head</h2>
<svg id=svg width=50 height=40 viewBox="0 0 100 80"><rect id=rect x=5 y=6 width=20 height=10 fill=green /><g id=group transform="rotate(20)"><circle id=circle cx=60 cy=20 r=8 stroke=red stroke-width=4 /><path d="M50 10h30v5z"/></g></svg>
<div id=back style="display:flex;flex-direction:row-reverse;width:200px"><i>a</i><i>b</i></div>
<div id=wrap style="display:flex;flex-wrap:wrap-reverse;width:100px"><i style="width:60px">a</i><i style="width:70px">b</i></div>
<table id=data><tr><th>a<td>b</table>
</body></html>`

func TestHighlights(t *testing.T) {
	steps := []string{`Overlay.setInspectMode {"mode":"searchForNode"}`, "Overlay.enable "}
	for _, id := range []string{"box", "turned", "words", "bold", "link", "button", "field", "check", "pic", "grid", "grid2", "grid3", "flex", "item", "col", "second", "in", "li", "table", "tr", "td", "pseudo", "none", "head", "svg", "rect", "group", "circle", "back", "wrap", "data"} {
		if id == "in" {
			continue
		}
		steps = append(steps, `Overlay.getHighlightObjectForTest {"nodeId":"$#`+id+`","includeStyle":true}`)
	}
	steps = append(steps,
		`Overlay.getHighlightObjectForTest {"nodeId":"$body","colorFormat":"hsl","showAccessibilityInfo":false}`,
		`Overlay.getHighlightObjectForTest {"nodeId":"$html"}`,
		`Overlay.getHighlightObjectForTest {"nodeId":"$title"}`,
		`Overlay.getHighlightObjectForTest {"nodeId":1}`,
		`Overlay.getHighlightObjectForTest {"nodeId":99999}`,
		`Overlay.getGridHighlightObjectsForTest {"nodeIds":["$#grid","$#box","$#grid2"]}`,
		`Overlay.getGridHighlightObjectsForTest {"nodeIds":["$#box"]}`,
		`Overlay.getSourceOrderHighlightObjectForTest {"nodeId":"$#box"}`,
		`Overlay.getSourceOrderHighlightObjectForTest {"nodeId":"$#none"}`,
		"Overlay.disable ",
	)
	linesLike(t, "highlights", true, map[string]string{"/": markedPage}, steps...)
}

func TestOverlayCommands(t *testing.T) {
	config := `"highlightConfig":{"showInfo":true,"contentColor":{"r":1,"g":2,"b":3,"a":0.5}}`
	stylesLike(t, "overlaycommands", map[string]string{"/": markedPage},
		`Overlay.highlightNode {"nodeId":"$#box",`+config+`}`,
		`Overlay.hideHighlight `,
		`Overlay.setInspectMode {"mode":"searchForNode",`+config+`}`,
		`Overlay.setPausedInDebuggerMessage {"message":"Paused"}`,
		"Overlay.enable ",
		"Overlay.enable ",
		`Overlay.highlightNode {"nodeId":"$#box",`+config+`}`,
		`Overlay.highlightNode {"nodeId":"$#box",`+config+`,"selector":".a, .b"}`,
		`Overlay.highlightNode {"nodeId":"$#box","highlightConfig":{"colorFormat":"lab"}}`,
		`Overlay.highlightNode {"nodeId":99999,`+config+`}`,
		`Overlay.highlightNode {`+config+`}`,
		`Overlay.highlightNode {"nodeId":"$#box"}`,
		`Overlay.highlightRect {"x":1,"y":2,"width":3,"height":4}`,
		`Overlay.highlightRect {"x":1,"y":2,"width":3}`,
		`Overlay.highlightQuad {"quad":[1,2,3,4,5,6,7,8]}`,
		`Overlay.highlightQuad {"quad":[1,2,3]}`,
		`Overlay.highlightFrame {"frameId":"x"}`,
		`Overlay.highlightSourceOrder {"nodeId":"$#flex","sourceOrderConfig":{"parentOutlineColor":{"r":1,"g":2,"b":3},"childOutlineColor":{"r":1,"g":2,"b":3}}}`,
		`Overlay.hideHighlight `,
		`Overlay.setInspectMode {"mode":"everything",`+config+`}`,
		`Overlay.setInspectMode {"mode":"searchForNode"}`,
		`Overlay.setInspectMode {"mode":"none"}`,
		`Overlay.setInspectMode {"mode":"searchForNode",`+config+`}`,
		`Overlay.setInspectMode {"mode":"none",`+config+`}`,
		`Overlay.setPausedInDebuggerMessage {"message":"Paused"}`,
		`Overlay.setPausedInDebuggerMessage `,
		`Overlay.setShowGridOverlays {"gridNodeHighlightConfigs":[{"nodeId":"$#grid","gridHighlightConfig":{}}]}`,
		`Overlay.setShowGridOverlays {"gridNodeHighlightConfigs":[{"nodeId":99999,"gridHighlightConfig":{}}]}`,
		`Overlay.setShowFlexOverlays {"flexNodeHighlightConfigs":[{"nodeId":"$#flex","flexContainerHighlightConfig":{}}]}`,
		`Overlay.setShowScrollSnapOverlays {"scrollSnapHighlightConfigs":[]}`,
		`Overlay.setShowContainerQueryOverlays {"containerQueryHighlightConfigs":[]}`,
		`Overlay.setShowIsolatedElements {"isolatedElementHighlightConfigs":[]}`,
		`Overlay.setShowViewportSizeOnResize {"show":true}`,
		`Overlay.setShowPaintRects {"result":false}`,
		`Overlay.setShowDebugBorders {"show":false}`,
		`Overlay.setShowFPSCounter {"show":false}`,
		`Overlay.setShowHitTestBorders {"show":false}`,
		`Overlay.setShowWebVitals {"show":false}`,
		`Overlay.setShowHinge {"hingeConfig":{"rect":{"x":-1,"y":0,"width":10,"height":10}}}`,
		`Overlay.setShowHinge `,
		`Overlay.setShowDisplayCutout `,
		"Overlay.disable ",
		`Overlay.highlightNode {"nodeId":"$#box",`+config+`}`,
	)
}

var decimals = regexp.MustCompile(`-?\d+(\.\d+)?`)

// near reports whether two lines are the same but for numbers that differ by less than
// 0.05: Chromium rounds the width of each piece of a line to 1/64 of a pixel.
func near(a, b string) bool {
	if a == b {
		return true
	}
	if decimals.ReplaceAllString(a, "0") != decimals.ReplaceAllString(b, "0") {
		return false
	}
	l := decimals.FindAllString(b, -1)
	for i, s := range decimals.FindAllString(a, -1) {
		x, _ := strconv.ParseFloat(s, 64)
		y, _ := strconv.ParseFloat(l[i], 64)
		if math.Abs(x-y) >= 0.05 {
			return false
		}
	}
	return true
}

// allConfig is the config that the Elements panel gives for the element under the mouse.
const allConfig = `"highlightConfig":{"showInfo":true,"showRulers":false,"showStyles":STYLES,"showAccessibilityInfo":STYLES,"showExtensionLines":false,"contrastAlgorithm":"aa",
"contentColor":{"r":111,"g":168,"b":220,"a":0.66},"paddingColor":{"r":147,"g":196,"b":125,"a":0.55},"borderColor":{"r":255,"g":229,"b":153,"a":0.66},"marginColor":{"r":246,"g":178,"b":107,"a":0.66},
"eventTargetColor":{"r":255,"g":196,"b":196,"a":0.66},
"gridHighlightConfig":{"rowGapColor":GAP,"rowHatchColor":HATCH,"columnGapColor":GAP,"columnHatchColor":HATCH,"rowLineColor":LINE,"columnLineColor":LINE,"rowLineDash":true,"columnLineDash":true},
"flexContainerHighlightConfig":{"containerBorder":{"color":LINE,"pattern":"dashed"},"itemSeparator":{"color":LINE,"pattern":"dotted"},"lineSeparator":{"color":LINE,"pattern":"dashed"},
"mainDistributedSpace":SPACE,"crossDistributedSpace":SPACE,"rowGapSpace":SPACE,"columnGapSpace":SPACE},
"flexItemHighlightConfig":{"baseSizeBox":{"hatchColor":HATCH},"baseSizeBorder":{"color":LINE,"pattern":"dotted"},"flexibilityArrow":{"color":LINE}}}`

func highlightOf(node string, styles bool) string {
	return strings.NewReplacer("STYLES", strconv.FormatBool(styles), "SPACE", `{"hatchColor":HATCH,"fillColor":GAP}`).Replace(`{"nodeId":"$`+node+`",`+allConfig) + "}"
}

var layoutColors = strings.NewReplacer("GAP", `{"r":127,"g":32,"b":210,"a":0.3}`, "HATCH", `{"r":127,"g":32,"b":210,"a":0.8}`, "LINE", `{"r":127,"g":32,"b":210}`)

// TestOverlayDrawn has the overlay drawn over a page. With DEVTOOLS_PICTURES it leaves
// the pictures in that folder, and those of DEVTOOLS_CHROMIUM beside them.
func TestOverlayDrawn(t *testing.T) {
	at := site(t, map[string]string{"/": markedPage}) + "/"
	o := newOwn(t, at)
	clients := []asker{o}
	dir := os.Getenv("DEVTOOLS_PICTURES")
	if path := os.Getenv("DEVTOOLS_CHROMIUM"); path != "" && dir != "" {
		clients = append(clients, newChromium(t, path, at))
	}
	shots := []struct{ name, method, params string }{
		{"box", "highlightNode", highlightOf("#box", false)},
		{"boxstyles", "highlightNode", highlightOf("#box", true)},
		{"turned", "highlightNode", highlightOf("#turned", false)},
		{"grid", "highlightNode", highlightOf("#grid", false)},
		{"flex", "highlightNode", highlightOf("#flex", false)},
		{"item", "highlightNode", highlightOf("#item", false)},
		{"button", "highlightNode", highlightOf("#button", true)},
		{"grids", "setShowGridOverlays", `{"gridNodeHighlightConfigs":[{"nodeId":"$#grid","gridHighlightConfig":{"showGridExtensionLines":true,"showPositiveLineNumbers":true,"showNegativeLineNumbers":true,"showAreaNames":true,"showLineNames":false,"showTrackSizes":true,"gridBorderColor":LINE,"gridBorderDash":true,"rowLineColor":LINE,"columnLineColor":LINE,"rowGapColor":GAP,"rowHatchColor":HATCH,"columnGapColor":GAP,"columnHatchColor":HATCH,"areaBorderColor":LINE}}]}`},
		{"paused", "setPausedInDebuggerMessage", `{"message":"Paused in debugger"}`},
	}
	pictures := map[string]*image.NRGBA{}
	for i, c := range clients {
		c.do("DOM.enable", "")
		c.do("DOM.getDocument", `{"depth":-1}`)
		c.do("Overlay.enable", "")
		l := &sheetNames{site: at}
		for _, s := range shots {
			for _, m := range c.do("Overlay."+s.method, layoutColors.Replace(l.nodes(t, c, s.params))) {
				if strings.Contains(m, `"error"`) {
					t.Fatalf("%s: %s", s.name, m)
				}
			}
			var img *image.NRGBA
			if i == 0 {
				img = o.picture()
			} else {
				time.Sleep(400 * time.Millisecond)
				var r struct{ Result struct{ Data []byte } }
				got := c.do("Page.captureScreenshot", "")
				if err := json.Unmarshal([]byte(got[len(got)-1]), &r); err != nil {
					t.Fatal(err)
				}
				p, err := png.Decode(bytes.NewReader(r.Result.Data))
				if err != nil {
					t.Fatal(err)
				}
				img = image.NewNRGBA(p.Bounds())
				draw.Draw(img, img.Rect, p, image.Point{}, draw.Src)
			}
			if i == 0 {
				pictures[s.name] = img
			}
			if dir != "" {
				var b bytes.Buffer
				if err := png.Encode(&b, img); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, s.name+[]string{"-gomium", "-chromium"}[i]+".png"), b.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if s.method == "highlightNode" {
				c.do("Overlay.hideHighlight", "")
			}
		}
	}
	// The content of #box is orange under blue, its margin white under orange.
	img := pictures["box"]
	for _, want := range []struct {
		x, y int
		c    color.NRGBA
	}{{150, 40, color.NRGBA{158, 193, 223, 255}}, {150, 90, color.NRGBA{249, 204, 157, 255}}, {500, 40, color.NRGBA{255, 255, 255, 255}}} {
		if got := img.NRGBAAt(want.x, want.y); !close3(got, want.c) {
			t.Errorf("box: at %d, %d is %v, want %v", want.x, want.y, got, want.c)
		}
	}
}

func close3(a, b color.NRGBA) bool {
	d := func(a, b uint8) bool { return max(a, b)-min(a, b) < 4 }
	return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B) && a.A == b.A
}

// picture is the page with the overlay on it.
func (o *own) picture() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 800, 600))
	o.b.page.RenderViewport(img, 1, nil)
	o.s.Overlay().Paint(img, 1, 1)
	return img
}

// Inspect tells the client of the element, at once or when it is there.
func TestOverlayInspect(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": markedPage})+"/")
	n := o.b.page.Doc.ByID("bold")
	asked := func(l []string) bool { return strings.Contains(strings.Join(l, ""), `"Overlay.inspectNodeRequested"`) }
	o.s.Overlay().Inspect(n.Children[0])
	if asked(o.take()) {
		t.Error("the client is told before it is there")
	}
	o.do("DOM.enable", "")
	o.do("DOM.getDocument", `{"depth":-1}`)
	if !asked(o.do("Overlay.enable", "")) {
		t.Error("the client isn't told once it is there")
	}
	id := regexp.MustCompile(`"objectId":"((?:[^"\\]|\\.)*)"`).FindStringSubmatch(strings.Join(o.do("Runtime.evaluate", `{"expression":"document.body"}`), ""))
	if id == nil {
		t.Fatal("document.body has no objectId")
	}
	if got := strings.Join(o.do("Overlay.highlightNode", `{"objectId":"`+id[1]+`","highlightConfig":{}}`), ""); strings.Contains(got, `"error"`) || !strings.Contains(got, `"result"`) {
		t.Errorf("an object isn't marked: %s", got)
	}
	if o.s.Overlay().Inspect(n); !asked(o.take()) {
		t.Error("the client isn't told")
	}
}

// What the tab's session is told before the page has one goes to that one.
func TestOverlayInspectEarly(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": markedPage})+"/")
	var got []string
	s := NewTabSession(o.b, func(m []byte) { got = append(got, string(m)) })
	defer s.Close()
	o.b.tick()
	s.Overlay().Inspect(o.b.page.Doc.ByID("bold"))
	s.Receive([]byte(`{"id":1,"method":"Target.setAutoAttach","params":{"autoAttach":true,"waitForDebuggerOnStart":false,"flatten":true}}`))
	o.b.tick()
	id := s.Shown().ID()
	if id == "" {
		t.Fatalf("the page has no session: %v", got)
	}
	for i, m := range []string{"DOM.enable", "Overlay.enable"} {
		s.Receive([]byte(fmt.Sprintf(`{"id":%d,"sessionId":%q,"method":%q,"params":{}}`, i+2, id, m)))
		o.b.tick()
	}
	if all := strings.Join(got, "\n"); strings.Count(all, `"Overlay.inspectNodeRequested"`) != 1 {
		t.Errorf("the client isn't told once: %s", all)
	}
}

// The size of the page stands in its corner for a second after it has changed, if the client wants that.
func TestSizeWhileResizing(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": `<!doctype html><title>t</title><style>body { background: #2050a0 }</style>`})+"/")
	w, h := 0, 0
	size := func(x, y int) {
		w, h = x, y
		o.b.page.SetViewport(float64(x), float64(y))
	}
	written := func() bool {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		o.b.page.RenderViewport(img, 1, nil)
		o.s.Overlay().Paint(img, 1, 1)
		return img.NRGBAAt(w-3, 22) != img.NRGBAAt(5, 300)
	}
	size(790, 600)
	o.settle(0)
	o.do("DOM.enable", "")
	o.do("Overlay.enable", "")
	size(780, 600)
	o.settle(0)
	if written() {
		t.Error("the size is shown though nobody asked")
	}
	o.do("Overlay.setShowViewportSizeOnResize", `{"show":true}`)
	if o.settle(0); written() {
		t.Error("the size is shown before it changes")
	}
	size(800, 600)
	if o.settle(0); !written() {
		t.Fatal("the size isn't shown")
	}
	o.settle(600 * time.Millisecond)
	size(800, 590)
	if o.settle(600 * time.Millisecond); !written() {
		t.Error("the size goes before a second has passed since the last change")
	}
	if o.settle(700 * time.Millisecond); written() {
		t.Error("the size stays")
	}
	size(800, 600)
	o.settle(0)
	o.do("Overlay.disable", "")
	if written() {
		t.Error("the size stays when the overlay is off")
	}
}

// TestScreenshotHighlight: a client's picture of the page has the highlight in it, as in Chromium.
func TestScreenshotHighlight(t *testing.T) {
	c := newTalker(t, newTab(t, site(t, map[string]string{"/": `<body style="margin: 0"><div id=d style="width: 100px; height: 100px; background: red">`})+"/"))
	c.ask("DOM.enable", "{}")
	c.ask("Overlay.enable", "{}")
	c.ask("DOM.getDocument", `{"depth":-1}`)
	at := func(params string, x, y int) color.NRGBA {
		t.Helper()
		c.id++
		c.answer = ""
		c.s.Receive([]byte(fmt.Sprintf(`{"id":%d,"method":"Page.captureScreenshot","params":%s}`, c.id, params)))
		for i := 0; i < 200 && c.answer == ""; i++ { // it comes with the next frame
			c.b.tick()
			time.Sleep(5 * time.Millisecond)
		}
		var r struct{ Result struct{ Data []byte } }
		if err := json.Unmarshal([]byte(c.answer), &r); err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(r.Result.Data))
		if err != nil {
			t.Fatal(err)
		}
		return color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
	}
	red, brown := color.NRGBA{255, 0, 0, 255}, color.NRGBA{127, 64, 0, 255}
	clip := `{"clip":{"x":40,"y":40,"width":20,"height":20,"scale":2}}`
	if got := at("{}", 50, 80); got != red {
		t.Errorf("without a highlight: %v", got)
	}
	n := c.b.page.Doc.ByID("d")
	c.ask("Overlay.highlightNode", fmt.Sprintf(`{"backendNodeId":%d,"highlightConfig":{"contentColor":{"r":0,"g":128,"b":0,"a":0.5}}}`, c.s.Nodes().Backend(n)))
	for _, params := range []string{"{}", clip} {
		if got := at(params, 30, 30); !close3(got, brown) {
			t.Errorf("%s: %v, want %v", params, got, brown)
		}
	}
	c.ask("Overlay.hideHighlight", "{}")
	if got := at("{}", 50, 80); got != red {
		t.Errorf("after the highlight: %v", got)
	}
}
