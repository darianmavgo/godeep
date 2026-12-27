package devtools

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func quoted(s string) string { b, _ := json.Marshal(s); return string(b) }

// unquoted is the string that s begins with, in JSON.
func unquoted(s string) (v string) {
	_ = json.NewDecoder(strings.NewReader(s)).Decode(&v)
	return v
}

const dragPage = `<!DOCTYPE html><title>x</title><style>body { margin: 0; height: 600px; font: 16px/20px monospace } body > * { position: absolute; margin: 0; box-sizing: border-box; width: 100px; height: 40px }</style>
<body><div id=d draggable=true style="left:0;top:0"><b id=in>drag</b></div>
<a id=a href=/other#x style="left:0;top:50px"> a  link </a>
<img id=i src=/i.svg alt=pic style="left:0;top:100px">
<p id=s style="left:0;top:150px">some words</p>
<div id=p style="left:0;top:200px"><input id=c value=abc style="width:90px"></div>
<div id=t style="left:200px;top:0"><i id=k style="display:block;width:50px;height:20px"></i></div>
<div id=u style="left:200px;top:50px">none</div>
<input id=f style="left:200px;top:100px" value="one two">
<div id=e contenteditable style="left:200px;top:150px">edit</div>
<textarea id=g style="left:200px;top:200px">area</textarea>
<iframe id=w src=/frame style="left:400px;top:0;width:200px;height:200px;border:0"></iframe>
<script>var log = [], start = null, over = null, prevent = true;
const say = (w) => { for (const n of ["pointerdown","pointermove","pointerup","pointercancel","mousedown","mousemove","mouseup","click","dragstart","drag","dragenter","dragover","dragleave","drop","dragend","beforeinput","input","selectstart"])
	w.addEventListener(n, (e) => {
		const name = (n) => n ? n.id || n.nodeName : "-", t = e.dataTransfer;
		let s = n + " " + name(e.target);
		if (e instanceof w.DragEvent) s += " " + name(e.relatedTarget) + " " + [e.clientX, e.clientY, e.pageY, e.button, e.buttons, e.detail, e.which].join() + (e.ctrlKey ? " ctrl" : "") + (e.cancelable ? "" : " fixed") + (e.composed ? "" : " open");
		if (e.inputType) s += " " + e.inputType + " " + e.data;
		if (t) s += " " + t.dropEffect + "/" + t.effectAllowed + " " + t.types + " " + t.items.length + " " + t.files.length + " " + JSON.stringify(t.getData("text/plain"));
		if (n === "drop") s += " " + JSON.stringify([t.getData("url"), t.getData("text/html"), t.getData("text/x")]);
		log.push(s);
		if (n === "dragstart" && start) start(e);
		if ((n === "dragover" || n === "dragenter") && e.target.closest?.("#t")) { if (over) over(e); if (prevent) e.preventDefault(); }
		if (n === "drop" && e.target.closest?.("#t")) e.preventDefault();
	}, true); };
say(window);
document.getElementById("w").onload = (e) => say(e.target.contentWindow);
const said = () => log.splice(0).join("\n") + "\n= " + JSON.stringify([c.value, f.value, e.innerHTML, g.value, String(getSelection()), document.activeElement.id]);</script>`

// here writes the events of Input in a step in one way.
func here(s string) string {
	l := strings.Split(s, "\n")
	for i := range l {
		var v any
		if strings.HasPrefix(l[i], "{") && json.Unmarshal([]byte(l[i]), &v) == nil {
			b, _ := json.Marshal(v)
			l[i] = string(b)
		}
	}
	return strings.Join(l, "\n")
}

