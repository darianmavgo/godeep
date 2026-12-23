package content

import (
	"context"
	"runtime"
	"testing"
	"time"
	"weak"

	"godeep/pkg/web/dom"
)

// Elements that a page throws away are collected, whatever it did with them,
// and those it can still reach keep their wrapper and id.
func TestDetachedElementsAreCollected(t *testing.T) {
	p, err := LoadHTML(context.Background(), "https://example.test/", `<!doctype html><div id=root></div><script>
	const root = document.getElementById('root'), wm = new WeakMap;
	let kept, list;
	function churn() {
		for (let i = 0; i < 20; i++) {
			const d = document.createElement('div');
			d.className = 'gone';
			d.innerHTML = '<p>hello <b>x</b></p>';
			d.owner = { d };
			wm.set(d, d);
			d.addEventListener('click', () => d);
			new MutationObserver(() => d.id).observe(d, { childList: true });
			new IntersectionObserver(() => {}).observe(d);
			new ResizeObserver(() => {}).observe(d);
			root.appendChild(d);
			d.click();
		}
		if (!kept) {
			kept = root.firstChild.firstChild;
			kept.mark = 'still here';
			list = root.getElementsByTagName('b');
		}
		root.textContent = '';
	}
	churn(); churn(); churn();
	</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var gone []weak.Pointer[dom.Node]
	for i := 1; ; i++ {
		n := p.JSDOM.Node(i)
		if n == nil {
			break
		}
		if n.Get("class") == "gone" {
			gone = append(gone, weak.Make(n))
		}
	}
	if len(gone) < 60 {
		t.Fatalf("found %d elements", len(gone))
	}
	left := 0
	for i := 0; i < 100; i++ {
		for j := 0; j < 3; j++ {
			if _, err := p.Runtime.Call("churn"); err != nil {
				t.Fatal(err)
			}
			p.Tick()
		}
		p.LayoutBox(800, nil)
		runtime.GC()
		time.Sleep(5 * time.Millisecond)
		left = 0
		for _, w := range gone {
			if w.Value() != nil {
				left++
			}
		}
		if left <= 20 { // kept leads to its parent, and the list keeps its elements
			break
		}
	}
	if left > 20 {
		t.Errorf("%d of %d elements are still there", left, len(gone))
	}
	if err := p.Runtime.Eval(`globalThis.res = [kept.mark, kept.parentNode.firstChild === kept, kept.textContent, list.length, list[19] && list[19].textContent].join()`, "check"); err != nil {
		t.Fatal(err)
	}
	if v, _ := p.Runtime.V8().GetGlobal("res"); v.ToString() != "still here,true,hello x,20,x" {
		t.Errorf("kept: %s", v.ToString())
	}
}
