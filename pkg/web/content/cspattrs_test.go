package content

import (
	"net/http"
	"strings"
	"testing"
)

// TestStyleAttributePolicy has the attributes style that a policy is against say
// nothing, and what scripts write through element.style count.
func TestStyleAttributePolicy(t *testing.T) {
	const page = `<!DOCTYPE html>
<p id=a style="color: rgb(1, 2, 3)" onclick="window.ran = 1">a</p>
<p id=b>b</p><p id=c>c</p><p id=d>d</p><div id=e></div>
<script nonce=n>
var seen = [], at = [];
document.addEventListener("securitypolicyviolation", (e) => { seen.push(e.effectiveDirective + "|" + e.blockedURI); at.push(e.lineNumber > 0 && e.sourceFile === location.href); });
const $ = (id) => document.getElementById(id), color = (e) => getComputedStyle(e).color;
var first = [color($("a")), $("a").style.color, $("a").getAttribute("style")].join("|");
$("b").setAttribute("style", "color: rgb(4, 5, 6)");
$("c").style.color = "rgb(7, 8, 9)";
$("d").style = "color: rgb(10, 11, 12)";
$("e").innerHTML = '<i style="color: rgb(13, 14, 15)">i</i>';
var then = [color($("b")), color($("c")), color($("d")), color($("e").firstChild)].join("|");
var copy = $("c").cloneNode(true), copied = $("a").cloneNode(true);
document.body.append(copy, copied);
var copies = [color(copy), color(copied)].join("|");
$("c").setAttribute("style", $("c").getAttribute("style")); // refused now: what was before counts
$("a").click();
try { eval("1"); var refused = "no"; } catch (e) { var refused = e.name; }
</script>`
	p, err := LoadHTMLWithOptions(t.Context(), "https://a.test/", page, Options{Header: http.Header{
		"Content-Security-Policy": {"script-src 'nonce-n'; style-src 'self'"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const none = "rgb(0, 0, 0)"
	for expr, want := range map[string]string{
		"first":         none + "||color: rgb(1, 2, 3)",
		"then":          none + "|rgb(7, 8, 9)|rgb(10, 11, 12)|" + none,
		"copies":        "rgb(7, 8, 9)|" + none,
		"refused":       "EvalError",
		"typeof ran":    "undefined",
		`color($("c"))`: "rgb(7, 8, 9)",
	} {
		if v, err := p.EvalV8(t.Context(), expr); err != nil || v != want {
			t.Errorf("%s: %v %v, not %s", expr, v, err, want)
		}
	}
	p.tellViolations()
	if v, err := p.EvalV8(t.Context(), `"" + at.filter((x) => !x).length`); err != nil || v != "1" { // of the event attribute
		t.Errorf("reports without a place: %v %v", v, err)
	}
	v, err := p.EvalV8(t.Context(), `seen.join(" ")`)
	if err != nil {
		t.Fatal(err)
	}
	s := v
	if n := strings.Count(s, "style-src-attr|inline"); n != 4 {
		t.Errorf("%d refused styles: %s", n, s)
	}
	if strings.Count(s, "script-src-attr|inline") != 1 || strings.Count(s, "script-src|eval") != 1 {
		t.Errorf("reports: %s", s)
	}
}

// TestEditUnderPolicy has the browser's own edits count where a policy is against
// attributes style, with the text that Chromium writes.
func TestEditUnderPolicy(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://a.test/", `<!DOCTYPE html><div id=h contenteditable>x</div><script nonce=n>
h.focus(); getSelection().selectAllChildren(h); document.execCommand("indent");
var q = h.querySelector("blockquote"), got = q.getAttribute("style") + "|" + getComputedStyle(q).marginLeft;
</script>`, Options{Header: http.Header{"Content-Security-Policy": {"script-src 'nonce-n'; style-src 'self'"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if v, err := p.EvalV8(t.Context(), "got"); err != nil || v != "margin: 0 0 0 40px; border: none; padding: 0px;|40px" {
		t.Errorf("indent: %v %v", v, err)
	}
}
