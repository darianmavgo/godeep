package content

import (
	"testing"
)

func TestDocumentEvaluate(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "http://a.test/", `<body><p>a</p><p>b</p></body>`, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, c := range [][2]string{
		{`document.evaluate("//p[2]", document, null, 9, null).singleNodeValue.textContent`, "b"},
		{`Object.is(document.evaluate("-1 div (1 div 0)", document).numberValue, -0)`, "true"},
		{`(() => { const x = new DOMParser().parseFromString("<r><i/><i/><?go on?><![CDATA[<z>]]></r>", "text/xml");
			const l = x.evaluate("//i", x, null, 5, null); l.iterateNext(); document.body.append("more");
			const n = l.iterateNext().nodeName; x.documentElement.setAttribute("k", 1);
			const c = [...x.documentElement.childNodes].slice(2).map((n) => n.nodeType + n.nodeName + n.data);
			return n + l.invalidIteratorState + c + new XMLSerializer().serializeToString(x); })()`,
			`itrue7goon,4#cdata-section<z><r k="1"><i/><i/><?go on?><![CDATA[<z>]]></r>`},
	} {
		got, err := p.EvalV8(t.Context(), "String("+c[0]+")")
		if err != nil {
			t.Fatal(err)
		}
		if got != c[1] {
			t.Errorf("%s is %s, want %s", c[0], got, c[1])
		}
	}
}
