package content

import (
	"strings"
	"testing"

	"github.com/darianmavgo/gomium/web/layout"
)

// Where a click leads when both a script and what was clicked go somewhere: to
// the later one, as in Chromium 162.
func TestClickAndScriptGoSomewhere(t *testing.T) {
	for _, c := range [][2]string{
		{`<a id=x href="b.html" onclick="location='c.html'">link</a>`, "b.html"},
		{`<a id=x href="b.html" onclick="location='c.html';return false">link</a>`, "c.html"},
		{`<a id=x href="#" onclick="location='c.html'">link</a>`, "c.html"},
		{`<a id=x href="javascript:void(0)" onclick="location.href='c.html'">link</a>`, "c.html"},
		{`<a id=x href="#k" onclick="location.assign('c.html')">link</a><p id=k>`, "c.html"},
		{`<button id=x onclick="location='c.html'">button</button>`, "c.html"},
		{`<form action="b.html"><button id=x onclick="location='c.html'">button</button></form>`, "b.html?"},
		{`<form action="b.html"><button id=x type=button onclick="form.submit();location='c.html'">button</button></form>`, "c.html"},
		{`<form action="b.html"><button id=x type=button onclick="location='c.html';form.submit()">button</button></form>`, "b.html?"},
		{`<label id=x onclick="location='c.html'"><input type=checkbox>label</label>`, "c.html"},
	} {
		p := loadHTML(t, "<!doctype html><body>"+c[0])
		x, y, w, h, _ := layout.NodeRect(p.LayoutBox(800, nil), p.Doc.ByID("x"))
		res := p.Click(x+w/2, y+h/2, nil)
		if got := res.Navigate[strings.LastIndex(res.Navigate, "/")+1:]; got != c[1] {
			t.Errorf("%s: %q, want %q", c[0], got, c[1])
		}
	}
}

// What history and location say of addresses, states and scrolling.
func TestHistoryAddressesAsChromium(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body>`)
	evals(t, p, [][2]string{
		{`history.pushState({d: new Date(5)}, "", "#k"); history.pushState(2, "", ""); location.hash + history.state`, "#k2"},
		{`history.scrollRestoration = "manual"; history.pushState(3, "", "#m"); history.scrollRestoration`, "manual"},
		{`history.scrollRestoration = "auto"; var f = document.createElement("iframe"); document.body.append(f); var w = f.contentWindow; w.history.pushState(1, "", "about:blank#z"); w.location.href`, "about:blank#z"},
		{`try { w.history.pushState(1, "", "about:blank?z") } catch (e) { e.name }`, "SecurityError"},
		{`var l = w.location, h = w.history; f.remove(); l.assign("http://test:test/"); l.ancestorOrigins.length + "" + l.reload()`, "0undefined"},
		{`try { h.length } catch (e) { e.message }`, "Failed to read the 'length' property from 'History': May not use a History object associated with a Document that is not fully active"},
	})
}

// A form whose action is a script runs it as it is.
func TestFormRunsScript(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body><form action="javascript:void(document.title='sent')"><button id=x>`)
	x, y, w, h, _ := layout.NodeRect(p.LayoutBox(800, nil), p.Doc.ByID("x"))
	if res := p.Click(x+w/2, y+h/2, nil); res.Navigate != "" {
		t.Errorf("leads to %q", res.Navigate)
	}
	p.Tick()
	evals(t, p, [][2]string{{`document.title`, "sent"}})
}

// Scripts may lead the page somewhere 200 times in ten seconds, as in Chromium 162.
func TestHistoryLimit(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body>`)
	evals(t, p, [][2]string{
		{`for (let i = 1; i < 300; i++) history.replaceState(i, "", "#" + i); location.hash + history.state`, "#200200"},
		{`location.hash = "x"; location.hash`, "#200"},
		{`try { history.pushState(1, "", "http://a.test/") } catch (e) { e.name }`, "SecurityError"},
	})
}

// What window and location are can't be changed, and window.stop keeps the page
// where it is, as in Chromium 162.
func TestWindowStaysItself(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body>`)
	evals(t, p, [][2]string{
		{`var no = (f) => { try { return f(); } catch (e) { return e.message; } }; no(() => Object.setPrototypeOf(location, {}))`, "Immutable prototype object '[object Location]' cannot have their prototype set"},
		{`no(() => Object.setPrototypeOf(window, {}))`, "Immutable prototype object '#<Window>' cannot have their prototype set"},
		{`no(() => Object.preventExtensions(window))`, "Cannot prevent extensions"},
		{`Reflect.setPrototypeOf(EventTarget.prototype, {})`, "false"},
		{`Reflect.setPrototypeOf(location, Location.prototype)`, "true"},
		{`location.search = "?1"; stop(); 1`, "1"},
	})
	if p.PendingNav != "" {
		t.Errorf("leads to %q after stop()", p.PendingNav)
	}
}

// An empty frame has the address that it was given, and a fragment alone loads
// nothing.
func TestEmptyFrameAddress(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body>`)
	evals(t, p, [][2]string{{`["about:blank", "about:blank?a", "about:blank#b", "ABOUT:blank?a#b"].map((u) => {
		const f = document.createElement("iframe");
		let loads = 0;
		f.onload = () => loads++;
		f.src = u;
		document.body.append(f);
		return loads + f.contentWindow.location.href;
	}).join()`, "1about:blank,1about:blank?a,0about:blank#b,1about:blank?a#b"}})
}