// TestDrag drags with the mouse and with Input's own commands, as Chromium 162 tells a page
// and the client of it.
func TestDrag(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kind, text := "text/html", dragPage
		switch r.URL.Path {
		case "/i.svg":
			kind, text = "image/svg+xml", `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20"/>`
		case "/frame":
			text = `<!DOCTYPE html><style>body { margin: 0 } div { width: 100px; height: 50px }</style><div id=x draggable=true>x</div><div id=t>y</div>`
		case "/other":
			text = `other`
		}
		w.Header().Set("Content-Type", kind)
		_, _ = w.Write([]byte(text))
	}))
	defer srv.Close()
	const data = `"data":{"items":[{"mimeType":"text/plain","data":"hi"},{"mimeType":"text/x","data":"xx"},{"mimeType":"text/html","data":"<b>hi</b>","baseURL":"http://a.test/"},{"mimeType":"text/uri-list","data":"http://a.test/b","title":"T"}],"dragOperationsMask":`
	const plain = `"data":{"items":[{"mimeType":"text/plain","data":"hi"}],"dragOperationsMask":1}`
	// down, to and up are the mouse's button and way; js runs a script; anything else is a command.
	steps := [][2]string{
		// An element that a script drags, over what takes it and what doesn't.
		{"down", "10,10"}, {"to", "12,11"}, {"to", "20,20"}, {"to", "21,21"}, {"to", "230,60"}, {"to", "260,30"}, {"to", "261,30"}, {"to", "210,10"}, {"up", "210,10"}, {"to", "10,300"},
		{"down", "10,10"}, {"to", "30,20"}, {"to", "230,60"}, {"up", "230,60"}, {"to", "10,300"},
		{"js", `start = (e) => { e.dataTransfer.setData("text/plain", "mine"); e.dataTransfer.setData("text/x", "x"); e.dataTransfer.effectAllowed = "copy" }`},
		{"down", "10,10"}, {"to", "260,30"}, {"up", "260,30"},
		{"js", `over = (e) => e.dataTransfer.dropEffect = "move"`}, {"down", "10,10"}, {"to", "260,30"}, {"to", "261,30"}, {"up", "260,30"},
		{"js", `start = (e) => { e.dataTransfer.effectAllowed = "copyLink" }; over = (e) => e.dataTransfer.dropEffect = "link"`}, {"down", "10,10"}, {"to", "260,30"}, {"up", "260,30"},
		{"js", `start = (e) => { e.dataTransfer.effectAllowed = "none" }; over = null`}, {"down", "10,10"}, {"to", "260,30"}, {"up", "260,30"},
		{"js", `start = (e) => e.preventDefault()`}, {"down", "10,10"}, {"to", "260,30"}, {"to", "262,30"}, {"up", "260,30"},
		{"js", `start = null; prevent = false`}, {"down", "10,10"}, {"to", "260,30"}, {"up", "260,30"},
		{"js", `prevent = true; d.addEventListener("mousedown", (e) => e.preventDefault(), {once: true})`}, {"down", "10,10"}, {"to", "260,30"}, {"up", "260,30"},
		// A click on what can be dragged.
		{"down", "10,10"}, {"to", "12,10"}, {"up", "12,10"},
		// A link, a picture and what is selected.
		{"down", "10,60"}, {"to", "260,30"}, {"up", "260,30"},
		{"down", "10,110"}, {"to", "260,30"}, {"up", "260,30"},
		{"js", `getSelection().selectAllChildren(s)`}, {"down", "20,160"}, {"to", "260,30"}, {"up", "260,30"},
		{"down", "20,160"}, {"up", "20,160"},
		{"down", "20,160"}, {"to", "60,160"}, {"up", "60,160"},
		// Into what can be edited.
		{"js", `getSelection().selectAllChildren(s)`}, {"down", "20,160"}, {"to", "299,170"}, {"to", "298,170"}, {"up", "298,170"},
		{"js", `getSelection().selectAllChildren(s)`}, {"down", "20,160"}, {"to", "299,120"}, {"to", "298,120"}, {"up", "298,120"},
		{"js", `c.focus(); c.select()`}, {"down", "10,215"}, {"to", "299,220"}, {"to", "298,205"}, {"up", "298,205"},
		// Into and out of a frame.
		{"down", "10,10"}, {"to", "410,60"}, {"to", "411,60"}, {"to", "410,20"}, {"to", "260,30"}, {"up", "260,30"},
		{"down", "410,10"}, {"to", "430,30"}, {"to", "260,30"}, {"up", "260,30"},
		// The commands by themselves.
		{"dispatchDragEvent", `{"type":"dragEnter","x":260,"y":30,` + data + `1}}`}, {"dispatchDragEvent", `{"type":"dragOver","x":260,"y":30,"modifiers":2,` + data + `1}}`}, {"dispatchDragEvent", `{"type":"dragOver","x":230,"y":60,` + data + `1}}`},
		{"dispatchDragEvent", `{"type":"dragOver","x":260,"y":30,` + data + `1}}`}, {"dispatchDragEvent", `{"type":"drop","x":260,"y":30,` + data + `1}}`},
		{"dispatchDragEvent", `{"type":"dragEnter","x":260,"y":30,` + data + `19}}`}, {"dispatchDragEvent", `{"type":"dragCancel","x":260,"y":30,` + data + `19}}`}, {"dispatchDragEvent", `{"type":"dragOver","x":260,"y":30,` + data + `19}}`},
		{"dispatchDragEvent", `{"type":"dragEnter","x":299,"y":120,` + plain + `}`}, {"dispatchDragEvent", `{"type":"dragOver","x":298,"y":120,` + plain + `}`}, {"dispatchDragEvent", `{"type":"drop","x":298,"y":120,` + plain + `}`},
		{"dispatchDragEvent", `{"type":"drop","x":298,"y":120,` + plain + `}`},
		{"dispatchDragEvent", `{"type":"dragEnter","x":299,"y":170,` + plain + `}`}, {"dispatchDragEvent", `{"type":"drop","x":298,"y":170,` + plain + `}`},
		{"dispatchDragEvent", `{"type":"x","x":1,"y":1,` + plain + `}`}, {"dispatchDragEvent", `{"type":"dragOver","x":1,"y":1}`}, {"dispatchDragEvent", `{"type":"dragOver","x":1,"y":1,"data":{"items":[]}}`}, {"dispatchDragEvent", `{"type":"dragOver","x":1,` + plain + `}`},
		{"dispatchDragEvent", `{"type":"dragOver","x":1,"y":1,"data":{"items":[{"mimeType":"text/plain"}],"dragOperationsMask":1}}`}, {"dispatchDragEvent", `{"type":"dragOver","x":1,"y":1,"data":{"dragOperationsMask":1}}`},
		// A client that takes the drags itself.
		{"setInterceptDrags", `{}`}, {"setInterceptDrags", `{"enabled":true}`},
		{"js", `start = (e) => { e.dataTransfer.setData("text/plain", "mine"); e.dataTransfer.setData("text/x", "x"); e.dataTransfer.effectAllowed = "copy" }`},
		{"down", "10,10"}, {"to", "30,20"}, {"to", "260,30"}, {"dispatchDragEvent", `{"type":"dragEnter","x":260,"y":30,` + plain + `}`}, {"dispatchDragEvent", `{"type":"dragOver","x":261,"y":30,` + plain + `}`}, {"dispatchDragEvent", `{"type":"drop","x":260,"y":30,` + plain + `}`}, {"up", "260,30"},
		{"js", `start = null`}, {"down", "10,60"}, {"to", "30,70"}, {"dispatchDragEvent", `{"type":"dragCancel","x":260,"y":30,` + plain + `}`}, {"up", "30,70"},
		{"down", "10,110"}, {"to", "30,120"}, {"up", "30,120"}, {"to", "31,120"}, {"dispatchDragEvent", `{"type":"dragCancel","x":260,"y":30,` + plain + `}`},
		{"js", `getSelection().selectAllChildren(s)`}, {"down", "20,160"}, {"to", "60,170"}, {"dispatchDragEvent", `{"type":"dragCancel","x":260,"y":30,` + plain + `}`}, {"up", "60,170"},
		{"down", "10,10"}, {"to", "30,20"}, {"dispatchDragEvent", `{"type":"dragCancel","x":260,"y":30,` + plain + `}`}, {"up", "30,20"},
		{"setInterceptDrags", `{"enabled":false}`}, {"down", "10,10"}, {"to", "260,30"}, {"up", "260,30"},
		// Given up, by the client and with Escape.
		{"cancelDragging", `{}`},
		{"down", "10,10"}, {"to", "260,30"}, {"cancelDragging", `{}`}, {"up", "260,30"}, {"to", "261,30"},
		{"down", "10,10"}, {"to", "260,30"}, {"dispatchKeyEvent", `{"type":"rawKeyDown","key":"Escape","code":"Escape","windowsVirtualKeyCode":27}`}, {"up", "260,30"}, {"to", "261,30"},
	}
	say := func(c asker) string {
		var b strings.Builder
		at, held := "", 0
		for _, s := range steps {
			b.WriteString("=== " + s[0] + " " + s[1] + "\n")
			var l []string
			x, y, _ := strings.Cut(s[1], ",")
			mouse := func(kind string, button string) {
				at = `"x":` + x + `,"y":` + y
				l = c.do("Input.dispatchMouseEvent", `{"type":"`+kind+`",`+at+`,"button":"`+button+`","buttons":`+string(rune('0'+held))+`,"clickCount":1}`)
			}
			switch s[0] {
			case "down":
				mouse("mouseMoved", "none")
				held = 1
				mouse("mousePressed", "left")
			case "up":
				held = 0
				mouse("mouseReleased", "left")
			case "to":
				mouse("mouseMoved", map[int]string{0: "none", 1: "left"}[held])
			case "js":
				l = c.do("Runtime.evaluate", `{"expression":`+quoted(s[1]+"; 0")+`}`)
			default:
				l = c.do("Input."+s[0], s[1])
			}
			if len(l) == 0 {
				t.Errorf("%s %s has no answer", s[0], s[1])
			}
			time.Sleep(30 * time.Millisecond)
			l = append(l, c.run("0")...)
			for _, m := range l {
				if _, why, ok := strings.Cut(m, `"error":`); ok {
					b.WriteString("error: " + regexp.MustCompile(` at position \d+|,"id":\d+`).ReplaceAllString(why, "") + "\n")
				} else if strings.Contains(m, "Input.dragIntercepted") {
					b.WriteString(strings.ReplaceAll(m, srv.URL, "HERE") + "\n")
				}
			}
			for _, m := range c.do("Runtime.evaluate", `{"expression":"said()"}`) {
				if _, v, ok := strings.Cut(m, `"value":`); ok {
					b.WriteString(strings.ReplaceAll(strings.ReplaceAll(unquoted(v), srv.URL, "HERE"), "\r", "␍") + "\n")
				}
			}
		}
		return b.String()
	}
	file := filepath.Join("testdata", "drag.txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		c := newChromium(t, chromium, srv.URL+"/")
		time.Sleep(time.Second)
		if err := os.WriteFile(file, []byte(say(c)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "=== ")
	got := strings.Split(say(newOwn(t, srv.URL+"/")), "=== ")
	if len(got) != len(want) {
		t.Errorf("%d steps, not %d", len(got), len(want))
	}
	for i := range min(len(got), len(want)) {
		if got[i] = here(got[i]); got[i] != here(want[i]) {
			t.Errorf("step %d\n--- got\n%s--- want\n%s", i, got[i], want[i])
		}
	}
}
