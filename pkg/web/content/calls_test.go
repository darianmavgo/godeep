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
