package content

import (
	"context"
	_ "embed"
	"strconv"
	"strings"
	"testing"
)

//go:embed testdata/calls.txt
var chromiumCalls string

//go:embed testdata/wasm.txt
var chromiumWasm string

// TestCallsAsChromium checks the errors of calls that Chromium's bindings or
// functions refuse, and that calls they take are taken.
func TestCallsAsChromium(t *testing.T) { saysAsChromium(t, chromiumCalls) }

// TestWasmAsChromium does it for WebAssembly.
func TestWasmAsChromium(t *testing.T) { saysAsChromium(t, chromiumWasm) }

func saysAsChromium(t *testing.T, list string) {
	for _, l := range strings.Split(strings.TrimSpace(strings.ReplaceAll(list, "\r", "")), "\n")[1:] {
		l, known := strings.CutPrefix(l, "!")
		a, b, _ := strings.Cut(l, "\t")
		src, err := strconv.Unquote(a)
		if err != nil {
			t.Fatal(err)
		}
		want, err := strconv.Unquote(b)
		if err != nil {
			t.Fatal(err)
		}
		p, err := LoadHTMLWithOptions(context.Background(), "https://a.test/", "<!doctype html><html><head></head><body></body></html>", Options{ViewportWidth: 800, ViewportHeight: 600})
		if err != nil {
			t.Fatal(err)
		}
		got, err := p.EvalConsole("(() => { try { (0, eval)(" + strconv.QuoteToASCII(src) + "); return '-'; } catch (e) { return !(e instanceof Object) ? '-' + e : '-' + e.name + ': ' + e.message; } })()")
		if err != nil {
			got = err.Error()
		} else if s, err := strconv.Unquote(got); err == nil {
			got = s
		}
		got = strings.TrimPrefix(got, "-")
		p.Close()
		switch {
		case got != want && !known:
			t.Errorf("%s\n got %s\nwant %s", src, got, want)
		case got == want && known:
			t.Errorf("%s is as in Chromium now: take its ! away", src)
		}
	}
}

var (
	//go:embed testdata/events.js
	eventsJS string
	//go:embed testdata/events.txt
	eventsAsked string
)

// Every kind of event with its fields and what is in them, as Chromium 162
// says (events.txt).
func TestEventsAsChromium(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", "<!doctype html><body>", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	v, err := p.EvalV8(t.Context(), eventsJS)
	if err != nil {
		t.Fatal(err)
	}
	got, want := strings.Split(strings.TrimSpace(v), "\n"), strings.Split(strings.TrimSpace(strings.ReplaceAll(eventsAsked, "\r", "")), "\n")
	if len(got) != len(want) {
		t.Errorf("%d lines, want %d", len(got), len(want))
	}
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			t.Errorf("got  %s\nwant %s", got[i], want[i])
		}
	}
}

// Only documents and elements have getElementsByTagName and its like: jQuery
// asks a node for it before it calls it. What puts HTML next to an element
// goes past what a page has put in place of insertAdjacentElement.
func TestNodesForLibraries(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", "<!doctype html><body><p id=p>", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, err := p.EvalV8(t.Context(), `(() => {
		const has = [document, document.body, document.createDocumentFragment(), document.createTextNode("")].map((n) => typeof n.getElementsByTagName + typeof n.getElementsByClassName);
		let asked = 0;
		Element.prototype.insertAdjacentElement = () => { asked++; };
		const p = document.getElementById("p");
		p.insertAdjacentHTML("beforeend", "<b>1</b>"); p.insertAdjacentText("afterbegin", "0"); p.insertAdjacentHTML("afterend", "<i>2</i>");
		return has.join() + " " + asked + " " + document.body.innerHTML;
	})()`)
	if want := "functionfunction,functionfunction,undefinedundefined,undefinedundefined 0 <p id=\"p\">0<b>1</b></p><i>2</i>"; err != nil || strings.TrimSpace(got) != want {
		t.Errorf("got %s (%v)\nwant %s", got, err, want)
	}
}
