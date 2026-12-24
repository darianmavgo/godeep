package content

import "testing"

// The handlers of a body for the window's events are the window's.
func TestBodyHandlers(t *testing.T) {
	p := framed(t, map[string]string{"/": `<!doctype html><script>var log = []; addEventListener("load", () => log.push("head"))</script>
<body onload="log.push('text ' + (this === window))" onhashchange="log.push('hash')" onclick="log.push('click')">
<script>
log.push(typeof onload, onload === document.body.onload);
addEventListener("load", () => log.push("body"));
</script>`}, nil)
	if got := eval(t, p, `log.join()`); got != "function,true,head,text true,body" {
		t.Errorf("at load: %v", got)
	}
	if got := eval(t, p, `log = []; document.body.onresize = () => log.push("size"); const f = onresize;
dispatchEvent(new Event("resize")); dispatchEvent(new Event("hashchange")); document.body.setAttribute("onhashchange", "log.push('new')");
dispatchEvent(new Event("hashchange")); document.body.removeAttribute("onhashchange"); dispatchEvent(new Event("hashchange"));
document.body.click(); document.body.dispatchEvent(new Event("resize"));
log.push(f === document.body.onresize, onhashchange === null, onclick === null, document.createElement("body").onresize === f); log.join()`); got != "size,hash,new,click,true,true,true,true" {
		t.Errorf("later: %v", got)
	}
}
