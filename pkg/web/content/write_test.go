package content

import "testing"

func evals(t *testing.T, p *Page, cases [][2]string) {
	t.Helper()
	for _, c := range cases {
		if got, err := p.EvalV8(t.Context(), c[0]); err != nil {
			t.Errorf("%s: %v", c[0], err)
		} else if got != c[1] {
			t.Errorf("%s:\n got %s\nwant %s", c[0], got, c[1])
		}
	}
}

// What a script writes while the page loads goes behind it.
func TestDocumentWrite(t *testing.T) {
	p := loadHTML(t, `<!doctype html><html><head><script>document.write('<meta name=m><script>window.a = 1</'+'script><p id=h>head</p>')</script><title>t</title></head><body><i>1</i><script>
document.write('<div id=d>'); window.early = !!document.getElementById('d'); document.write('in<b'); document.write('>bold</b>'); window.part = document.getElementById('d').textContent;
document.write('</div><u>2</u>'); document.write('<script>window.b = document.currentScript.previousSibling.tagName; document.write("<s>3</s>")</'+'script><em>4');</script><i>5</i></body></html>`)
	evals(t, p, [][2]string{
		{`a + b + early + part`, "1Utrueinbold"},
		{`document.head.querySelectorAll("meta[name=m]").length + document.body.firstChild.id + document.title`, "1ht"},
		{`[...document.body.children].filter((e) => e.tagName !== "SCRIPT").map((e) => e.outerHTML).join("")`, `<p id="h">head</p><title>t</title><i>1</i><div id="d">in<b>bold</b></div><u>2</u><s>3</s><em>4</em><i>5</i>`},
		{`document.write("<p id=n>new"); document.write(" page</p>"); document.close(); document.body.innerHTML + document.title`, `<p id="n">new page</p>`},
	})
}

// Advertisements write their page into an iframe without an address.
func TestWriteIntoFrame(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body><iframe id=f width=300 height=150></iframe></body>`)
	evals(t, p, [][2]string{
		{`globalThis.f = document.getElementById("f"); globalThis.loads = 0; f.onload = () => loads++; globalThis.d = f.contentDocument; d.open();
d.write("<!doctype html><html><head><title>ad</title><style>p { height: 40px; margin: 0 }</style></head><body class=x><p id=x>hel"); d.write("lo</p><script>window.ran = document.getElementById('x').textContent</" + "script>");
d.write("</body></html>"); d.close(); f.contentWindow.ran`, "hello"},
		{`d.title + d.body.className + d.getElementById("x").offsetHeight + d.compatMode + d.childNodes.length`, "adx40CSS1Compat2"},
	})
}
