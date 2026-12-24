package content

import (
	"context"
	"testing"
)

// The scripts of a frame of the same origin can use the page around it while
// the frame is loading, as in Chromium.
func TestFrameUsesParentWhileLoading(t *testing.T) {
	p := loadHTML(t, `<!doctype html><title>old</title><script>
window.said = [];
window.f = (x) => { said.push(x); document.title = x; return { n: said.length }; };
window.reg = (w, d) => { said.push("reg " + (w === frames[0]) + " " + d.readyState + " " + d.querySelector("b").textContent); };
window.gone = () => { document.getElementById("two").remove(); said.push("removed"); };
</script><body><iframe id="one" srcdoc="<b>bold</b><script>
document.body.dataset.n = parent.f('x').n;
parent.reg(window, document);
top.f(typeof parent.document.getElementById('one') + ' ' + (frameElement === parent.document.getElementById('one')));
setTimeout(() => parent.f('timer'), 5);
addEventListener('load', () => parent.f('load'));
</script>" onload="said.push('onload')"></iframe>
<iframe id="two" srcdoc="<script>parent.gone(); parent.f('after');</script>"></iframe>
<iframe id="box" sandbox="allow-scripts" srcdoc="<script>try { parent.f('no') } catch (e) { parent.postMessage('kept out', '*') }</script>"></iframe>`)
	evals(t, p, [][2]string{
		{`said.filter((s) => s !== "removed" && s !== "after").join()`, "x,reg true loading bold,object true,load,timer,onload"},
		{`said.includes("removed")`, "true"},
		{`said.includes("no")`, "false"},
		{`document.getElementById("one").contentDocument.body.dataset.n > 0`, "true"},
		{`document.getElementById("two") === null`, "true"},
	})
	if out, err := p.EvalV8(context.Background(), `document.title === "old"`); err != nil || out != "false" {
		t.Errorf("title: %s %v", out, err)
	}
}
