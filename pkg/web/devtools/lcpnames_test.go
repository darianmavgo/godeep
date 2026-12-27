package devtools

import (
	"image"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestLargestNames has the largest text in a place that has no element of the page, or
// more than one box. The names are those of Chromium 162.
func TestLargestNames(t *testing.T) {
	const style = `<!doctype html><title>x</title><style>body{margin:0;font:16px Arial}#g::before{content:"generated words that are quite long";display:block;font-size:40px}#h::before{content:"inline generated words that are long";font-size:40px}input{font-size:40px;width:700px}</style>`
	pages, want := map[string]string{"/": "<!doctype html><title>x</title>"}, map[string]string{}
	for _, p := range [][3]string{
		{"/placeholder", `<input id=i placeholder="What needs to be done today?">`, "DIV id='placeholder'"},
		{"/value", `<input id=i value="What needs to be done today?">`, "DIV"},
		{"/block", `<div id=g></div>`, "::before"},
		{"/inline", `<div id=h></div>`, "DIV id='h'"},
		{"/anonymous", `<div id=a style="font-size:40px">some words in an anonymous block<p>x</p></div>`, "DIV id='a'"},
		{"/marker", `<ol style="font-size:200px"><li id=m style="list-style:upper-roman"></ol>`, "::marker"},
		{"/button", `<button style="font-size:40px" id=b>some words in a button</button>`, "BUTTON id='b'"},
		{"/submit", `<input type=submit id=s value="some words in a submit">`, "INPUT id='s'"},
		{"/select", `<select id=t style="font-size:40px"><option>some words in a select</select>`, "DIV"},
		{"/area", `<textarea id=e style="font-size:40px" placeholder="some words"></textarea>`, "DIV id='placeholder'"},
	} {
		pages[p[0]], want[p[0]] = style+p[1], p[2]
	}
	at := site(t, pages)
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	img := image.NewNRGBA(image.Rect(0, 0, 800, 600))
	for path, name := range want {
		c.must("Tracing.start", recordAll)
		c.ask("Page.navigate", `{"url":"`+at+path+`"}`)
		for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			b.tick()
			b.page.RenderViewport(img, 1, nil)
		}
		got := ""
		for _, m := range largest.FindAllStringSubmatch(strings.Join(c.said(), "\n"), -1) { // what came before the end
			got = m[1]
		}
		for _, e := range c.recording()["largestContentfulPaint::Candidate"] {
			got, _ = e.data("nodeName").(string)
		}
		if got != name {
			t.Errorf("%s: %q, want %q", path, got, name)
		}
	}
	c.must("Tracing.start", recordAll)
	if s := c.ask("DOM.getDocument", "{}"); !strings.Contains(s, "nodeId") {
		t.Error(s)
	}
	b.page.RenderViewport(img, 1, nil)
	time.Sleep(110 * time.Millisecond)
	b.tick()
	if m := c.recording(); len(m["Paint"]) == 0 || len(m["firstPaint"])+len(m["firstContentfulPaint"])+len(m["largestContentfulPaint::Candidate"]) > 0 {
		t.Error("a later recording has the first paint of the page")
	}
}

var largest = regexp.MustCompile(`"nodeName":"([^"]*)"[^{}]*\}\},"cat":"[^"]*","name":"largestContentfulPaint::Candidate"`)
