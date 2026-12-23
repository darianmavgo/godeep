package content

import (
	"context"
	"testing"
)

// A click changes a checkbox before its listeners run, and not through the
// property: React puts its own in front of that one, to see what a click has
// changed.
func TestClickOnCheckbox(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "https://spa.test/", `<!doctype html><style>input, label { display: block; width: 40px; height: 20px; margin: 4px }</style>
		<input type="checkbox" id="c"><label for="c" id="l">text</label><input type="checkbox" id="off" disabled>
		<input type="radio" id="r1" name="r" checked><input type="radio" id="r2" name="r">
		<script>
			for (const e of document.querySelectorAll("[id]")) globalThis[e.id] = e;
			let log = [], stop = false, sets = 0;
			const own = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "checked");
			Object.defineProperty(c, "checked", { configurable: true, get() { return own.get.call(this) }, set(v) { sets++; own.set.call(this, v) } });
			for (const type of ["click", "input", "change"]) document.addEventListener(type, (e) => {
				if (stop) e.preventDefault();
				log.push(e.target.id + " " + type + " " + e.target.checked);
			});
			const take = () => { const s = log.join(); log = []; return s };
		</script>`, Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	eval := func(src, want string) {
		t.Helper()
		if got, err := p.EvalV8(context.Background(), src); err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", src, got, err, want)
		}
	}
	click := func(id string) {
		t.Helper()
		p.LayoutBox(800, nil)
		x, y, w, h, ok := p.Rect(p.Doc.ByID(id))
		if !ok {
			t.Fatalf("no box for %s", id)
		}
		p.Click(x+w/2, y+h/2, nil)
	}
	click("c")
	eval(`take()`, "c click true,c input true,c change true")
	click("l")
	eval(`take()`, "l click undefined,c click false,c input false,c change false")
	eval(`c.click(); take()`, "c click true,c input true,c change true")
	eval(`l.click(); take()`, "l click undefined,c click false,c input false,c change false")
	eval(`c.dispatchEvent(new MouseEvent("click", { bubbles: true })); take()`, "c click true,c input true,c change true")
	eval(`stop = true; c.click(); stop = false; take() + " " + c.checked`, "c click false true")
	click("off")
	eval(`log = []; String(off.checked)`, "false")
	click("r2")
	eval(`take() + " " + r1.checked`, "r2 click true,r2 input true,r2 change true false")
	click("r2")
	eval(`take()`, "r2 click true")
	eval(`stop = true; r1.click(); stop = false; take() + " " + r1.checked + r2.checked`, "r1 click true falsetrue")
	eval(`String(sets)`, "0")
}
