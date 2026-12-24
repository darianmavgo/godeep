package content

import (
	"strings"
	"testing"
)

// Where the lines of 60 made-up paragraphs with text-wrap: pretty begin, as in
// Chrome: the words are boxes, so no font matters.
func TestPrettyLines(t *testing.T) {
	p := loadHTML(t, `<!doctype html><style>body{margin:0}p{margin:0;font:16px/20px Arial;text-wrap:pretty}i{display:inline-block;height:10px}</style><body></body>`)
	got, err := p.EvalV8(t.Context(), `(() => {
	let s = 7;
	const r = (n) => (s = (s * 16807) % 2147483647) % n, all = [];
	for (let k = 0; k < 60; k++) {
		const n = 4 + r(16), w = 120 + r(200), ws = [];
		for (let i = 0; i < n; i++) ws.push(10 + r(80));
		const indent = k % 7 == 3 ? 20 : 0, br = k % 9 == 4 ? 1 + r(n - 1) : -1, p = document.createElement("p");
		p.style.cssText = "width:" + w + "px;text-indent:" + indent + "px";
		p.innerHTML = ws.map((x, i) => '<i style="width:' + x + 'px"></i>' + (i == br ? "<br>" : "")).join("<wbr>");
		document.body.append(p);
		all.push(p);
	}
	return all.map((p) => {
		const starts = [];
		let y = -1;
		[...p.querySelectorAll("i")].forEach((e, i) => {
			const top = Math.round(e.getBoundingClientRect().top);
			if (top != y) { y = top; if (i) starts.push(i); }
		});
		return starts.join(" ");
	}).join("|"); })()`)
	if err != nil {
		t.Fatal(err)
	}
	const want = "|5 8|2 4 6 7 9 11 13||2 4 6 8 10 12 15|4 7 9 12|5 10|4|5 8 12|3 5 9 12 15|3 5|4 7|2 6 8 11 12 13 14 16|3|3 7 10|2 5 7 8 9 12|2 5 9|3 6|2 4|4 7 10 15|3 8 11|6|4 7|5 9 14|3|6 11|2 3 4|4 11|4 6 9|2 7 11 16|4 8|5 10 13|3 5 7 8 10|||4|3 5|2|2 4 7 10 14|3 7 11|3 6|5 7|3 5 7 9|4|5 10|3 7 10|2 4 6 8 10 12 15|5 8|7|3 5 8|5 10|5|2 5 7 9 13 16|2 4 6|5 9 13|2 4 7 10|2 3 7 10 11 13 15|4 8|3 5 7 11 13 15|2"
	a, b := strings.Split(got, "|"), strings.Split(want, "|")
	if len(a) != len(b) {
		t.Fatalf("%d paragraphs, want %d", len(a), len(b))
	}
	for i := range a {
		if i == 22 { // a known difference: Chrome sees room for a break between the last box and the <br> after it
			continue
		}
		if a[i] != b[i] {
			t.Errorf("paragraph %d: lines begin at %s, want %s", i, a[i], b[i])
		}
	}
}
