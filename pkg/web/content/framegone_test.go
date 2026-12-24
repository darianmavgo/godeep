package content

import "testing"

// What a script took from a frame works after the frame is gone, as in
// Chromium: scripts take functions from an empty frame, which no other script
// can have replaced, and remove it at once.
func TestTakenFromARemovedFrame(t *testing.T) {
	p := loadHTML(t, `<!doctype html><p id=x>1</p><script>
const f = document.createElement("iframe"); document.body.append(f);
const w = f.contentWindow;
window.took = { w, doc: w.document, has: w.Object.prototype.hasOwnProperty, JSON: w.JSON, set: w.setTimeout, clear: w.clearTimeout, listen: w.EventTarget.prototype.addEventListener, P: w.Promise, el: w.document.createElement("b") };
window.said = []; f.remove();
window.atOnce = [took.has.call({ a: 1 }, "a"), took.JSON.stringify({ a: 1 }), (0, took.set)(() => 0, 1), w.closed, String(w.parent), String(took.doc.defaultView), String(f.contentWindow), typeof w.setTimeout, w.document === took.doc];
w.fetch("/x").catch((e) => { window.refused = e.message });
document.body.append(f); window.again = (f.contentWindow !== w) + "" + f.contentWindow.closed + w.closed; f.remove();
</script>`)
	p.LayoutBox(800, nil)
	evals(t, p, [][2]string{
		{`atOnce.join()`, `true,{"a":1},0,true,null,null,null,function,true`},
		{`took.has.call({ a: 1 }, "a") + took.JSON.stringify({ a: [1] })`, `true{"a":[1]}`},
		{`took.listen.call(x, "own", () => said.push("event")); x.dispatchEvent(new Event("own")); said.join()`, "event"},
		{`took.set.call(window, () => said.push("timer"), 0); took.clear.call(window, 0); (0, took.clear)(3); typeof (0, took.set)(() => said.push("never"), 0)`, "number"},
		{`took.P.resolve(4).then((v) => said.push(v)); took.w.closed + "" + took.w.parent + took.doc.defaultView`, "truenullnull"},
		{`again + refused`, "truefalsetrueFailed to execute 'fetch' on 'Window': The global scope is shutting down."},
		{`took.el.textContent = "in"; took.doc.body.append(took.el); took.doc.body.innerHTML + took.el.offsetWidth`, "<b>in</b>0"},
		{`(() => { try { took.doc.defaultView; took.doc.title = "t"; return took.doc.title } catch (e) { return e.message } })()`, "t"},
	})
	for range 5 {
		p.Tick()
	}
	evals(t, p, [][2]string{{`said.join()`, "event,timer,4"}})
}
