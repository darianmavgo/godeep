package content

import (
	"context"
	"strings"
	"testing"
)

// Scripts with defer and modules run after the whole document, in its order;
// GitLab's module reads what an inline script below it sets.
func TestDeferredScripts(t *testing.T) {
	const src = `data:text/javascript,`
	p, err := LoadHTML(context.Background(), "https://example.com/", `<!doctype html><script>const o = [];
			document.addEventListener("readystatechange", () => o.push(document.readyState));
			document.addEventListener("DOMContentLoaded", () => o.push("ready"));</script>
		<script type=module>o.push("module" + (document.currentScript === null))</script>
		<script defer src="`+src+`o.push('defer')"></script>
		<script defer>o.push("inline")</script>
		<script src="`+src+`o.push('src')"></script>
		<script>o.push(document.readyState)</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.EvalConsole(`o.join()`)
	if err != nil || !strings.HasPrefix(strings.Trim(got, `"`), "inline,src,loading,interactive,moduletrue,defer,ready") {
		t.Errorf("order: %s %v %v", got, err, p.JSErrors)
	}
	got, err = p.EvalConsole(`const l = document.scripts, d = Object.getOwnPropertyDescriptor(HTMLCollection.prototype, "length");
		[d.get.call(l), l instanceof NodeList, typeof l.forEach, [...l].length, typeof setImmediate].join()`)
	if err != nil || strings.Trim(got, `"`) != "6,false,undefined,6,undefined" {
		t.Errorf("collection: %s %v", got, err)
	}
}

// Pages put their own functions in the place of the DOM's. What Gomium does
// itself doesn't go through them: OneTrust's setAttribute sets the style, which
// must not call it again.
func TestPageWrapsTheDOM(t *testing.T) {
	p, err := LoadHTML(context.Background(), "https://example.com/", `<!doctype html><p id=p>x</p><script>
		const own = Element.prototype.setAttribute, was = {};
		let calls = 0;
		Element.prototype.setAttribute = function (n, v) { calls++; if (n !== "style") own.call(this, n, v); else this.style.color = "red"; };
		const el = document.getElementById("p");
		el.setAttribute("style", "color: red"); el.className = "c"; el.dataset.a = "1"; el.hidden = true; el.classList.add("d");
		was.calls = calls === 1 && el.outerHTML === '<p id="p" style="color: red;" class="c d" data-a="1" hidden="">x</p>';
		const get = (k) => Object.getOwnPropertyDescriptor(XMLHttpRequest.prototype, k), x = new XMLHttpRequest();
		get("responseType").set.call(x, "json"); get("responseType").set.call(x, "no");
		was.xhr = get("readyState").get.call(x) === 0 && x.responseType === "json" && x.upload === x.upload && Object.keys(x).length === 0;
		x.open("GET", "/"); was.open = x.readyState === 1;
	</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := p.EvalConsole(`document.getElementById("p").outerHTML + Object.keys(was).length + ":" + Object.keys(was).filter((k) => !was[k])`); err != nil || !strings.HasSuffix(strings.Trim(got, `"`), ">3:") {
		t.Errorf("wrong: %s %v %v", got, err, p.JSErrors)
	}
}
