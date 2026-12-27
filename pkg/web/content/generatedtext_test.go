package content

import (
	"strings"
	"testing"
)

// generated is a page in which attr(), counters and quotes say something in the page and in
// two shadow trees, one of them in the other and the first to say something. Each says as many letters as it is wide.
const generated = `<!doctype html><style>
body{margin:0;font:16px/20px monospace;counter-reset:c 7}
b{display:inline-block;font-weight:400}
.a::before{content:attr(data-a)} .n::before{counter-increment:c;content:counter(c) "x"} .q::before{content:open-quote} .q::after{content:close-quote}
</style><div id=h><b class=n></b></div><b class=a data-a=page></b><b class=n></b><script>
const css = '<style>b{display:inline-block;font-weight:400}.a::before{content:attr(data-a)} .n::before{counter-increment:c;content:counter(c) "x"} .q::before{content:open-quote} .q::after{content:close-quote}</style>';
const s = document.getElementById("h").attachShadow({mode: "open"});
s.innerHTML = css + '<b class=a data-a=outer1></b><b class=n></b><slot></slot><div id=i></div><b class=q><b class=q>i</b></b>';
const t = s.getElementById("i").attachShadow({mode: "open"});
t.innerHTML = css + '<b class=a data-a=innermost></b><b class=n></b>';
const one = document.createElement("b"); one.textContent = "m"; document.body.append(one); const w = one.getBoundingClientRect().width;
globalThis.told = [document, s, t].map(r => [...r.querySelectorAll("b[class]")].map(e => e.className + Math.round(e.getBoundingClientRect().width / w)).join(" ")).join(" | ");
</script>`

// TestGeneratedInShadow: what CSS writes is there in every shadow tree, and counts through them.
func TestGeneratedInShadow(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://a.test/", generated, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, _, err := p.Runtime.EvalText("told", "t")
	if want := "n2 a4 n3 | a6 n2 q5 q3 | a9 n3"; err != nil || strings.Trim(got, `"`) != want { // Chromium 162
		t.Errorf("got %s, %v; want %s", got, err, want)
	}
}

// TestDisplayInShadow: what is in a flex box or grid is a block there, also through shadow trees and slots.
func TestDisplayInShadow(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://a.test/", `<!doctype html><body><div id=h style="display:inline-flex"><i id=a style="display:inline-flex"></i></div><div id=k style="display:flex"></div><script>
const s = h.attachShadow({mode: "open"}); s.innerHTML = '<b style="display:inline-block"></b><slot></slot><div style="display:grid"><slot name=x></slot></div>';
const t = k.attachShadow({mode: "open"}); t.innerHTML = '<b style="display:inline-grid"></b><div><slot></slot></div>';
k.innerHTML = '<i style="display:inline-flex"></i>';
globalThis.told = [s.querySelector("b"), a, t.querySelector("b"), k.firstChild].map(e => getComputedStyle(e).display).join(" ");
</script>
`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, _, err := p.Runtime.EvalText("told", "t")
	if want := "block flex grid inline-flex"; err != nil || strings.Trim(got, "\"") != want { // Chromium 162
		t.Errorf("got %s, %v; want %s", got, err, want)
	}
}
