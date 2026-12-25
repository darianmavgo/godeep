package content

import (
	"testing"
	"time"
)

// A details element that is a flex box or a grid has two items: its summary and
// one box with all the rest, which takes no room and isn't seen while it is closed.
func TestDetailsOfItems(t *testing.T) {
	p := loadHTML(t, `<!doctype html><style>body{margin:0} details{width:300px} summary,p{height:40px;margin:0} .f{display:flex;flex-direction:column} .r{display:flex} .g{display:grid;grid-template-columns:100px 200px}</style>
<details id=a class=f><p id=ap>1</p><summary>s</summary><p>2</p></details><details id=b class=f open><summary>s</summary><p>1</p><p>2</p></details>
<details id=c class=r open><summary id=cs style="width:100px">s</summary><p id=c1>1</p><p id=c2>2</p></details><details id=d class=g open><summary>s</summary><p>1</p><p id=d2>2</p></details><details id=e class=g><summary>s</summary><p>1</p><p>2</p></details>
<script>new IntersectionObserver((l) => { globalThis.seen = l.map((x) => x.isIntersecting).join(); }).observe(ap)</script>`)
	_ = p.Runtime.Settle(t.Context(), 100*time.Millisecond, 5*time.Second)
	const h = `((e) => { const r = e.getBoundingClientRect(); return [r.x, r.width, r.height].map(Math.round).join() })`
	evals(t, p, [][2]string{
		{`a.offsetHeight`, "40"}, {`b.offsetHeight`, "120"}, {`c.offsetHeight`, "80"}, {`e.offsetHeight`, "40"}, {`d.offsetHeight`, "80"},
		{h + `(d2)`, "100,200,40"}, {`c1.getBoundingClientRect().x + " " + (c2.getBoundingClientRect().y - c1.getBoundingClientRect().y)`, "100 40"},
		{`"" + globalThis.seen`, "false"},
	})
}
